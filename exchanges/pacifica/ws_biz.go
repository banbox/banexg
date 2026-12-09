package pacifica

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

// Subscription keys are "source[:arg[:arg2]]" and are turned into the subscribe params on (re)subscribe.
func wsKey(parts ...string) string { return strings.Join(parts, ":") }

func subscription(key string) map[string]interface{} {
	parts := strings.SplitN(key, ":", 3)
	sub := map[string]interface{}{"source": parts[0]}
	if len(parts) > 1 {
		switch parts[0] {
		case WsAccInfo, WsAccPos, WsAccOrders, WsAccTrades:
			sub["account"] = parts[1]
		default:
			sub["symbol"] = parts[1]
		}
	}
	if parts[0] == WsBook {
		sub["agg_level"] = 1
	}
	if len(parts) > 2 {
		sub["interval"] = parts[2]
	}
	return sub
}

func (e *Pacifica) wsClient(accName string) (*banexg.WsClient, *errs.Error) {
	return e.GetClient(e.GetHost(HostWs), "ws", accName)
}

// wsFrame is a pushed frame. Errors have no channel and an "error" field.
type wsFrame struct {
	Channel string          `json:"channel"`
	Data    json.RawMessage `json:"data"`
	Error   json.RawMessage `json:"error"`
}

func makeHandleWsMsg(e *Pacifica) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsFrame
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		if len(msg.Error) > 0 && string(msg.Error) != "null" {
			log.Error("ws error", zap.String("msg", banexg.RedactLogText(item.Text)))
			return
		}
		var err *errs.Error
		switch msg.Channel {
		case WsBook:
			err = e.handleWsBook(client, msg.Data)
		case WsTrades:
			err = e.handleWsTrades(client, msg.Data)
		case WsCandle:
			err = e.handleWsCandle(client, msg.Data)
		case WsPrices:
			err = e.handleWsPrices(client, msg.Data)
		case WsAccTrades:
			err = e.handleWsFills(client, msg.Data)
		case WsAccOrders:
			err = e.handleWsOrders(client, msg.Data)
		case WsAccInfo:
			err = e.handleWsAccInfo(client, msg.Data)
		case WsAccPos:
			err = e.handleWsPositions(client, msg.Data)
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("channel", msg.Channel), zap.String("err", err.Short()))
		}
	}
}

func (e *Pacifica) touch(client *banexg.WsClient, key string) {
	client.SetSubsKeyStamp(key, bntp.UTCStamp())
}

func (e *Pacifica) handleWsBook(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	b, _, err := utils.DecodeItem[book](data)
	if err != nil {
		return err
	}
	m := e.MarketByID(b.Symbol, "")
	if m == nil {
		return nil
	}
	e.touch(client, wsKey(WsBook, b.Symbol))
	limits, lock := client.LockOdBookLimits()
	limit := limits[m.Symbol]
	lock.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix(WsBook), parseBook(m.Symbol, b, limit), true)
	return nil
}

func (e *Pacifica) handleWsTrades(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	rows, _, err := utils.DecodeList[wsTrade](data)
	if err != nil {
		return err
	}
	for _, r := range rows {
		m := e.MarketByID(r.Symbol, "")
		if m == nil {
			continue
		}
		e.touch(client, wsKey(WsTrades, r.Symbol))
		px, sz := float64(r.Price), float64(r.Amount)
		banexg.WriteOutChan(e.Exchange, client.Prefix(WsTrades), &banexg.Trade{ID: itoa(r.History), Symbol: m.Symbol, Side: fillSide(r.Side),
			Type: banexg.OdTypeLimit, Amount: sz, Price: px, Cost: px * sz, Timestamp: r.Time}, true)
	}
	return nil
}

func (e *Pacifica) handleWsCandle(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	c, _, err := utils.DecodeItem[candle](data) // one candle object per frame
	if err != nil {
		return err
	}
	m := e.MarketByID(c.Symbol, "")
	if m == nil {
		return nil
	}
	e.touch(client, wsKey(WsCandle, c.Symbol, c.Interval))
	banexg.WriteOutChan(e.Exchange, client.Prefix(WsCandle), &banexg.PairTFKline{Symbol: m.Symbol, TimeFrame: c.Interval, Kline: *candleToKline(c)}, true)
	return nil
}

// handleWsPrices stores the mark price of every perpetual and emits those of the watched symbols.
func (e *Pacifica) handleWsPrices(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	rows, _, err := utils.DecodeList[price](data)
	if err != nil {
		return err
	}
	e.touch(client, WsPrices)
	out := map[string]float64{}
	e.markLock.Lock()
	watched := e.markSyms
	e.markLock.Unlock()
	e.MarkPriceLock.Lock()
	if e.MarkPrices[banexg.MarketLinear] == nil {
		e.MarkPrices[banexg.MarketLinear] = map[string]float64{}
	}
	for _, r := range rows {
		if m := e.MarketByID(r.Symbol, ""); m != nil && m.Contract {
			e.MarkPrices[banexg.MarketLinear][m.Symbol] = float64(r.Mark)
			if watched[m.Symbol] {
				out[m.Symbol] = float64(r.Mark)
			}
		}
	}
	e.MarkPriceLock.Unlock()
	if len(out) > 0 {
		banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), out, true)
	}
	return nil
}

func (e *Pacifica) handleWsFills(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	rows, _, err := utils.DecodeList[wsFill](data)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if t := e.parseWsFill(r); t != nil {
			banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), t, true)
		}
	}
	return nil
}

// parseWsFill converts a fill to MyTrade. State is filled once the fills of the order reach the size learned
// from the order updates, else part_filled; the order update with status filled then confirms it.
func (e *Pacifica) parseWsFill(f *wsFill) *banexg.MyTrade {
	m := e.MarketByID(f.Symbol, "")
	if m == nil {
		return nil
	}
	oid, sz := string(f.OrderID), float64(f.Amount)
	cum, state := e.wsFills.AddFill(oid, sz)
	t := fillToMyTrade(m.Symbol, &fill{HistoryID: f.History, OrderID: f.OrderID, ClientOrderID: f.ClientID, Amount: f.Amount, Price: f.Price,
		Fee: f.Fee, Pnl: f.Pnl, EventType: f.Event, Side: f.Side, CreatedAt: f.Time, Cause: f.Cause}, cum)
	t.State = state
	return t
}

func (e *Pacifica) handleWsOrders(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	rows, _, err := utils.DecodeList[wsOrder](data)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if t := e.parseWsOrderUpdate(r); t != nil {
			banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), t, true)
		}
	}
	return nil
}

// parseWsOrderUpdate remembers the size of live orders (to flag the final fill) and reports orders that ended:
// canceled/rejected/expired ones carry the order size, filled ones a zero amount trade that confirms the state.
func (e *Pacifica) parseWsOrderUpdate(u *wsOrder) *banexg.MyTrade {
	oid, state := string(u.ID), mapStatus(u.Status, u.Event)
	if state == banexg.OdStatusOpen || state == banexg.OdStatusPartFilled {
		e.wsFills.SetTotal(oid, float64(u.Amount))
		return nil
	}
	e.wsFills.Drop(oid)
	m := e.MarketByID(u.Symbol, "")
	if m == nil {
		return nil
	}
	amount, filled := float64(u.Amount), float64(u.Filled)
	if state == banexg.OdStatusFilled {
		amount = 0
	}
	px := float64(u.InitPrice)
	return &banexg.MyTrade{
		Trade: banexg.Trade{Symbol: m.Symbol, Side: sideFromWire(u.Side), Type: orderTypes[u.Type], Amount: amount, Price: px,
			Cost: amount * px, Order: oid, Timestamp: u.Updated},
		Filled: filled, ClientID: string(u.ClientID), State: state, PosSide: banexg.PosSideBoth, ReduceOnly: u.ReduceOnly,
	}
}

// accountOf resolves the account of a private client.
func (e *Pacifica) accountOf(client *banexg.WsClient) *banexg.Account {
	acc, err := e.GetAccount(client.AccName)
	if err != nil {
		return nil
	}
	return acc
}

func (e *Pacifica) handleWsAccInfo(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	w, _, err := utils.DecodeItem[wsAccInfo](data)
	if err != nil {
		return err
	}
	if w.Code != 0 {
		return nil
	}
	info := &accountInfo{Balance: w.Balance, AccountEquity: w.Equity, AvailableToSpend: w.Spend, AvailableToWithdraw: w.Withdraw,
		TotalMarginUsed: w.Margin, UpdatedAt: w.Time}
	for _, s := range w.Spot {
		info.SpotBalances = append(info.SpotBalances, spotBalance{Symbol: s.Symbol, Amount: s.Amount, AvailableToWithdraw: s.Withdraw, PendingBalance: s.Pending})
	}
	if info.UpdatedAt == 0 {
		info.UpdatedAt = e.MilliSeconds()
	}
	// the stream has no spot market value: with spot holdings the perp balance is the account balance of the cash side
	bal := parseBalance(info, false)
	if acc := e.accountOf(client); acc != nil {
		acc.LockBalance.Lock()
		acc.MarBalances[banexg.MarketLinear] = bal
		acc.MarBalances[banexg.MarketSpot] = parseBalance(info, true)
		acc.LockBalance.Unlock()
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), bal, true)
	return nil
}

// handleWsPositions: every message is the complete position set.
func (e *Pacifica) handleWsPositions(client *banexg.WsClient, data json.RawMessage) *errs.Error {
	rows, _, err := utils.DecodeList[wsPosition](data)
	if err != nil {
		return err
	}
	acc := e.accountOf(client)
	e.MarkPriceLock.Lock()
	marks := e.MarkPrices[banexg.MarketLinear]
	e.MarkPriceLock.Unlock()
	res := make([]*banexg.Position, 0, len(rows))
	for _, r := range rows {
		m := e.MarketByID(r.Symbol, "")
		if m == nil {
			continue
		}
		set := marginSetting{Leverage: e.CurLeverage(client.AccName, m.Symbol)}
		e.MarkPriceLock.Lock()
		mark := marks[m.Symbol]
		e.MarkPriceLock.Unlock()
		p := e.parsePosition(&position{Symbol: r.Symbol, Side: r.Side, Amount: r.Amount, EntryPrice: r.Price, Margin: r.Margin, Funding: r.Funding,
			Isolated: r.Isolated, LiquidationPrice: r.Liq, UpdatedAt: r.Time, ID: string(r.PositionD)}, set, mark)
		if p != nil {
			res = append(res, p)
		}
	}
	if acc != nil {
		acc.LockPos.Lock()
		acc.MarPositions[banexg.MarketLinear] = res
		acc.LockPos.Unlock()
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), res, true)
	return nil
}

// watchPublic subscribes keys on the shared public connection and returns the output channel.
func watchPublic[T any](e *Pacifica, keys, refs []string, chanName string, params map[string]interface{}) (chan T, *errs.Error) {
	client, err := e.wsClient("")
	if err != nil {
		return nil, err
	}
	if err := client.Subscribe(0, keys, false); err != nil {
		return nil, err
	}
	chanKey := client.Prefix(chanName)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan T { return make(chan T, n) }, params)
	e.AddWsChanRefs(chanKey, refs...)
	return out, nil
}

func (e *Pacifica) unwatchPublic(keys, refs []string, chanName string) *errs.Error {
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

// symbolKeys maps symbols to subscription keys wsKey(source, id[, extra(i)]).
func (e *Pacifica) symbolKeys(source string, symbols []string, params map[string]interface{}, extra func(i int) string) ([]string, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	keys := make([]string, len(symbols))
	for i, sym := range symbols {
		_, m, err := e.LoadArgsMarket(sym, params)
		if err != nil {
			return nil, err
		}
		keys[i] = wsKey(source, m.ID)
		if extra != nil {
			keys[i] = wsKey(source, m.ID, extra(i))
		}
	}
	return keys, nil
}

// WatchOrderBooks streams full book snapshots (10 levels per side at aggregation level 1).
func (e *Pacifica) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	keys, err := e.symbolKeys(WsBook, symbols, params, nil)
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
	return watchPublic[*banexg.OrderBook](e, keys, symbols, WsBook, params)
}

func (e *Pacifica) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.symbolKeys(WsBook, symbols, params, nil)
	if err != nil {
		return err
	}
	return e.unwatchPublic(keys, symbols, WsBook)
}

func (e *Pacifica) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	keys, err := e.symbolKeys(WsTrades, symbols, params, nil)
	if err != nil {
		return nil, err
	}
	return watchPublic[*banexg.Trade](e, keys, symbols, WsTrades, params)
}

func (e *Pacifica) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.symbolKeys(WsTrades, symbols, params, nil)
	if err != nil {
		return err
	}
	return e.unwatchPublic(keys, symbols, WsTrades)
}

func (e *Pacifica) candleKeys(jobs [][2]string, params map[string]interface{}) ([]string, []string, *errs.Error) {
	symbols, refs := make([]string, len(jobs)), make([]string, len(jobs))
	for i, job := range jobs {
		if _, err := e.TimeFrame(job[1]); err != nil {
			return nil, nil, err
		}
		symbols[i], refs[i] = job[0], job[0]+"|"+job[1]
	}
	keys, err := e.symbolKeys(WsCandle, symbols, params, func(i int) string { return timeFrameMap[jobs[i][1]] })
	return keys, refs, err
}

func (e *Pacifica) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	keys, refs, err := e.candleKeys(jobs, params)
	if err != nil {
		return nil, err
	}
	return watchPublic[*banexg.PairTFKline](e, keys, refs, WsCandle, params)
}

func (e *Pacifica) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	keys, refs, err := e.candleKeys(jobs, params)
	if err != nil {
		return err
	}
	return e.unwatchPublic(keys, refs, WsCandle)
}

// WatchMarkPrices subscribes the prices stream (it always carries all symbols) and emits the requested perpetuals.
func (e *Pacifica) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	if _, err := e.symbolKeys(WsPrices, symbols, params, nil); err != nil {
		return nil, err
	}
	e.markLock.Lock()
	next := make(map[string]bool, len(e.markSyms)+len(symbols))
	for k := range e.markSyms {
		next[k] = true
	}
	for _, s := range symbols {
		next[s] = true
	}
	e.markSyms = next
	e.markLock.Unlock()
	return watchPublic[map[string]float64](e, []string{WsPrices}, symbols, "markPrice", params)
}

func (e *Pacifica) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	e.markLock.Lock()
	next := make(map[string]bool, len(e.markSyms))
	for k := range e.markSyms {
		next[k] = true
	}
	for _, s := range symbols {
		delete(next, s)
	}
	e.markSyms = next
	left := len(next)
	e.markLock.Unlock()
	if left > 0 {
		client, err := e.wsClient("")
		if err != nil {
			return err
		}
		e.DelWsChanRefs(client.Prefix("markPrice"), symbols...)
		return nil
	}
	return e.unwatchPublic([]string{WsPrices}, symbols, "markPrice")
}

// watchPrivate subscribes account channels (the streams only need the account address) and returns the output channel.
func watchPrivate[T any](e *Pacifica, params map[string]interface{}, sources []string, chanName string) (chan T, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	addr, err := e.accountAddr(args)
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(sources))
	for i, s := range sources {
		keys[i] = wsKey(s, addr)
	}
	if err := client.Subscribe(0, keys, false); err != nil {
		return nil, err
	}
	chanKey := client.Prefix(chanName)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan T { return make(chan T, n) }, args)
	e.AddWsChanRefs(chanKey, "account")
	return out, nil
}

// WatchMyTrades streams new fills (account_trades) and order endings (account_order_updates).
func (e *Pacifica) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	return watchPrivate[*banexg.MyTrade](e, params, []string{WsAccOrders, WsAccTrades}, "mytrades")
}

func (e *Pacifica) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	return watchPrivate[*banexg.Balances](e, params, []string{WsAccInfo}, "balance")
}

func (e *Pacifica) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	return watchPrivate[[]*banexg.Position](e, params, []string{WsAccPos}, "positions")
}
