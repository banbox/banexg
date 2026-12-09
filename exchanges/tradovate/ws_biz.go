package tradovate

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

func chanKey(acc, kind string) string { return "tradovate|" + acc + "|" + kind }

func newChan[T any](n int) chan T { return make(chan T, n) }

// watchAcct returns the session of a watch. In replay mode no credentials are needed and nothing connects.
func (e *Tradovate) watchAcct(params map[string]interface{}) (*acct, *errs.Error) {
	if e.IsReplay() {
		return e.acctNamed(e.GetAccName(params)), nil
	}
	return e.acctOf(params)
}

// WatchOrderBooks streams the depth of market of symbols (full snapshots, at most limit levels per side, 0: all).
func (e *Tradovate) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.marketsOf(symbols)
	if err != nil {
		return nil, err
	}
	a, err := e.watchAcct(params)
	if err != nil {
		return nil, err
	}
	key := chanKey(a.name, "book")
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[*banexg.OrderBook], utils.SafeParams(params))
	e.AddWsChanRefs(key, symbols...)
	if e.IsReplay() { // replay: only record what the pushes need
		a.mu.Lock()
		for _, m := range markets {
			a.dSubs.add(ownerBook, names([]*banexg.Market{m}))
			a.dLimit[contractID(m)] = limit
		}
		a.mu.Unlock()
		return out, nil
	}
	a.keepAlive(a.md)
	if err = a.subDoms(ownerBook, markets, limit); err != nil {
		return nil, err
	}
	e.DumpWS("WatchOrderBooks", append([]string{a.name}, symbols...))
	return out, nil
}

func (e *Tradovate) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.marketsOf(symbols)
	if err != nil {
		return err
	}
	a, err := e.acctOf(params)
	if err != nil {
		return err
	}
	e.DelWsChanRefs(chanKey(a.name, "book"), symbols...)
	a.unsubDoms(ownerBook, markets)
	return nil
}

const ownerKline = "kline"

// WatchOHLCVs streams live bars: every update of the forming bar is pushed (same Time until it closes).
func (e *Tradovate) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	a, err := e.watchAcct(params)
	if err != nil {
		return nil, err
	}
	key := chanKey(a.name, "kline")
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[*banexg.PairTFKline], utils.SafeParams(params))
	for _, job := range jobs {
		desc, err := chartDesc(job[1])
		if err != nil {
			return nil, err
		}
		ms, err := e.marketsOf([]string{job[0]})
		if err != nil {
			return nil, err
		}
		e.AddWsChanRefs(key, job[0]+"|"+job[1])
		if e.IsReplay() {
			continue
		}
		a.keepAlive(a.md)
		cs := &chartSub{m: ms[0], tf: job[1], req: map[string]interface{}{"symbol": contractID(ms[0]),
			"chartDescription": desc, "timeRange": map[string]interface{}{"asMuchAsElements": 1}}}
		if err = a.startChart(cs); err != nil {
			return nil, err
		}
		a.mu.Lock()
		a.charts[job[0]+"|"+job[1]] = cs
		a.mu.Unlock()
		e.DumpWS("WatchOHLCVs", []string{a.name, job[0] + "|" + job[1] + "|" + idStr(cs.id)}) // the id routes replayed packets
	}
	return out, nil
}

func (e *Tradovate) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	a, err := e.acctOf(params)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		k := job[0] + "|" + job[1]
		e.DelWsChanRefs(chanKey(a.name, "kline"), k)
		a.mu.Lock()
		cs := a.charts[k]
		delete(a.charts, k)
		a.mu.Unlock()
		if cs != nil && cs.id != 0 {
			a.unsubChart(cs.id)
		}
	}
	return nil
}

// startChart requests the chart of a watcher; the packets are pushed to the kline channel.
func (a *acct) startChart(cs *chartSub) *errs.Error {
	id, err := a.subChart(cs.req, a.chartCons(cs))
	if err == nil {
		a.mu.Lock()
		cs.id = id
		a.mu.Unlock()
	}
	return err
}

func (a *acct) chartCons(cs *chartSub) func(*chartPacket) {
	return func(p *chartPacket) {
		for i := range p.Bars {
			k := barKline(&p.Bars[i])
			banexg.WriteOutChan(a.e.Exchange, chanKey(a.name, "kline"),
				&banexg.PairTFKline{Kline: *k, Symbol: cs.m.Symbol, TimeFrame: cs.tf}, true)
		}
	}
}

// watchPush connects the trading socket (fills and account changes are pushed on it) and returns the channel.
func watchPush[T any](e *Tradovate, name, kind string, params map[string]interface{}, refresh bool) (chan T, *acct, *errs.Error) {
	a, err := e.watchAcct(params)
	if err != nil {
		return nil, nil, err
	}
	key := chanKey(a.name, kind)
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[T], utils.SafeParams(params))
	e.AddWsChanRefs(key, a.name)
	a.mu.Lock()
	a.watch[kind] = true
	a.mu.Unlock()
	if !e.IsReplay() {
		if _, err = e.LoadMarkets(false, nil); err != nil {
			return nil, nil, err
		}
		a.keepAlive(a.user)
		if err = a.user.ensure(); err != nil {
			return nil, nil, err
		}
	}
	e.DumpWS(name, []string{a.name})
	return out, a, nil
}

// WatchMyTrades streams the account fills, one MyTrade per fill.
func (e *Tradovate) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	out, _, err := watchPush[*banexg.MyTrade](e, "WatchMyTrades", "mytrades", params, false)
	return out, err
}

// WatchBalance pushes the balance (as FetchBalance) after every change of the account.
func (e *Tradovate) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	out, a, err := watchPush[*banexg.Balances](e, "WatchBalance", "balance", params, true)
	if err == nil {
		a.schedule("balance")
	}
	return out, err
}

// WatchPositions pushes the full list of open positions (as FetchPositions) whenever a position changes.
func (e *Tradovate) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	out, a, err := watchPush[[]*banexg.Position](e, "WatchPositions", "positions", params, true)
	if err == nil {
		a.schedule("positions")
	}
	return out, err
}

// schedule refreshes a watched kind shortly after a change; changes within the delay coalesce into one request.
func (a *acct) schedule(kind string) {
	a.mu.Lock()
	if !a.watch[kind] || a.sched[kind] || a.e.IsReplay() {
		a.mu.Unlock()
		return
	}
	a.sched[kind] = true
	a.mu.Unlock()
	go func() {
		time.Sleep(100 * time.Millisecond)
		a.mu.Lock()
		delete(a.sched, kind)
		a.mu.Unlock()
		params := map[string]interface{}{banexg.ParamAccount: a.name}
		key := chanKey(a.name, kind)
		if kind == "balance" {
			if bal, err := a.e.FetchBalance(params); err != nil {
				log.Warn("tradovate balance refresh failed", zap.String("err", err.Short()))
			} else {
				banexg.WriteOutChan(a.e.Exchange, key, bal, true)
			}
		} else if pos, err := a.e.FetchPositions(nil, params); err != nil {
			log.Warn("tradovate positions refresh failed", zap.String("err", err.Short()))
		} else {
			banexg.WriteOutChan(a.e.Exchange, key, pos, true)
		}
	}()
}

// onEvent handles one pushed event of a socket (also used when replaying a recorded session).
func (a *acct) onEvent(c *wsConn, m *msg) {
	if raw, err := json.Marshal(m); err == nil {
		a.e.DumpWS("wsMsg", []string{a.name, c.role, string(raw)})
	}
	switch m.E {
	case evMd:
		var d struct {
			Quotes []quoteMsg `json:"quotes"`
			Doms   []domMsg   `json:"doms"`
		}
		if json.Unmarshal(m.D, &d) != nil {
			return
		}
		for i := range d.Quotes {
			a.onQuote(&d.Quotes[i])
		}
		for i := range d.Doms {
			a.onDom(&d.Doms[i])
		}
	case evChart:
		var d struct {
			Charts []chartPacket `json:"charts"`
		}
		if json.Unmarshal(m.D, &d) == nil {
			for i := range d.Charts {
				a.onChart(&d.Charts[i])
			}
		}
	case evProps:
		var p propsMsg
		if json.Unmarshal(m.D, &p) == nil {
			a.onProps(&p)
		}
	case evShutdown:
		log.Warn("tradovate server shutdown notice", zap.String("acc", a.name), zap.ByteString("data", m.D))
	}
}

func (a *acct) onQuote(q *quoteMsg) {
	a.mu.Lock()
	if _, ok := a.qSubs[idStr(q.ContractID)]; !ok {
		a.mu.Unlock()
		return
	}
	st := a.quotes[q.ContractID]
	if st == nil {
		st = &quoteState{entries: map[string]entry{}}
		a.quotes[q.ContractID] = st
	}
	for k, v := range q.Entries { // updates may carry only the changed entries
		st.entries[k] = v
	}
	st.ts = ts(q.Timestamp)
	a.mu.Unlock()
}

// onDom stores the last DOM and pushes the book to the watcher (a new OrderBook per update: readers keep
// the previous one).
func (a *acct) onDom(d *domMsg) {
	a.mu.Lock()
	if _, ok := a.dSubs[idStr(d.ContractID)]; !ok {
		a.mu.Unlock()
		return
	}
	a.dLast[d.ContractID] = d
	limit, watched := a.dLimit[d.ContractID]
	a.mu.Unlock()
	if watched {
		a.e.emitBook(a.name, d.book(a.e.symbolOf(d.ContractID), limit))
	}
}

func (a *acct) onChart(p *chartPacket) {
	a.mu.Lock()
	cons := a.cons[p.ID]
	if cons == nil {
		if len(a.orphan) < 16 && len(a.orphan[p.ID]) < 8 {
			a.orphan[p.ID] = append(a.orphan[p.ID], *p)
		}
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	cons(p)
}

func (e *Tradovate) emitBook(acc string, book *banexg.OrderBook) {
	e.OdBookLock.Lock()
	e.OrderBooks[book.Symbol] = book
	e.OdBookLock.Unlock()
	banexg.WriteOutChan(e.Exchange, chanKey(acc, "book"), book, true)
}

// book converts a DOM snapshot: bids descending, offers ascending, empty levels dropped.
func (d *domMsg) book(symbol string, limit int) *banexg.OrderBook {
	conv := func(rows []entry, desc bool) [][2]float64 {
		res := make([][2]float64, 0, len(rows))
		for _, r := range rows {
			if r.Size > 0 {
				res = append(res, [2]float64{r.Price, r.Size})
			}
		}
		slices.SortFunc(res, func(x, y [2]float64) int {
			if desc {
				return cmpF(y[0], x[0])
			}
			return cmpF(x[0], y[0])
		})
		if limit > 0 && len(res) > limit {
			res = res[:limit]
		}
		return res
	}
	bids, asks := conv(d.Bids, true), conv(d.Offers, false)
	t := ts(d.Timestamp)
	return banexg.NewOrderBook(symbol, t, t, asks, bids, 0, limit)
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

// onProps handles entity changes of the user stream: fills become MyTrades, everything else refreshes balance
// and positions.
func (a *acct) onProps(p *propsMsg) {
	switch p.EntityType {
	case "order":
		var o Order
		if json.Unmarshal(p.Entity, &o) == nil {
			a.mu.Lock()
			a.orders[o.ID] = &o
			a.mu.Unlock()
		}
	case "fill":
		var f Fill
		if json.Unmarshal(p.Entity, &f) != nil {
			return
		}
		a.onFill(&f)
		a.schedule("positions")
		a.schedule("balance")
	case "position":
		a.schedule("positions")
	case "cashBalance":
		a.schedule("balance")
	}
}

func (a *acct) onFill(f *Fill) {
	a.mu.Lock()
	if a.seen[f.ID] || !f.Active {
		a.mu.Unlock()
		return
	}
	a.seen[f.ID] = true
	cum := *a.addCum(f)
	od := a.orders[f.OrderID]
	a.mu.Unlock()
	mt := a.e.fillToMyTrade(f, od, cum)
	banexg.WriteOutChan(a.e.Exchange, chanKey(a.name, "mytrades"), mt, false)
}

// replayHandles re-creates watches and feeds recorded pushes when replaying a dump.
func (e *Tradovate) replayHandles() map[string]func(item *banexg.WsLog) *errs.Error {
	decode := func(item *banexg.WsLog) ([]string, *errs.Error) {
		var arr []string
		if err := json.Unmarshal([]byte(item.Content), &arr); err != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err)
		}
		return arr, nil
	}
	acc := func(arr []string) map[string]interface{} { return map[string]interface{}{banexg.ParamAccount: arr[0]} }
	withAcc := func(f func(arr []string) *errs.Error) func(item *banexg.WsLog) *errs.Error {
		return func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil || len(arr) == 0 {
				return err
			}
			return f(arr)
		}
	}
	return map[string]func(item *banexg.WsLog) *errs.Error{
		"WatchOrderBooks": withAcc(func(arr []string) *errs.Error {
			_, err := e.WatchOrderBooks(arr[1:], 0, acc(arr))
			return err
		}),
		"WatchOHLCVs": withAcc(func(arr []string) *errs.Error {
			a, err := e.watchAcct(acc(arr))
			if err != nil {
				return err
			}
			for _, j := range arr[1:] {
				parts := strings.Split(j, "|")
				if len(parts) < 3 {
					continue
				}
				if _, err = e.WatchOHLCVs([][2]string{{parts[0], parts[1]}}, acc(arr)); err != nil {
					return err
				}
				m, err := e.GetMarket(parts[0])
				if err != nil {
					return err
				}
				a.mu.Lock()
				a.cons[symID(parts[2])] = a.chartCons(&chartSub{m: m, tf: parts[1]})
				a.mu.Unlock()
			}
			return nil
		}),
		"WatchMyTrades": withAcc(func(arr []string) *errs.Error {
			_, err := e.WatchMyTrades(acc(arr))
			return err
		}),
		"WatchBalance": withAcc(func(arr []string) *errs.Error {
			_, err := e.WatchBalance(acc(arr))
			return err
		}),
		"WatchPositions": withAcc(func(arr []string) *errs.Error {
			_, err := e.WatchPositions(acc(arr))
			return err
		}),
		"wsMsg": withAcc(func(arr []string) *errs.Error {
			if len(arr) < 3 {
				return nil
			}
			var m msg
			if err := json.Unmarshal([]byte(arr[2]), &m); err != nil {
				return errs.New(errs.CodeUnmarshalFail, err)
			}
			a, err := e.watchAcct(acc(arr))
			if err != nil {
				return err
			}
			c := a.user
			if arr[1] == roleMd {
				c = a.md
			}
			a.onEvent(c, &m)
			return nil
		}),
	}
}
