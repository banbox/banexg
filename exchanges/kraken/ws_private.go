package kraken

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// Futures private feeds (Derivatives WebSocket v1) authenticate through a challenge: the client asks for one over
// the connection (WsAuth.Login), signs the answer (futAck) and sends the signature with every subscribe/unsubscribe
// (futPrivateMsgs). banexg.WsAuth subscribes the recorded keys once the answer arrived, also after a reconnect.

// futAuth is the signed challenge of one private futures client.
type futAuth struct {
	lock      sync.Mutex
	challenge string
	signed    string
}

// futStream is the private stream state: open orders (to complete cancel deltas, which carry only the id) and the
// cumulative filled size of orders from fills.
type futStream struct {
	lock   sync.Mutex
	auths  map[*banexg.WsClient]*futAuth
	orders map[string]*banexg.Order
	filled map[string]float64
}

func (s *futStream) authOf(client *banexg.WsClient) *futAuth {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.auths == nil {
		s.auths = map[*banexg.WsClient]*futAuth{}
	}
	a := s.auths[client]
	if a == nil {
		a = &futAuth{}
		s.auths[client] = a
	}
	return a
}

func (s *futStream) dropAuth(client *banexg.WsClient) {
	s.lock.Lock()
	delete(s.auths, client)
	s.lock.Unlock()
}

func isFutPrivate(client *banexg.WsClient) bool {
	return client.MarketType == banexg.MarketLinear && client.AccName != ""
}

// signChallenge is base64(HMAC-SHA512(SHA256(challenge), base64decode(secret))).
func signChallenge(secret, challenge string) (string, *errs.Error) {
	sum := sha256.Sum256([]byte(challenge))
	return hmacB64(secret, sum[:])
}

// futLogin is WsAuth.Login: the challenge request.
func (e *Kraken) futLogin(client *banexg.WsClient) (interface{}, *errs.Error) {
	_, apiKey, _, err := e.futCreds(client.AccName)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"event": "challenge", "api_key": apiKey}, nil
}

// futAck is WsAuth.Ack: the challenge answer is signed and kept for the subscribe messages.
func (e *Kraken) futAck(client *banexg.WsClient, m *banexg.WsMsg) (bool, bool, *errs.Error) {
	var env wsEnvelope
	if json.Unmarshal([]byte(m.Text), &env) != nil || env.Event != "challenge" {
		return false, false, nil
	}
	_, _, secret, err := e.futCreds(client.AccName)
	if err != nil {
		return true, false, err
	}
	signed, err := signChallenge(secret, env.Message)
	if err != nil {
		return true, false, err
	}
	a := e.stream.authOf(client)
	a.lock.Lock()
	a.challenge, a.signed = env.Message, signed
	a.lock.Unlock()
	return true, true, nil
}

// futPrivateMsgs is the WsSubMsgs of private futures clients: every message carries the signed challenge.
func (e *Kraken) futPrivateMsgs(client *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
	_, apiKey, _, err := e.futCreds(client.AccName)
	if err != nil {
		return nil, err
	}
	a := e.stream.authOf(client)
	a.lock.Lock()
	challenge, signed := a.challenge, a.signed
	a.lock.Unlock()
	if signed == "" {
		return nil, errs.NewMsg(errs.CodeRunTime, "kraken futures private websocket is not authenticated yet")
	}
	reqs := make([]interface{}, len(keys))
	for i, key := range keys {
		if key == wsFeedHeartbeat { // a public feed: no signature
			reqs[i] = map[string]interface{}{"event": method, "feed": key}
			continue
		}
		reqs[i] = futAuthMsg(method, key, apiKey, challenge, signed)
	}
	return reqs, nil
}

func futAuthMsg(event, key, apiKey, challenge, signed string) map[string]interface{} {
	feed, _ := banexg.ParseWsKey(key)
	return map[string]interface{}{"event": event, "feed": feed, "api_key": apiKey,
		"original_challenge": challenge, "signed_challenge": signed}
}

// handleFutPrivate handles the feeds of the private futures client.
func (e *Kraken) handleFutPrivate(client *banexg.WsClient, msg *wsEnvelope, text string) *errs.Error {
	var m struct {
		Fills     json.RawMessage   `json:"fills"`
		Orders    []json.RawMessage `json:"orders"`
		Order     json.RawMessage   `json:"order"`
		OrderId   string            `json:"order_id"`
		IsCancel  bool              `json:"is_cancel"`
		Reason    string            `json:"reason"`
		Positions json.RawMessage   `json:"positions"`
		Flex      *struct {
			Currencies map[string]FutCurrency `json:"currencies"`
		} `json:"flex_futures"`
		Timestamp int64 `json:"timestamp"`
	}
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	snapshot := strings.HasSuffix(msg.Feed, "_snapshot")
	switch strings.TrimSuffix(msg.Feed, "_snapshot") {
	case wsFeedFills:
		if snapshot { // the snapshot is history, not new fills
			return nil
		}
		return e.handleFutFills(client, m.Fills)
	case wsFeedOrders:
		return e.handleFutOrders(client, snapshot, m.Orders, m.Order, m.OrderId, m.IsCancel, m.Reason)
	case wsFeedPositions:
		return e.handleFutPositions(client, m.Positions)
	case wsFeedBalances:
		if m.Flex != nil {
			e.handleFutBalances(client, snapshot, m.Flex.Currencies, m.Timestamp)
		}
	}
	return nil
}

func (e *Kraken) handleFutFills(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	fills, infos, err := utils.DecodeList[FutFill](raw)
	if err != nil {
		return err
	}
	e.stamp(client, wsFeedFills)
	for i, f := range fills {
		t := e.parseFill(f, infos[i])
		e.stream.lock.Lock()
		if e.stream.filled == nil {
			e.stream.filled = map[string]float64{}
		}
		t.Filled = e.stream.filled[t.Order] + t.Amount
		t.State = banexg.OdStatusPartFilled
		if f.RemainingQty <= 0 {
			delete(e.stream.filled, t.Order)
			t.State = banexg.OdStatusFilled
		} else {
			e.stream.filled[t.Order] = t.Filled
		}
		e.stream.lock.Unlock()
		banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), t, true)
	}
	return nil
}

// wsFutOrder is an order of the open_orders feed (direction 0 buy, 1 sell; times in milliseconds).
type wsFutOrder struct {
	Instrument     string    `json:"instrument"`
	Time           int64     `json:"time"`
	LastUpdateTime int64     `json:"last_update_time"`
	Qty            utils.Num `json:"qty"`
	Filled         utils.Num `json:"filled"`
	LimitPrice     utils.Num `json:"limit_price"`
	StopPrice      utils.Num `json:"stop_price"`
	Type           string    `json:"type"`
	OrderId        string    `json:"order_id"`
	CliOrdId       string    `json:"cli_ord_id"`
	Direction      int       `json:"direction"`
	ReduceOnly     bool      `json:"reduce_only"`
}

// toOpen converts to the REST openorders item so both feeds share parseFutOpenOrder.
func (o *wsFutOrder) toOpen() *FutOpenOrder {
	side := banexg.OdSideBuy
	if o.Direction == 1 {
		side = banexg.OdSideSell
	}
	return &FutOpenOrder{OrderId: o.OrderId, CliOrdId: o.CliOrdId, Symbol: o.Instrument, Side: side, OrderType: o.Type,
		LimitPrice: o.LimitPrice, StopPrice: o.StopPrice, UnfilledSize: o.Qty - o.Filled, FilledSize: o.Filled,
		ReceivedTime: isoOf(o.Time), LastUpdateTime: isoOf(o.LastUpdateTime), ReduceOnly: o.ReduceOnly}
}

// wsCancelStatus maps the reason of an open_orders removal to an order status ("" when the order lives on).
func wsCancelStatus(reason string) string {
	switch reason {
	case "full_fill":
		return banexg.OdStatusFilled
	case "stop_order_triggered": // replaced by the limit order that follows
		return ""
	case "contract_expired":
		return banexg.OdStatusExpired
	case "cancelled_by_user", "cancelled_by_admin", "dead_man_switch", "liquidation", "not_enough_margin", "market_inactive":
		return banexg.OdStatusCanceled
	}
	return banexg.OdStatusRejected // post/ioc/self-trade/reduce-only failures
}

func (e *Kraken) decodeWsOrder(raw json.RawMessage) *banexg.Order {
	o, info, err := utils.DecodeItem[wsFutOrder](raw)
	if err != nil {
		log.Warn("kraken ws order decode fail", zap.String("err", err.Short()))
		return nil
	}
	od := parseFutOpenOrder(e, o.toOpen())
	od.Info = info
	return od
}

// handleFutOrders keeps the open orders of the feed; a removed order that did not fill completely is pushed as a
// MyTrade carrying its final state (the fills themselves come from the fills feed).
func (e *Kraken) handleFutOrders(client *banexg.WsClient, snapshot bool, rows []json.RawMessage, row json.RawMessage, id string, isCancel bool, reason string) *errs.Error {
	s := &e.stream
	s.lock.Lock()
	if s.orders == nil || snapshot {
		s.orders = map[string]*banexg.Order{}
	}
	if snapshot {
		for _, r := range rows {
			if od := e.decodeWsOrder(r); od != nil {
				s.orders[od.ID] = od
			}
		}
	} else if !isCancel {
		if od := e.decodeWsOrder(row); od != nil {
			s.orders[od.ID] = od
		}
	}
	od := s.orders[id]
	if isCancel {
		delete(s.orders, id)
		delete(s.filled, id)
	}
	s.lock.Unlock()
	e.stamp(client, wsFeedOrders)
	status := wsCancelStatus(reason)
	if !isCancel || od == nil || status == "" || status == banexg.OdStatusFilled {
		return nil
	}
	cp := *od
	cp.Status, cp.LastUpdateTimestamp = status, e.MilliSeconds()
	banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), &banexg.MyTrade{
		Trade: banexg.Trade{ID: cp.ID + ":" + status, Symbol: cp.Symbol, Side: cp.Side, Type: cp.Type, Amount: cp.Amount, Price: cp.Price,
			Order: cp.ID, Timestamp: cp.LastUpdateTimestamp, Info: cp.Info},
		Filled: cp.Filled, ClientID: cp.ClientOrderID, State: status, PosSide: banexg.PosSideBoth, ReduceOnly: cp.ReduceOnly, Info: cp.Info,
	}, true)
	return nil
}

// wsFutPosition is a position of the open_positions feed: balance is the signed size, negative for shorts.
// (max_fixed_leverage there is the instrument's limit, not the isolated leverage of the account, so it is unused.)
type wsFutPosition struct {
	Instrument           string    `json:"instrument"`
	Balance              utils.Num `json:"balance"`
	EntryPrice           utils.Num `json:"entry_price"`
	MarkPrice            utils.Num `json:"mark_price"`
	Pnl                  utils.Num `json:"pnl"`
	LiquidationThreshold utils.Num `json:"liquidation_threshold"`
	InitialMargin        utils.Num `json:"initial_margin"`
	MaintenanceMargin    utils.Num `json:"maintenance_margin"`
	FillTime             string    `json:"fill_time"`
}

// toFut converts to the REST openpositions item so both sources share parsePosition.
func (p *wsFutPosition) toFut() *FutPosition {
	side := banexg.PosSideLong
	if p.Balance < 0 {
		side = banexg.PosSideShort
	}
	return &FutPosition{Side: side, Symbol: p.Instrument, Price: p.EntryPrice, FillTime: p.FillTime, Size: p.Balance,
		UnrealizedPnl: p.Pnl, MarkPrice: p.MarkPrice, LiquidationPrice: p.LiquidationThreshold,
		InitialMargin: p.InitialMargin, MaintMargin: p.MaintenanceMargin}
}

// handleFutPositions applies the open_positions feed, which lists all open positions on every push: cached
// positions missing from it are closed.
func (e *Kraken) handleFutPositions(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, infos, err := utils.DecodeList[wsFutPosition](raw)
	if err != nil {
		return err
	}
	positions := make([]*banexg.Position, 0, len(items))
	open := map[string]bool{}
	for i, it := range items {
		if m := e.marketByID(it.Instrument, banexg.MarketLinear); m != nil && it.Balance != 0 {
			p := parsePosition(m, it.toFut())
			p.Info = infos[i]
			positions = append(positions, p)
			open[p.Symbol] = true
		}
	}
	if acc, err := e.GetAccount(client.AccName); err == nil {
		pushed := slices.Clone(positions)
		acc.LockPos.Lock()
		for _, p := range acc.MarPositions[banexg.MarketLinear] {
			if !open[p.Symbol] {
				pushed = append(pushed, &banexg.Position{Symbol: p.Symbol})
			}
		}
		acc.LockPos.Unlock()
		acc.MergePositions(banexg.MarketLinear, nil, pushed)
	}
	e.stamp(client, wsFeedPositions)
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), positions, true)
	return nil
}

// handleFutBalances applies the flexible wallet of the balances feed: a snapshot replaces the stored balances, a
// delta updates the currencies it lists.
func (e *Kraken) handleFutBalances(client *banexg.WsClient, snapshot bool, items map[string]FutCurrency, ts int64) {
	acc, err := e.GetAccount(client.AccName)
	if err != nil || len(items) == 0 {
		return
	}
	acc.LockBalance.Lock()
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}, TimeStamp: ts}
	if cur := acc.MarBalances[banexg.MarketLinear]; cur != nil && !snapshot {
		for code, a := range cur.Assets {
			cp := *a
			res.Assets[code] = &cp
		}
		res.Info = cur.Info
	}
	for id, it := range items {
		res.Assets[codeOf(id)] = futAsset(codeOf(id), it)
	}
	res.Init()
	acc.MarBalances[banexg.MarketLinear] = res
	acc.LockBalance.Unlock()
	e.stamp(client, wsFeedBalances)
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), res, true)
}
