package ctrader

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

func (e *CTrader) chanKey(acc, kind string) string { return "ctrader|" + acc + "|" + kind }

func newChan[T any](n int) chan T { return make(chan T, n) }

// tfOf maps a trendbar period back to the banexg timeframe.
func tfOf(period int) string {
	for tf, p := range periods {
		if p == period {
			return tf
		}
	}
	return ""
}

// watchSess returns the session of a watch. In replay mode no credentials are needed and nothing connects.
func (e *CTrader) watchSess(params map[string]interface{}) (*sess, *errs.Error) {
	if e.IsReplay() {
		e.lock.Lock()
		defer e.lock.Unlock()
		name := e.GetAccName(params)
		if e.sessions[name] == nil {
			e.sessions[name] = newSess(e, name)
		}
		return e.sessions[name], nil
	}
	return e.sessOf(params)
}

// WatchOrderBooks streams the book of symbols: spot quotes give the best bid/ask, depth quotes (when the broker
// offers them) the deeper levels. Every message is a full snapshot with at most `limit` levels per side (0: all).
func (e *CTrader) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	s, err := e.watchSess(params)
	if err != nil {
		return nil, err
	}
	key := e.chanKey(s.acc, "book")
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[*banexg.OrderBook], utils.SafeParams(params))
	syms := make([]string, len(markets))
	for i, m := range markets {
		syms[i] = m.Symbol
	}
	e.AddWsChanRefs(key, syms...)
	ids := marketIDs(markets)
	if e.IsReplay() { // replay: only record what the pushes need
		s.mu.Lock()
		for _, id := range ids {
			s.spots[id] = map[string]bool{"book": true}
			s.depth[id] = limit
		}
		s.mu.Unlock()
		return out, nil
	}
	s.setKeep(true)
	if err = s.subSpots("book", ids); err != nil {
		return nil, err
	}
	if err = s.subDepth(ids, limit); err != nil {
		log.Warn("ctrader depth quotes unavailable, top of book only", zap.String("err", err.Short()))
	}
	e.DumpWS("WatchOrderBooks", syms)
	return out, nil
}

func (e *CTrader) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return err
	}
	s, err := e.sessOf(params)
	if err != nil {
		return err
	}
	ids := marketIDs(markets)
	syms := make([]string, len(markets))
	for i, m := range markets {
		syms[i] = m.Symbol
	}
	e.DelWsChanRefs(e.chanKey(s.acc, "book"), syms...)
	s.unsubDepth(ids)
	s.unsubSpots("book", ids)
	return nil
}

// WatchOHLCVs streams live trendbars: every update of the forming bar is pushed (same Time until it closes).
func (e *CTrader) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	s, err := e.watchSess(params)
	if err != nil {
		return nil, err
	}
	key := e.chanKey(s.acc, "kline")
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[*banexg.PairTFKline], utils.SafeParams(params))
	for _, job := range jobs {
		m, period, err := e.barJob(job)
		if err != nil {
			return nil, err
		}
		e.AddWsChanRefs(key, job[0]+"|"+job[1])
		if e.IsReplay() {
			s.mu.Lock()
			s.bars[barKey(marketID(m), period)] = true
			s.mu.Unlock()
			continue
		}
		s.setKeep(true)
		if err = s.subSpots("kline", []int64{marketID(m)}); err != nil {
			return nil, err
		}
		if err = s.subBars(marketID(m), period, true); err != nil {
			return nil, err
		}
		e.DumpWS("WatchOHLCVs", []string{job[0] + "|" + job[1]})
	}
	return out, nil
}

func (e *CTrader) barJob(job [2]string) (*banexg.Market, int, *errs.Error) {
	period, ok := periods[job[1]]
	if !ok {
		return nil, 0, errs.NewMsg(errs.CodeInvalidTimeFrame, "ctrader does not support timeframe %q", job[1])
	}
	markets, err := e.symbolMarkets([]string{job[0]})
	if err != nil {
		return nil, 0, err
	}
	return markets[0], period, nil
}

func (e *CTrader) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	s, err := e.sessOf(params)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		m, period, err := e.barJob(job)
		if err != nil {
			return err
		}
		e.DelWsChanRefs(e.chanKey(s.acc, "kline"), job[0]+"|"+job[1])
		if err = s.subBars(marketID(m), period, false); err != nil {
			return err
		}
		s.unsubSpots("kline", []int64{marketID(m)})
	}
	return nil
}

// watchPush connects the account (executions and account updates are pushed on any authorized connection) and
// returns the output channel of a push kind.
func watchPush[T any](e *CTrader, name, kind string, params map[string]interface{}, refresh bool) (chan T, *sess, *errs.Error) {
	s, err := e.watchSess(params)
	if err != nil {
		return nil, nil, err
	}
	key := e.chanKey(s.acc, kind)
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[T], utils.SafeParams(params))
	e.AddWsChanRefs(key, s.acc)
	s.mu.Lock()
	if refresh {
		s.watch[kind] = true
	}
	s.mu.Unlock()
	if !e.IsReplay() {
		s.setKeep(true)
		if err = s.ensure(); err != nil {
			return nil, nil, err
		}
	}
	e.DumpWS(name, []string{s.acc})
	return out, s, nil
}

// WatchMyTrades streams the account fills: one MyTrade per deal of an execution event.
func (e *CTrader) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	out, _, err := watchPush[*banexg.MyTrade](e, "WatchMyTrades", "mytrades", params, false)
	return out, err
}

// WatchBalance pushes the balance (as FetchBalance) after every fill, swap, deposit/withdrawal and account update.
func (e *CTrader) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	out, s, err := watchPush[*banexg.Balances](e, "WatchBalance", "balance", params, true)
	if err == nil {
		s.schedule("balance")
	}
	return out, err
}

// WatchPositions pushes the full list of open positions (as FetchPositions) whenever a position changes.
func (e *CTrader) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	out, s, err := watchPush[[]*banexg.Position](e, "WatchPositions", "positions", params, true)
	if err == nil {
		s.schedule("positions")
	}
	return out, err
}

// schedule refreshes a watched kind (balance / positions) shortly after a change; changes within the delay
// coalesce into one request. The refresh needs the network: nothing happens in replay mode.
func (s *sess) schedule(kind string) {
	s.mu.Lock()
	if !s.watch[kind] || s.sched[kind] || s.e.IsReplay() {
		s.mu.Unlock()
		return
	}
	s.sched[kind] = true
	s.mu.Unlock()
	go func() {
		time.Sleep(100 * time.Millisecond)
		s.mu.Lock()
		delete(s.sched, kind)
		s.mu.Unlock()
		params := map[string]interface{}{banexg.ParamAccount: s.acc}
		key := s.e.chanKey(s.acc, kind)
		if kind == "balance" {
			if bal, err := s.e.FetchBalance(params); err != nil {
				log.Warn("ctrader balance refresh failed", zap.String("err", err.Short()))
			} else {
				banexg.WriteOutChan(s.e.Exchange, key, bal, true)
			}
		} else if pos, err := s.e.FetchPositions(nil, params); err != nil {
			log.Warn("ctrader positions refresh failed", zap.String("err", err.Short()))
		} else {
			banexg.WriteOutChan(s.e.Exchange, key, pos, true)
		}
	}()
}

// afterReconnect re-pushes balance and positions: changes during the outage were not delivered.
func (e *CTrader) afterReconnect(s *sess) {
	s.schedule("balance")
	s.schedule("positions")
}

// handle processes one pushed frame (also used when replaying a recorded session).
func (s *sess) handle(f *Frame) {
	switch f.PayloadType {
	case ptSpotEvent:
		s.onSpot(f.Payload)
	case ptDepthEvent:
		s.onDepth(f.Payload)
	case ptExecEvent:
		s.onExec(f.Payload)
	case ptTraderUpdate:
		s.schedule("balance")
	case ptTokenInvalid, ptClientDisc, ptAccountDisc:
		log.Warn("ctrader session ended by the server", zap.String("acc", s.acc), zap.Int("type", f.PayloadType),
			zap.ByteString("payload", f.Payload))
		s.mu.Lock()
		ws := s.ws
		s.mu.Unlock()
		if ws != nil {
			s.drop(ws) // reconnects (and renews the token) when something is watched
		}
	}
}

func (s *sess) onSpot(raw json.RawMessage) {
	var ev SpotEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}
	e := s.e
	s.mu.Lock()
	owners := s.spots[ev.SymbolID]
	if owners == nil {
		s.mu.Unlock()
		return
	}
	q := s.quotes[ev.SymbolID]
	if q == nil {
		q = &quote{}
		s.quotes[ev.SymbolID] = q
	}
	if ev.Bid > 0 {
		q.bid = px(ev.Bid)
	}
	if ev.Ask > 0 {
		q.ask = px(ev.Ask)
	}
	if ev.SessionClose > 0 {
		q.sessionClose = px(ev.SessionClose)
	}
	q.ts = ev.Timestamp
	if q.ts == 0 {
		q.ts = e.MilliSeconds()
	}
	bid, ask, ts := q.bid, q.ask, q.ts
	_, hasDepth := s.depth[ev.SymbolID]
	bookOwner := owners["book"]
	var bars []Trendbar
	for _, tb := range ev.Trendbar {
		if s.bars[barKey(ev.SymbolID, int(tb.Period))] {
			bars = append(bars, tb)
		}
	}
	s.mu.Unlock()
	symbol := e.symbolOf(ev.SymbolID)
	if bookOwner && !hasDepth && bid > 0 && ask > 0 {
		banexg.WriteOutChan(e.Exchange, e.chanKey(s.acc, "book"), e.QuoteBook(symbol, bid, 0, ask, 0, ts), true)
	}
	for i := range bars {
		banexg.WriteOutChan(e.Exchange, e.chanKey(s.acc, "kline"), &banexg.PairTFKline{Kline: *barOf(&bars[i]),
			Symbol: symbol, TimeFrame: tfOf(int(bars[i].Period))}, true)
	}
}

func (e *CTrader) emitBook(acc string, book *banexg.OrderBook) {
	e.OdBookLock.Lock()
	e.OrderBooks[book.Symbol] = book
	e.OdBookLock.Unlock()
	banexg.WriteOutChan(e.Exchange, e.chanKey(acc, "book"), book, true)
}

// onDepth applies depth quote changes (a quote is added by id, removed by id) and pushes the whole book.
func (s *sess) onDepth(raw json.RawMessage) {
	var ev DepthEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}
	s.mu.Lock()
	limit, ok := s.depth[ev.SymbolID]
	if !ok {
		s.mu.Unlock()
		return
	}
	book := s.books[ev.SymbolID]
	if book == nil {
		book = map[int64]depthQ{}
		s.books[ev.SymbolID] = book
	}
	for _, id := range ev.DeletedQuotes {
		delete(book, id)
	}
	for _, q := range ev.NewQuotes {
		if q.Bid > 0 {
			book[q.ID] = depthQ{isBid: true, price: px(q.Bid), size: vol(q.Size)}
		} else if q.Ask > 0 {
			book[q.ID] = depthQ{price: px(q.Ask), size: vol(q.Size)}
		}
	}
	var bids, asks [][2]float64
	for _, q := range book {
		if q.isBid {
			bids = append(bids, [2]float64{q.price, q.size})
		} else {
			asks = append(asks, [2]float64{q.price, q.size})
		}
	}
	s.mu.Unlock()
	slices.SortFunc(bids, func(a, b [2]float64) int { return cmpF(b[0], a[0]) })
	slices.SortFunc(asks, func(a, b [2]float64) int { return cmpF(a[0], b[0]) })
	if limit > 0 {
		bids, asks = bids[:min(limit, len(bids))], asks[:min(limit, len(asks))]
	}
	now := s.e.MilliSeconds()
	s.e.emitBook(s.acc, banexg.NewOrderBook(s.e.symbolOf(ev.SymbolID), now, now, asks, bids, 0, limit))
}

func cmpF(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (s *sess) onExec(raw json.RawMessage) {
	ev, info, err := utils.DecodeItem[ExecEvent](raw)
	if err != nil {
		log.Warn("ctrader invalid execution event", zap.String("err", err.Short()))
		return
	}
	s.mu.Lock()
	acc := s.info
	s.mu.Unlock()
	if ev.Deal != nil {
		if t := int(ev.ExecutionType); t == exOrderFilled || t == exPartialFill {
			banexg.WriteOutChan(s.e.Exchange, s.e.chanKey(s.acc, "mytrades"), s.e.dealToMyTrade(ev.Deal, ev.Order, acc, info), false)
		}
	}
	if t := int(ev.ExecutionType); ev.Deal != nil || t == exSwap || t == exDepositWithdraw {
		s.schedule("balance")
	}
	if ev.Position != nil || ev.Deal != nil {
		s.schedule("positions")
	}
}

// replayHandles re-creates watches and feeds recorded pushes when replaying a dump.
func (e *CTrader) replayHandles() map[string]func(item *banexg.WsLog) *errs.Error {
	decode := func(item *banexg.WsLog) ([]string, *errs.Error) {
		var arr []string
		if err := json.Unmarshal([]byte(item.Content), &arr); err != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err)
		}
		return arr, nil
	}
	acc := func(arr []string) map[string]interface{} { return map[string]interface{}{banexg.ParamAccount: arr[0]} }
	return map[string]func(item *banexg.WsLog) *errs.Error{
		"WatchOrderBooks": func(item *banexg.WsLog) *errs.Error {
			symbols, err := decode(item)
			if err != nil || len(symbols) == 0 {
				return err
			}
			_, err = e.WatchOrderBooks(symbols, 0, nil)
			return err
		},
		"WatchOHLCVs": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil {
				return err
			}
			for _, a := range arr {
				sym, tf, _ := strings.Cut(a, "|")
				if _, err = e.WatchOHLCVs([][2]string{{sym, tf}}, nil); err != nil {
					return err
				}
			}
			return nil
		},
		"WatchMyTrades": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil || len(arr) == 0 {
				return err
			}
			_, err = e.WatchMyTrades(acc(arr))
			return err
		},
		"WatchBalance": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil || len(arr) == 0 {
				return err
			}
			_, err = e.WatchBalance(acc(arr))
			return err
		},
		"WatchPositions": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil || len(arr) == 0 {
				return err
			}
			_, err = e.WatchPositions(acc(arr))
			return err
		},
		"wsMsg": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil || len(arr) < 2 {
				return err
			}
			var f Frame
			if err_ := json.Unmarshal([]byte(arr[1]), &f); err_ != nil {
				return errs.New(errs.CodeUnmarshalFail, err_)
			}
			s, err := e.watchSess(acc(arr))
			if err != nil {
				return err
			}
			s.handle(&f)
			return nil
		},
	}
}
