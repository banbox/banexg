package lighter

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

// Subscription keys are Lighter channel names ("order_book/0"). Private ones carry the account index and
// get a fresh auth token at every (re)subscribe.
const (
	chBook     = "order_book"
	chTrade    = "trade"
	chStats    = "market_stats"
	chCandle   = "candle"
	chUserStat = "user_stats"
	chAllPos   = "account_all_positions"
	chAllOrds  = "account_all_orders"

	wsPingPeriod = 60 * time.Second // the server closes a connection silent for 2 minutes
)

func chanKey(parts ...string) string { return strings.Join(parts, "/") }

func (e *Lighter) wsClient(accName string) (*banexg.WsClient, *errs.Error) {
	return e.GetClient(e.GetHost(HostWs), "ws", accName)
}

// privateChan reports whether a channel needs the auth token inside the subscribe message.
func privateChan(key string) bool { return strings.HasPrefix(key, chAllOrds+"/") }

func (e *Lighter) subMsg(client *banexg.WsClient, method, key string) (map[string]interface{}, *errs.Error) {
	req := map[string]interface{}{"type": method, "channel": key}
	if method == "subscribe" && privateChan(key) {
		a, err := e.account(map[string]interface{}{banexg.ParamAccount: client.AccName}, true)
		if err != nil {
			return nil, err
		}
		if req["auth"], err = e.authToken(a); err != nil {
			return nil, err
		}
	}
	return req, nil
}

func makeHandleWsReCon(e *Lighter) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		e.books.reset()
		keys := client.GetSubKeys(connID)
		if len(keys) == 0 {
			return nil
		}
		return client.Subscribe(connID, keys, true)
	}
}

type wsEnvelope struct {
	Type    string          `json:"type"`
	Channel string          `json:"channel"`
	Error   *errBody        `json:"error"`
	Raw     json.RawMessage `json:"-"`
}

func makeHandleWsMsg(e *Lighter) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var env wsEnvelope
		if err := json.Unmarshal([]byte(item.Text), &env); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		if env.Error != nil {
			log.Error("ws error", zap.Int("code", env.Error.Code), zap.String("msg", env.Error.Message))
			return
		}
		name, arg, _ := strings.Cut(env.Channel, ":")
		seed := strings.HasPrefix(env.Type, "subscribed/")
		var err *errs.Error
		switch name {
		case chBook:
			err = e.handleWsBook(client, arg, seed, item.Text)
		case chTrade:
			err = e.handleWsTrades(client, arg, item.Text)
		case chStats:
			err = e.handleWsStats(client, item.Text)
		case chCandle:
			err = e.handleWsCandle(client, arg, item.Text)
		case chUserStat:
			err = e.handleWsUserStats(client, item.Text)
		case chAllPos:
			err = e.handleWsPositions(client, item.Text)
		case chAllOrds:
			err = e.handleWsOrders(client, seed, item.Text)
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("channel", env.Channel), zap.String("err", err.Short()))
		}
	}
}

func (e *Lighter) touch(client *banexg.WsClient, key string) {
	client.SetSubsKeyStamp(key, bntp.UTCStamp())
}

// ---- order book ----

type wsLevel struct {
	Price utils.Num `json:"price"`
	Size  utils.Num `json:"size"`
}

// applyLevels merges a delta (or snapshot) side into the price->size map; zero size removes the level.
func applyLevels(side map[float64]float64, rows []wsLevel) {
	for _, r := range rows {
		if r.Size == 0 {
			delete(side, float64(r.Price))
		} else {
			side[float64(r.Price)] = float64(r.Size)
		}
	}
}

// bookState is one market's local book plus the nonce of its last applied message.
type bookState struct {
	asks, bids map[float64]float64
	nonce      int64
}

// bookStore keeps local books by market id; it is touched by the single ws reader goroutine and reset on reconnect.
type bookStore struct {
	mu    sync.Mutex
	books map[string]*bookState
}

func (s *bookStore) reset() {
	s.mu.Lock()
	s.books = nil
	s.mu.Unlock()
}

// apply merges one message and reports false when the delta does not continue the local book (begin_nonce gap).
func (s *bookStore) apply(id string, seed bool, nonce, begin int64, asks, bids []wsLevel) (*bookState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.books == nil {
		s.books = map[string]*bookState{}
	}
	st := s.books[id]
	if seed || st == nil {
		if !seed {
			return nil, false // delta without a snapshot
		}
		st = &bookState{asks: map[float64]float64{}, bids: map[float64]float64{}}
		s.books[id] = st
	} else if begin != st.nonce {
		delete(s.books, id)
		return nil, false
	}
	applyLevels(st.asks, asks)
	applyLevels(st.bids, bids)
	st.nonce = nonce
	return st, true
}

// side returns the best limit levels (limit<=0: all) sorted as OdBookSide expects.
func sideOf(m map[float64]float64, isBuy bool, limit int) *banexg.OdBookSide {
	prices := make([]float64, 0, len(m))
	for p := range m {
		prices = append(prices, p)
	}
	if isBuy {
		sort.Sort(sort.Reverse(sort.Float64Slice(prices)))
	} else {
		sort.Float64s(prices)
	}
	if limit > 0 && len(prices) > limit {
		prices = prices[:limit]
	}
	rows := make([][2]float64, len(prices))
	for i, p := range prices {
		rows[i] = [2]float64{p, m[p]}
	}
	return banexg.NewOdBookSide(isBuy, len(rows), rows)
}

func (e *Lighter) handleWsBook(client *banexg.WsClient, id string, seed bool, text string) *errs.Error {
	var msg struct {
		Book struct {
			Asks  []wsLevel `json:"asks"`
			Bids  []wsLevel `json:"bids"`
			Nonce int64     `json:"nonce"`
			Begin int64     `json:"begin_nonce"`
		} `json:"order_book"`
		Timestamp int64 `json:"timestamp"`
	}
	if err := decode([]byte(text), &msg); err != nil {
		return err
	}
	b := &msg.Book
	st, ok := e.books.apply(id, seed, b.Nonce, b.Begin, b.Asks, b.Bids)
	if !ok {
		// continuity lost: resubscribe to receive a fresh snapshot
		key := chanKey(chBook, id)
		log.Warn("lighter order book gap, resubscribing", zap.String("market", id))
		if err := client.Unsubscribe([]string{key}); err != nil {
			return err
		}
		return client.Subscribe(0, []string{key}, false)
	}
	mid, _ := utils.Coerce[int64](id)
	m := e.marketByID(mid)
	if m == nil {
		return nil
	}
	e.touch(client, chanKey(chBook, id))
	limits, lock := client.LockOdBookLimits()
	limit := limits[m.Symbol]
	lock.Unlock()
	e.books.mu.Lock()
	ob := &banexg.OrderBook{Symbol: m.Symbol, TimeStamp: msg.Timestamp, Nonce: b.Nonce, Limit: limit,
		Asks: sideOf(st.asks, false, limit), Bids: sideOf(st.bids, true, limit)}
	e.books.mu.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix(chBook), ob, true)
	return nil
}

// ---- public streams ----

func (e *Lighter) handleWsTrades(client *banexg.WsClient, id, text string) *errs.Error {
	var msg struct {
		Trades []tradeRow `json:"trades"`
	}
	if err := decode([]byte(text), &msg); err != nil {
		return err
	}
	e.touch(client, chanKey(chTrade, id))
	for i := range msg.Trades {
		t := &msg.Trades[i]
		side := banexg.OdSideBuy // the taker side: a maker ask is hit by a buyer
		if !t.IsMakerAsk {
			side = banexg.OdSideSell
		}
		amount, price := fnum(t.Size), fnum(t.Price)
		banexg.WriteOutChan(e.Exchange, client.Prefix(chTrade), &banexg.Trade{ID: string(t.TradeID), Symbol: e.symbolOf(t.MarketID),
			Side: side, Type: banexg.OdTypeLimit, Amount: amount, Price: price, Cost: amount * price, Timestamp: t.Timestamp}, true)
	}
	return nil
}

func (e *Lighter) handleWsStats(client *banexg.WsClient, text string) *errs.Error {
	var msg struct {
		Stats market `json:"market_stats"`
	}
	if err := decode([]byte(text), &msg); err != nil {
		return err
	}
	m := e.marketByID(msg.Stats.MarketID)
	if m == nil || msg.Stats.MarkPrice == 0 {
		return nil
	}
	px := fnum(msg.Stats.MarkPrice)
	e.touch(client, chanKey(chStats, itoa(msg.Stats.MarketID)))
	e.MarkPriceLock.Lock()
	if e.MarkPrices[m.Type] == nil {
		e.MarkPrices[m.Type] = map[string]float64{}
	}
	e.MarkPrices[m.Type][m.Symbol] = px
	e.MarkPriceLock.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), map[string]float64{m.Symbol: px}, true)
	return nil
}

func (e *Lighter) handleWsCandle(client *banexg.WsClient, arg, text string) *errs.Error {
	var msg struct {
		Candles []candle `json:"candles"`
	}
	if err := decode([]byte(text), &msg); err != nil {
		return err
	}
	id, tf, _ := strings.Cut(arg, ":")
	mid, _ := utils.Coerce[int64](id)
	m := e.marketByID(mid)
	if m == nil {
		return nil
	}
	e.touch(client, chanKey(chCandle, id, tf))
	for _, c := range msg.Candles {
		banexg.WriteOutChan(e.Exchange, client.Prefix(chCandle), &banexg.PairTFKline{Symbol: m.Symbol, TimeFrame: tf,
			Kline: banexg.Kline{Time: c.T, Open: fnum(c.O), High: fnum(c.H), Low: fnum(c.L), Close: fnum(c.C), Volume: fnum(c.V), Quote: fnum(c.Q)}}, true)
	}
	return nil
}

// ---- private streams ----

func (e *Lighter) handleWsUserStats(client *banexg.WsClient, text string) *errs.Error {
	var msg struct {
		Stats struct {
			Collateral utils.Num `json:"collateral"`
			Available  utils.Num `json:"available_balance"`
		} `json:"stats"`
		Timestamp int64 `json:"timestamp"`
	}
	if err := decode([]byte(text), &msg); err != nil {
		return err
	}
	b := newBalances(msg.Timestamp, nil)
	putAsset(b, usdc, fnum(msg.Stats.Collateral), fnum(msg.Stats.Available), 0)
	if acc, err := e.GetAccount(client.AccName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[banexg.MarketLinear] = b
		acc.LockBalance.Unlock()
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), b, true)
	return nil
}

func (e *Lighter) handleWsPositions(client *banexg.WsClient, text string) *errs.Error {
	var msg struct {
		Positions map[string]json.RawMessage `json:"positions"`
		Time      int64                      `json:"transaction_time"` // microseconds
	}
	if err := decode([]byte(text), &msg); err != nil {
		return err
	}
	ts := e.MilliSeconds()
	list := make([]*banexg.Position, 0, len(msg.Positions))
	for _, raw := range msg.Positions {
		p, info, err := utils.DecodeItem[position](raw)
		if err != nil {
			return err
		}
		if pos := e.parsePosition(p, info, ts); pos != nil {
			list = append(list, pos)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Symbol < list[j].Symbol })
	if a, err := e.account(map[string]interface{}{banexg.ParamAccount: client.AccName}, false); err == nil {
		e.cachePositions(a, list)
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), list, true)
	return nil
}

// handleWsOrders turns order pushes into per-fill MyTrades through the cumulative fill tracker.
func (e *Lighter) handleWsOrders(client *banexg.WsClient, seed bool, text string) *errs.Error {
	var msg struct {
		Orders map[string][]json.RawMessage `json:"orders"`
	}
	if err := decode([]byte(text), &msg); err != nil {
		return err
	}
	for _, rows := range msg.Orders {
		for _, raw := range rows {
			o, info, err := utils.DecodeItem[order](raw)
			if err != nil {
				return err
			}
			if mt := e.fills.MyTrade(e.Exchange, e.parseOrder(o, info), seed); mt != nil {
				banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), mt, true)
			}
		}
	}
	return nil
}

// ---- Watch / UnWatch ----

func watchOn[T any](e *Lighter, accName string, keys, refs []string, chanName string, params map[string]interface{}) (chan T, *errs.Error) {
	client, err := e.wsClient(accName)
	if err != nil {
		return nil, err
	}
	if err := client.Subscribe(0, keys, false); err != nil {
		return nil, err
	}
	ck := client.Prefix(chanName)
	out := banexg.GetWsOutChan(e.Exchange, ck, func(n int) chan T { return make(chan T, n) }, params)
	e.AddWsChanRefs(ck, refs...)
	return out, nil
}

func (e *Lighter) unwatchOn(keys, refs []string, chanName string) *errs.Error {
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

// marketKeys maps symbols to chanKey(ch, marketID[, extra(i)]).
func (e *Lighter) marketKeys(ch string, symbols []string, params map[string]interface{}, extra func(i int) string) ([]string, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	keys := make([]string, len(symbols))
	for i, sym := range symbols {
		m, err := e.GetArgsMarket(sym, paramsCopy(params))
		if err != nil {
			return nil, err
		}
		keys[i] = chanKey(ch, m.ID)
		if extra != nil {
			keys[i] = chanKey(ch, m.ID, extra(i))
		}
	}
	return keys, nil
}

// WatchOrderBooks streams the full book maintained from the nonce-checked order_book deltas (limit trims the sides).
func (e *Lighter) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	keys, err := e.marketKeys(chBook, symbols, params, nil)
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
	return watchOn[*banexg.OrderBook](e, "", keys, symbols, chBook, params)
}

func (e *Lighter) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.marketKeys(chBook, symbols, params, nil)
	if err != nil {
		return err
	}
	return e.unwatchOn(keys, symbols, chBook)
}

func (e *Lighter) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	keys, err := e.marketKeys(chTrade, symbols, params, nil)
	if err != nil {
		return nil, err
	}
	return watchOn[*banexg.Trade](e, "", keys, symbols, chTrade, params)
}

func (e *Lighter) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.marketKeys(chTrade, symbols, params, nil)
	if err != nil {
		return err
	}
	return e.unwatchOn(keys, symbols, chTrade)
}

func (e *Lighter) candleKeys(jobs [][2]string, params map[string]interface{}) ([]string, []string, *errs.Error) {
	symbols := make([]string, len(jobs))
	refs := make([]string, len(jobs))
	for i, job := range jobs {
		if _, err := e.TimeFrame(job[1]); err != nil {
			return nil, nil, err
		}
		symbols[i], refs[i] = job[0], job[0]+"|"+job[1]
	}
	keys, err := e.marketKeys(chCandle, symbols, params, func(i int) string { return timeFrameMap[jobs[i][1]] })
	return keys, refs, err
}

func (e *Lighter) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	keys, refs, err := e.candleKeys(jobs, params)
	if err != nil {
		return nil, err
	}
	return watchOn[*banexg.PairTFKline](e, "", keys, refs, chCandle, params)
}

func (e *Lighter) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	keys, refs, err := e.candleKeys(jobs, params)
	if err != nil {
		return err
	}
	return e.unwatchOn(keys, refs, chCandle)
}

func (e *Lighter) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	keys, err := e.marketKeys(chStats, symbols, params, nil)
	if err != nil {
		return nil, err
	}
	return watchOn[map[string]float64](e, "", keys, symbols, "markPrice", params)
}

func (e *Lighter) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.marketKeys(chStats, symbols, params, nil)
	if err != nil {
		return err
	}
	return e.unwatchOn(keys, symbols, "markPrice")
}

// watchAccount subscribes account channels (keyed by the account index) on the account's own connection.
func watchAccount[T any](e *Lighter, params map[string]interface{}, channels []string, chanName string, signed bool) (chan T, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	a, err := e.account(args, signed)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(channels))
	for i, ch := range channels {
		keys[i] = chanKey(ch, itoa(a.index))
	}
	return watchOn[T](e, a.name, keys, []string{"account"}, chanName, args)
}

// WatchMyTrades reports fills derived from account_all_orders pushes (needs the API private key for the auth token).
func (e *Lighter) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	return watchAccount[*banexg.MyTrade](e, params, []string{chAllOrds}, "mytrades", true)
}

// WatchBalance streams the USDC margin account (user_stats).
func (e *Lighter) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	return watchAccount[*banexg.Balances](e, params, []string{chUserStat}, "balance", false)
}

func (e *Lighter) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	return watchAccount[[]*banexg.Position](e, params, []string{chAllPos}, "positions", false)
}
