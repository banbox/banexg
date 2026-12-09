package tradovate

import (
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

// subSet counts the owners of subscriptions: the server subscription exists while any owner holds it.
type subSet map[string]map[string]bool

// add registers owner on keys and returns the keys nobody held before.
func (s subSet) add(owner string, keys []string) []string {
	var fresh []string
	for _, k := range keys {
		if s[k] == nil {
			s[k] = map[string]bool{}
			fresh = append(fresh, k)
		}
		s[k][owner] = true
	}
	return fresh
}

// del removes owner from keys and returns the keys nobody holds any more.
func (s subSet) del(owner string, keys []string) []string {
	var gone []string
	for _, k := range keys {
		if m := s[k]; m != nil {
			delete(m, owner)
			if len(m) == 0 {
				delete(s, k)
				gone = append(gone, k)
			}
		}
	}
	return gone
}

func (s subSet) keys() []string {
	res := make([]string, 0, len(s))
	for k := range s {
		res = append(res, k)
	}
	return res
}

type quoteState struct {
	entries map[string]entry
	ts      int64
}

// chartSub is a live chart subscription of a watcher.
type chartSub struct {
	m   *banexg.Market
	tf  string
	id  int64
	req map[string]interface{}
}

// cumFill is the cumulative fill of an order seen on the user stream.
type cumFill struct{ qty, cost float64 }

// acct is the session of one credential account: login, the two sockets and the state fed by their pushes.
type acct struct {
	e    *Tradovate
	name string

	loginMu sync.Mutex // serializes login/renewal
	mu      sync.Mutex // guards everything below
	tok     *token
	acc     *Account
	user    *wsConn
	md      *wsConn

	quotes map[int64]*quoteState // by contract id
	qSubs  subSet                // quote subscriptions by symbol
	dSubs  subSet                // DOM subscriptions by symbol
	dLimit map[int64]int         // DOM depth of the book watcher
	dLast  map[int64]*domMsg     // last DOM by contract id
	charts map[string]*chartSub  // watcher charts by "symbol|timeframe"
	cons   map[int64]func(*chartPacket)
	orphan map[int64][]chartPacket

	watch   map[string]bool
	sched   map[string]bool
	seen    map[int64]bool // fill ids already handled
	orders  map[int64]*Order
	cum     map[int64]*cumFill
	renewer bool
}

func newAcct(e *Tradovate, name string) *acct {
	a := &acct{e: e, name: name, quotes: map[int64]*quoteState{}, qSubs: subSet{}, dSubs: subSet{}, dLimit: map[int64]int{},
		dLast: map[int64]*domMsg{}, charts: map[string]*chartSub{}, cons: map[int64]func(*chartPacket){},
		orphan: map[int64][]chartPacket{}, watch: map[string]bool{}, sched: map[string]bool{}, seen: map[int64]bool{},
		orders: map[int64]*Order{}, cum: map[int64]*cumFill{}}
	a.user, a.md = newConn(a, roleUser, HostWs), newConn(a, roleMd, HostMd)
	return a
}

func (a *acct) currentToken() *token {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tok
}

func (a *acct) close() {
	a.user.close()
	a.md.close()
}

// keepAlive keeps the sockets reconnecting and the session renewed while something is watched.
func (a *acct) keepAlive(c *wsConn) {
	c.setKeep(true)
	a.mu.Lock()
	start := !a.renewer
	a.renewer = true
	a.mu.Unlock()
	if start {
		go func() {
			for range time.Tick(time.Minute) {
				a.mu.Lock()
				done := a.user.closed
				a.mu.Unlock()
				if done {
					return
				}
				if _, err := a.token(); err != nil {
					log.Warn("tradovate session renewal failed", zap.String("acc", a.name), zap.String("err", err.Short()))
				}
			}
		}()
	}
}

// ---- market data subscriptions ----

func (a *acct) subSymbols(c *wsConn, endpoint string, fresh []string, undo func([]string)) *errs.Error {
	for i, sym := range fresh {
		if err := c.call(endpoint, map[string]interface{}{"symbol": symID(sym)}, nil, nil); err != nil {
			undo(fresh[i:])
			return err
		}
	}
	return nil
}

// subQuotes subscribes quotes of markets for an owner.
func (a *acct) subQuotes(owner string, markets []*banexg.Market) *errs.Error {
	a.mu.Lock()
	fresh := a.qSubs.add(owner, names(markets))
	a.mu.Unlock()
	return a.subSymbols(a.md, epQuoteSub, fresh, func(rest []string) {
		a.mu.Lock()
		a.qSubs.del(owner, names(markets))
		a.mu.Unlock()
	})
}

func (a *acct) unsubQuotes(owner string, markets []*banexg.Market) {
	a.mu.Lock()
	gone := a.qSubs.del(owner, names(markets))
	for _, k := range gone {
		delete(a.quotes, symID(k))
	}
	a.mu.Unlock()
	for _, k := range gone {
		_ = a.md.call(epQuoteUn, map[string]interface{}{"symbol": symID(k)}, nil, nil)
	}
}

func (a *acct) subDoms(owner string, markets []*banexg.Market, limit int) *errs.Error {
	a.mu.Lock()
	fresh := a.dSubs.add(owner, names(markets))
	if owner == ownerBook {
		for _, m := range markets {
			a.dLimit[contractID(m)] = limit
		}
	}
	a.mu.Unlock()
	return a.subSymbols(a.md, epDomSub, fresh, func(rest []string) {
		a.mu.Lock()
		a.dSubs.del(owner, names(markets))
		a.mu.Unlock()
	})
}

func (a *acct) unsubDoms(owner string, markets []*banexg.Market) {
	a.mu.Lock()
	gone := a.dSubs.del(owner, names(markets))
	for _, k := range gone {
		delete(a.dLast, symID(k))
		delete(a.dLimit, symID(k))
	}
	a.mu.Unlock()
	for _, k := range gone {
		_ = a.md.call(epDomUn, map[string]interface{}{"symbol": symID(k)}, nil, nil)
	}
}

const ownerBook = "book"

// names returns the subscription keys (contract ids as text) of markets.
func names(markets []*banexg.Market) []string {
	res := make([]string, len(markets))
	for i, m := range markets {
		res[i] = idStr(contractID(m))
	}
	return res
}

// symID converts a subscription key back to the numeric contract id the md endpoints accept as "symbol".
func symID(k string) int64 {
	n, _ := strconv.ParseInt(k, 10, 64)
	return n
}

// getQuotes returns the last quote of markets by contract id, subscribing temporarily. Markets without a quote
// within the wait (closed market, no entitlement) are missing from the result.
func (a *acct) getQuotes(markets []*banexg.Market) (map[int64]*quoteState, *errs.Error) {
	a.e.lock.Lock()
	a.e.subSeq++
	owner := "rest" + strconv.Itoa(a.e.subSeq)
	a.e.lock.Unlock()
	if err := a.subQuotes(owner, markets); err != nil {
		return nil, err
	}
	defer a.unsubQuotes(owner, markets)
	res := map[int64]*quoteState{}
	end := time.Now().Add(a.e.tm.quote)
	for {
		a.mu.Lock()
		for _, m := range markets {
			if q := a.quotes[contractID(m)]; q != nil && len(q.entries) > 0 {
				cp := &quoteState{ts: q.ts, entries: make(map[string]entry, len(q.entries))}
				for k, v := range q.entries {
					cp.entries[k] = v
				}
				res[contractID(m)] = cp
			}
		}
		a.mu.Unlock()
		if len(res) == len(markets) || time.Now().After(end) {
			return res, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// getBook returns the last DOM of a market, subscribing temporarily.
func (a *acct) getBook(m *banexg.Market) (*domMsg, *errs.Error) {
	a.e.lock.Lock()
	a.e.subSeq++
	owner := "rest" + strconv.Itoa(a.e.subSeq)
	a.e.lock.Unlock()
	if err := a.subDoms(owner, []*banexg.Market{m}, 0); err != nil {
		return nil, err
	}
	defer a.unsubDoms(owner, []*banexg.Market{m})
	end := time.Now().Add(a.e.tm.quote)
	for {
		a.mu.Lock()
		d := a.dLast[contractID(m)]
		a.mu.Unlock()
		if d != nil || time.Now().After(end) {
			if d == nil {
				return nil, errs.NewMsg(errs.CodeMarketUnavailable, "no order book for %s (market closed or no market data subscription)", m.Symbol)
			}
			return d, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// subChart requests a chart. The response hook registers cons for the subscription id synchronously in the read
// loop and replays packets that arrived earlier. It returns the subscription id.
func (a *acct) subChart(body map[string]interface{}, cons func(*chartPacket)) (int64, *errs.Error) {
	var id int64
	hook := func(m *msg) {
		var r struct {
			RealtimeID     int64 `json:"realtimeId"`
			SubscriptionID int64 `json:"subscriptionId"`
			HistoricalID   int64 `json:"historicalId"`
		}
		if json.Unmarshal(m.D, &r) != nil {
			return
		}
		// The official examples match packets by realtimeId (subscriptionId in older answers) and cancel with it;
		// the historical id is registered too in case packets carry it.
		cid := r.RealtimeID
		if cid == 0 {
			cid = r.SubscriptionID
		}
		if cid == 0 {
			cid = r.HistoricalID
		}
		a.mu.Lock()
		id = cid
		var early []chartPacket
		for _, k := range []int64{cid, r.HistoricalID} {
			if k == 0 {
				continue
			}
			a.cons[k] = cons
			early = append(early, a.orphan[k]...)
			delete(a.orphan, k)
		}
		a.mu.Unlock()
		for i := range early {
			cons(&early[i])
		}
	}
	if err := a.md.call(epChart, body, nil, hook); err != nil {
		return 0, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if id == 0 {
		return 0, errs.NewMsg(errs.CodeInvalidResponse, "md/getChart answered without a subscription id")
	}
	return id, nil
}

func (a *acct) unsubChart(id int64) {
	a.mu.Lock()
	delete(a.cons, id)
	a.mu.Unlock()
	_ = a.md.call(epChartUn, map[string]interface{}{"subscriptionId": id}, nil, nil)
}

// restore re-establishes the subscriptions after an automatic reconnect.
func (a *acct) restore(c *wsConn) {
	if c.role == roleUser {
		a.schedule("balance")
		a.schedule("positions")
		return
	}
	a.mu.Lock()
	qs, ds := a.qSubs.keys(), a.dSubs.keys()
	charts := make([]*chartSub, 0, len(a.charts))
	for _, cs := range a.charts {
		charts = append(charts, cs)
	}
	a.cons = map[int64]func(*chartPacket){}
	a.mu.Unlock()
	for _, s := range qs {
		if err := c.call(epQuoteSub, map[string]interface{}{"symbol": symID(s)}, nil, nil); err != nil {
			log.Warn("tradovate resubscribe quote failed", zap.String("symbol", s), zap.String("err", err.Short()))
		}
	}
	for _, s := range ds {
		if err := c.call(epDomSub, map[string]interface{}{"symbol": symID(s)}, nil, nil); err != nil {
			log.Warn("tradovate resubscribe DOM failed", zap.String("symbol", s), zap.String("err", err.Short()))
		}
	}
	for _, cs := range charts {
		if err := a.startChart(cs); err != nil {
			log.Warn("tradovate resubscribe chart failed", zap.String("symbol", cs.m.Symbol), zap.String("err", err.Short()))
		}
	}
}

// ---- user stream ----

// syncUser runs the one-time user/syncrequest of a trading socket and seeds the fill and order state from the
// snapshot, so fills that happened before the connection are not reported as new.
func (a *acct) syncUser(c *wsConn) *errs.Error {
	acc, err := a.tradingAccount()
	if err != nil {
		return err
	}
	body := map[string]interface{}{"splitResponses": false, "accounts": []int64{acc.ID}, "entityTypes": syncEntities}
	var snap struct {
		Orders []Order `json:"orders"`
		Fills  []Fill  `json:"fills"`
	}
	if err = c.send(epSync, body, &snap, nil); err != nil {
		return err
	}
	a.mu.Lock()
	for i := range snap.Orders {
		a.orders[snap.Orders[i].ID] = &snap.Orders[i]
	}
	for i := range snap.Fills {
		f := &snap.Fills[i]
		a.seen[f.ID] = true
		if f.Active {
			a.addCum(f)
		}
	}
	a.mu.Unlock()
	return nil
}

// addCum adds a fill to the cumulative state of its order (a.mu held).
func (a *acct) addCum(f *Fill) *cumFill {
	c := a.cum[f.OrderID]
	if c == nil {
		c = &cumFill{}
		a.cum[f.OrderID] = c
	}
	c.qty += f.Qty
	c.cost += f.Qty * f.Price
	return c
}
