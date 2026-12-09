package hyperliquid

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

// Subscription keys are "type:arg[:arg2]" and are turned into the subscription object on (re)subscribe.
const (
	wsL2Book     = "l2Book"
	wsTrades     = "trades"
	wsCandle     = "candle"
	wsAssetCtx   = "activeAssetCtx"
	wsSpotCtx    = "activeSpotAssetCtx"
	wsFills      = "userFills"
	wsOrders     = "orderUpdates"
	wsPerpState  = "clearinghouseState"
	wsSpotState  = "spotState"
	wsPingPeriod = 30 * time.Second // the server closes connections idle for 60s
)

func wsKey(parts ...string) string { return strings.Join(parts, ":") }

// subscription builds the subscribe payload of a key.
func subscription(key string) map[string]interface{} {
	parts := strings.SplitN(key, ":", 3)
	sub := map[string]interface{}{"type": parts[0]}
	if len(parts) > 1 {
		switch parts[0] {
		case wsFills, wsOrders, wsPerpState, wsSpotState:
			sub["user"] = parts[1]
		default:
			sub["coin"] = parts[1]
		}
	}
	if len(parts) > 2 {
		sub["interval"] = parts[2]
	}
	return sub
}

func (e *Hyperliquid) wsClient(accName string) (*banexg.WsClient, *errs.Error) {
	return e.GetClient(e.GetHost(HostWs), "ws", accName)
}

func makeHandleWsMsg(e *Hyperliquid) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg struct {
			Channel string          `json:"channel"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		var err *errs.Error
		switch msg.Channel {
		case wsL2Book:
			err = e.handleWsBook(client, msg.Data)
		case wsTrades:
			err = e.handleWsTrades(client, msg.Data)
		case wsCandle:
			err = e.handleWsCandle(client, msg.Data)
		case wsAssetCtx, wsSpotCtx:
			err = e.handleWsMark(client, msg.Channel, msg.Data)
		case wsFills:
			err = e.handleWsFills(client, msg.Data)
		case wsOrders:
			err = e.handleWsOrders(client, msg.Data)
		case wsPerpState:
			err = e.handleWsPerpState(client, msg.Data)
		case wsSpotState:
			err = e.handleWsSpotState(client, msg.Data)
		case "error":
			log.Error("ws error", zap.String("msg", banexg.RedactLogText(item.Text)))
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("channel", msg.Channel), zap.String("err", err.Short()))
		}
	}
}

func (e *Hyperliquid) touch(client *banexg.WsClient, key string) {
	client.SetSubsKeyStamp(key, bntp.UTCStamp())
}

func (e *Hyperliquid) handleWsBook(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	var b l2Book
	if err := decode(string(data), &b); err != nil {
		return err
	}
	m := e.MarketByID(b.Coin, "")
	if m == nil {
		return nil
	}
	e.touch(client, wsKey(wsL2Book, b.Coin))
	limits, lock := client.LockOdBookLimits()
	limit := limits[m.Symbol]
	lock.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix(wsL2Book), parseBook(m.Symbol, &b, limit), true)
	return nil
}

func (e *Hyperliquid) handleWsTrades(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	var rows []struct {
		Coin string `json:"coin"`
		Side string `json:"side"`
		Px   string `json:"px"`
		Sz   string `json:"sz"`
		Time int64  `json:"time"`
		Tid  int64  `json:"tid"`
	}
	if err := decode(string(data), &rows); err != nil {
		return err
	}
	for _, r := range rows {
		m := e.MarketByID(r.Coin, "")
		if m == nil {
			continue
		}
		e.touch(client, wsKey(wsTrades, r.Coin))
		px, sz := pf(r.Px), pf(r.Sz)
		banexg.WriteOutChan(e.Exchange, client.Prefix(wsTrades), &banexg.Trade{ID: itoa(r.Tid), Symbol: m.Symbol, Side: sideFromWire(r.Side),
			Type: banexg.OdTypeLimit, Amount: sz, Price: px, Cost: px * sz, Timestamp: r.Time}, true)
	}
	return nil
}

func (e *Hyperliquid) handleWsCandle(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	var c candle
	if err := decode(string(data), &c); err != nil {
		return err
	}
	m := e.MarketByID(c.S, "")
	if m == nil {
		return nil
	}
	e.touch(client, wsKey(wsCandle, c.S, c.I))
	banexg.WriteOutChan(e.Exchange, client.Prefix(wsCandle), &banexg.PairTFKline{Symbol: m.Symbol, TimeFrame: c.I,
		Kline: banexg.Kline{Time: c.T, Open: pf(c.O), High: pf(c.H), Low: pf(c.L), Close: pf(c.C), Volume: pf(c.V), TradeNum: c.N}}, true)
	return nil
}

func (e *Hyperliquid) handleWsMark(client *banexg.WsClient, channel string, data json.RawMessage) *errs.Error {
	var msg struct {
		Coin string   `json:"coin"`
		Ctx  assetCtx `json:"ctx"`
	}
	if err := decode(string(data), &msg); err != nil {
		return err
	}
	m := e.MarketByID(msg.Coin, "")
	if m == nil {
		return nil
	}
	px := pf(msg.Ctx.MarkPx)
	e.touch(client, wsKey(channel, msg.Coin))
	e.MarkPriceLock.Lock()
	if e.MarkPrices[m.Type] == nil {
		e.MarkPrices[m.Type] = map[string]float64{}
	}
	e.MarkPrices[m.Type][m.Symbol] = px
	e.MarkPriceLock.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), map[string]float64{m.Symbol: px}, true)
	return nil
}

func (e *Hyperliquid) handleWsFills(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	var msg struct {
		IsSnapshot bool     `json:"isSnapshot"`
		Fills      []hlFill `json:"fills"`
	}
	if err := decode(string(data), &msg); err != nil {
		return err
	}
	if msg.IsSnapshot {
		return nil // history at subscribe time, not new executions
	}
	for i := range msg.Fills {
		if t := e.parseWsFill(&msg.Fills[i]); t != nil {
			banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), t, true)
		}
	}
	return nil
}

// parseWsFill converts a fill to MyTrade. State is filled once the fills of the order reach the size
// learned from orderUpdates, else part_filled; the order update with status filled then confirms it.
func (e *Hyperliquid) parseWsFill(f *hlFill) *banexg.MyTrade {
	m := e.MarketByID(f.Coin, "")
	if m == nil {
		return nil
	}
	sz := pf(f.Sz)
	cum, state := e.wsFills.AddFill(itoa(f.Oid), sz)
	return fillToMyTrade(f, m.Symbol, cum, state)
}

// fillToMyTrade builds a MyTrade from a fill; cum is the order's cumulative filled size.
func fillToMyTrade(f *hlFill, symbol string, cum float64, state string) *banexg.MyTrade {
	px, sz := pf(f.Px), pf(f.Sz)
	info := banexg.InfoOf(f)
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: itoa(f.Tid), Symbol: symbol, Side: sideFromWire(f.Side), Type: banexg.OdTypeLimit, Amount: sz, Price: px,
			Cost: px * sz, Order: itoa(f.Oid), Timestamp: f.Time, Maker: !f.Crossed,
			Fee: &banexg.Fee{IsMaker: !f.Crossed, Currency: f.FeeToken, Cost: pf(f.Fee)}, Info: info},
		Filled: cum, ClientID: f.Cloid, Average: px, State: state, PosSide: banexg.PosSideBoth, ReduceOnly: strings.HasPrefix(f.Dir, "Close"), Info: info,
	}
}

func (e *Hyperliquid) handleWsOrders(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	var rows []hlOrderStatus
	if err := decode(string(data), &rows); err != nil {
		return err
	}
	for i := range rows {
		if t := e.parseWsOrderUpdate(&rows[i]); t != nil {
			banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), t, true)
		}
	}
	return nil
}

// parseWsOrderUpdate remembers the size of live orders (to flag the final fill) and reports orders that
// ended: canceled/rejected ones carry the order size, filled ones a zero amount trade that confirms the state.
func (e *Hyperliquid) parseWsOrderUpdate(u *hlOrderStatus) *banexg.MyTrade {
	o := &u.Order
	state := mapOrderStatus(u.Status)
	if state == banexg.OdStatusOpen {
		e.wsFills.SetTotal(itoa(o.Oid), pf(o.OrigSz))
		return nil
	}
	e.wsFills.Drop(itoa(o.Oid))
	m := e.MarketByID(o.Coin, "")
	if m == nil {
		return nil
	}
	amount, filled := pf(o.OrigSz), utils.RoundTo(pf(o.OrigSz)-pf(o.Sz), 8)
	if state == banexg.OdStatusFilled {
		amount, filled = 0, pf(o.OrigSz)
	}
	info := banexg.InfoOf(u)
	return &banexg.MyTrade{
		Trade: banexg.Trade{Symbol: m.Symbol, Side: sideFromWire(o.Side), Type: orderTypeMap[o.OrderType], Amount: amount, Price: pf(o.LimitPx),
			Cost: amount * pf(o.LimitPx), Order: itoa(o.Oid), Timestamp: u.StatusTimestamp, Info: info},
		Filled: filled, ClientID: o.Cloid, State: state, PosSide: banexg.PosSideBoth, ReduceOnly: o.ReduceOnly, Info: info,
	}
}

// handleWsPerpState fans the perp account state out to balance, positions and leverage watchers.
func (e *Hyperliquid) handleWsPerpState(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	var msg struct {
		State clearinghouseState `json:"clearinghouseState"`
	}
	if err := decode(string(data), &msg); err != nil {
		return err
	}
	st := &msg.State
	if st.Time == 0 {
		st.Time = e.MilliSeconds()
	}
	bal, positions := parsePerpBalance(st), e.parsePositions(st)
	if acc, err := e.GetAccount(client.AccName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[banexg.MarketLinear] = bal
		acc.LockBalance.Unlock()
		acc.LockPos.Lock()
		acc.MarPositions[banexg.MarketLinear] = positions
		acc.LockPos.Unlock()
		for _, p := range positions {
			e.SetCurLeverage(client.AccName, p.Symbol, float64(p.Leverage))
		}
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), bal, true)
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), positions, true)
	for _, p := range positions {
		banexg.WriteOutChan(e.Exchange, client.Prefix("config"), &banexg.AccountConfig{Symbol: p.Symbol, Leverage: p.Leverage}, true)
	}
	return nil
}

func (e *Hyperliquid) handleWsSpotState(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	var msg struct {
		State spotState `json:"spotState"`
	}
	if err := decode(string(data), &msg); err != nil {
		return err
	}
	bal := parseSpotBalances(&msg.State, e.MilliSeconds())
	if acc, err := e.GetAccount(client.AccName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[banexg.MarketSpot] = bal
		acc.LockBalance.Unlock()
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), bal, true)
	return nil
}

// watchPublic subscribes keys on the shared public connection and returns the output channel.
func watchPublic[T any](e *Hyperliquid, keys, refs []string, chanName string, params map[string]interface{}) (chan T, *errs.Error) {
	client, err := e.wsClient("")
	if err != nil {
		return nil, err
	}
	if err := client.Subscribe(0, keys, false); err != nil {
		return nil, err
	}
	return banexg.WatchChan[T](e.Exchange, client, chanName, "", refs, params), nil
}

func (e *Hyperliquid) unwatchPublic(keys, refs []string, chanName string) *errs.Error {
	client, err := e.wsClient("")
	if err != nil {
		return err
	}
	if err := client.Unsubscribe(keys); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix(chanName), refs...)
	return nil
}

// coinMarkets resolves symbols; params may carry banexg.ParamMarket to address spot symbols in contract mode.
func (e *Hyperliquid) coinMarkets(symbols []string, params map[string]interface{}) ([]*banexg.Market, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	res := make([]*banexg.Market, len(symbols))
	for i, sym := range symbols {
		m, err := e.GetArgsMarket(sym, paramsCopy(params))
		if err != nil {
			return nil, err
		}
		res[i] = m
	}
	return res, nil
}

// coinKeys maps symbols to subscription keys wsKey(typ, coin[, extra(i)]).
func (e *Hyperliquid) coinKeys(typ string, symbols []string, params map[string]interface{}, extra func(i int) string) ([]string, *errs.Error) {
	markets, err := e.coinMarkets(symbols, params)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = wsKey(typ, m.ID)
		if extra != nil {
			keys[i] = wsKey(typ, m.ID, extra(i))
		}
	}
	return keys, nil
}

// WatchOrderBooks streams full l2Book snapshots (20 levels per side, about every 0.5s).
func (e *Hyperliquid) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	keys, err := e.coinKeys(wsL2Book, symbols, params, nil)
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient("")
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, sym := range symbols {
		limits[sym] = limit
	}
	lock.Unlock()
	return watchPublic[*banexg.OrderBook](e, keys, symbols, wsL2Book, params)
}

func (e *Hyperliquid) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.coinKeys(wsL2Book, symbols, params, nil)
	if err != nil {
		return err
	}
	return e.unwatchPublic(keys, symbols, wsL2Book)
}

func (e *Hyperliquid) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	keys, err := e.coinKeys(wsTrades, symbols, params, nil)
	if err != nil {
		return nil, err
	}
	return watchPublic[*banexg.Trade](e, keys, symbols, wsTrades, params)
}

func (e *Hyperliquid) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.coinKeys(wsTrades, symbols, params, nil)
	if err != nil {
		return err
	}
	return e.unwatchPublic(keys, symbols, wsTrades)
}

func (e *Hyperliquid) candleKeys(jobs [][2]string, params map[string]interface{}) ([]string, []string, *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		symbols[i] = job[0]
		if _, err := e.TimeFrame(job[1]); err != nil {
			return nil, nil, err
		}
	}
	keys, err := e.coinKeys(wsCandle, symbols, params, func(i int) string { return timeFrameMap[jobs[i][1]] })
	refs := make([]string, len(jobs))
	for i, job := range jobs {
		refs[i] = job[0] + "|" + job[1]
	}
	return keys, refs, err
}

func (e *Hyperliquid) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	keys, refs, err := e.candleKeys(jobs, params)
	if err != nil {
		return nil, err
	}
	return watchPublic[*banexg.PairTFKline](e, keys, refs, wsCandle, params)
}

func (e *Hyperliquid) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	keys, refs, err := e.candleKeys(jobs, params)
	if err != nil {
		return err
	}
	return e.unwatchPublic(keys, refs, wsCandle)
}

// markKeys picks the asset context channel by market: perp (activeAssetCtx) or spot (activeSpotAssetCtx).
func (e *Hyperliquid) markKeys(symbols []string, params map[string]interface{}) ([]string, *errs.Error) {
	markets, err := e.coinMarkets(symbols, params)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = wsKey(wsAssetCtx, m.ID)
		if m.Spot {
			keys[i] = wsKey(wsSpotCtx, m.ID)
		}
	}
	return keys, nil
}

func (e *Hyperliquid) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	keys, err := e.markKeys(symbols, params)
	if err != nil {
		return nil, err
	}
	return watchPublic[map[string]float64](e, keys, symbols, "markPrice", params)
}

func (e *Hyperliquid) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.markKeys(symbols, params)
	if err != nil {
		return err
	}
	return e.unwatchPublic(keys, symbols, "markPrice")
}

// watchPrivate subscribes user keyed channels (no ws auth on Hyperliquid) and returns the output channel.
func watchPrivate[T any](e *Hyperliquid, params map[string]interface{}, types []string, chanName string) (chan T, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	addr, err := e.queryAddr(args)
	if err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient(acc.Name)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(types))
	for i, t := range types {
		keys[i] = wsKey(t, addr)
	}
	if err := client.Subscribe(0, keys, false); err != nil {
		return nil, err
	}
	chanKey := client.Prefix(chanName)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan T { return make(chan T, n) }, args)
	e.AddWsChanRefs(chanKey, "account")
	return out, nil
}

// WatchMyTrades streams new fills (userFills) and order endings (orderUpdates) of the account.
func (e *Hyperliquid) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	return watchPrivate[*banexg.MyTrade](e, params, []string{wsFills, wsOrders}, "mytrades")
}

// WatchBalance streams the perp margin account (default) or spot balances when the market type is spot.
func (e *Hyperliquid) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	typ := wsPerpState
	if mt, _ := e.marketTypeOf(paramsCopy(params), nil); mt == banexg.MarketSpot {
		typ = wsSpotState
	}
	return watchPrivate[*banexg.Balances](e, params, []string{typ}, "balance")
}

func (e *Hyperliquid) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	return watchPrivate[[]*banexg.Position](e, params, []string{wsPerpState}, "positions")
}

// WatchAccountConfig reports the leverage of each position when the account state changes.
func (e *Hyperliquid) WatchAccountConfig(params map[string]interface{}) (chan *banexg.AccountConfig, *errs.Error) {
	return watchPrivate[*banexg.AccountConfig](e, params, []string{wsPerpState}, "config")
}
