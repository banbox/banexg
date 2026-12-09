package tradovate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// timing holds the protocol timers (replaced by short ones in tests).
type timing struct {
	call  time.Duration // request timeout
	beat  time.Duration // client heartbeat interval: the server drops a connection silent for 15 seconds
	idle  time.Duration // a connection without any server frame for this long is dropped (the server beats ~2.5s)
	quote time.Duration // wait for the first quote / book of a snapshot request
}

var defTiming = timing{call: 15 * time.Second, beat: 2500 * time.Millisecond, idle: 12 * time.Second, quote: 5 * time.Second}

type Tradovate struct {
	*banexg.Exchange
	lock   sync.Mutex // guards accts, curs and byCid
	accts  map[string]*acct
	curs   map[int64]string // currency id -> code
	byCid  map[int64]string // contract id -> symbol
	tm     timing
	subSeq int
}

func (e *Tradovate) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if prods := e.products(); len(prods) > 0 {
		e.MarketsKey = strings.Join(prods, ",") // a restricted catalog is not the full one
	}
	return nil
}

// products returns the product codes the catalog is limited to (sorted, upper case), nil for all.
func (e *Tradovate) products() []string {
	var res []string
	switch v := e.Options[banexg.OptProducts].(type) {
	case []string:
		res = slices.Clone(v)
	case string:
		res = strings.Split(v, ",")
	}
	for i := range res {
		res[i] = strings.ToUpper(strings.TrimSpace(res[i]))
	}
	slices.Sort(res)
	return res
}

// acctOf returns the session of a credential account.
func (e *Tradovate) acctOf(params map[string]interface{}) (*acct, *errs.Error) {
	name, _, err := e.GetAccountCreds(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	return e.acctNamed(name), nil
}

func (e *Tradovate) acctNamed(name string) *acct {
	e.lock.Lock()
	defer e.lock.Unlock()
	a := e.accts[name]
	if a == nil {
		a = newAcct(e, name)
		e.accts[name] = a
	}
	return a
}

// Close stops the connections before releasing the base resources.
func (e *Tradovate) Close() *errs.Error {
	e.lock.Lock()
	all := e.accts
	e.accts = map[string]*acct{}
	e.lock.Unlock()
	for _, a := range all {
		a.close()
	}
	return e.Exchange.Close()
}

// symbolOf maps a contract id to the standard symbol (the id as text when unknown).
func (e *Tradovate) symbolOf(id int64) string {
	e.lock.Lock()
	sym, ok := e.byCid[id]
	e.lock.Unlock()
	if ok {
		return sym
	}
	markets := e.GetMarkets()
	idx := make(map[int64]string, len(markets))
	for _, m := range markets {
		if cid, ok := m.Info.Map()["id"].(float64); ok {
			idx[int64(cid)] = m.Symbol
		} else if cid, ok := m.Info.Map()["id"].(int64); ok {
			idx[cid] = m.Symbol
		}
	}
	e.lock.Lock()
	if len(idx) > 0 { // an empty index means the markets are not loaded yet: do not keep it
		e.byCid = idx
	}
	sym, ok = idx[id]
	e.lock.Unlock()
	if !ok {
		return strconv.FormatInt(id, 10)
	}
	return sym
}

// marketOf resolves a symbol to its market, loading the catalog when needed.
func (e *Tradovate) marketsOf(symbols []string) ([]*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	res := make([]*banexg.Market, 0, len(symbols))
	for _, s := range symbols {
		m, err := e.GetMarket(s)
		if err != nil {
			return nil, err
		}
		res = append(res, m)
	}
	return res, nil
}

func contractID(m *banexg.Market) int64 {
	switch v := m.Info.Map()["id"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func ts(s string) int64 { return utils.ParseTimeMs(s) }

func fmtTime(ms int64) string { return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z") }

func str(v int64) string { return strconv.FormatInt(v, 10) }

func chunk[T any](rows []T, n int) [][]T {
	var res [][]T
	for len(rows) > 0 {
		k := min(n, len(rows))
		res, rows = append(res, rows[:k]), rows[k:]
	}
	return res
}

// tradingAccount selects the trading account: Credential.UID (name or id), otherwise the only open account of the user.
func (a *acct) tradingAccount() (*Account, *errs.Error) {
	a.mu.Lock()
	cur := a.acc
	a.mu.Unlock()
	if cur != nil {
		return cur, nil
	}
	var list []Account
	if err := a.call(MethodAccountList, nil, &list); err != nil {
		return nil, err
	}
	acc, err := a.e.GetAccount(a.name)
	if err != nil {
		return nil, err
	}
	want := acc.Creds.UID
	var open []*Account
	for i := range list {
		l := &list[i]
		if want != "" && (strings.EqualFold(l.Name, want) || str(l.ID) == want) {
			open = []*Account{l}
			break
		}
		if want == "" && l.Active && !l.Closed {
			open = append(open, l)
		}
	}
	if len(open) != 1 {
		names := make([]string, len(list))
		for i, l := range list {
			names[i] = fmt.Sprintf("%s(%d)", l.Name, l.ID)
		}
		return nil, errs.NewMsg(errs.CodeParamRequired, "set Credential.UID (option %s): %d matching accounts among %v", banexg.OptUID, len(open), names)
	}
	a.mu.Lock()
	a.acc = open[0]
	a.mu.Unlock()
	return open[0], nil
}
