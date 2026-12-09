package longbridge

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

// subBook records quote subscriptions (per Longbridge symbol and SubType) for resubscribing after reconnects.
type subBook struct {
	mu     sync.Mutex
	subs   map[string]map[int64]bool
	limits map[string]int // order book depth limit per symbol
}

func newSubBook() *subBook {
	return &subBook{subs: map[string]map[int64]bool{}, limits: map[string]int{}}
}

func (b *subBook) set(symbols []string, typ int64, on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range symbols {
		if on {
			if b.subs[s] == nil {
				b.subs[s] = map[int64]bool{}
			}
			b.subs[s][typ] = true
		} else if m := b.subs[s]; m != nil {
			delete(m, typ)
			if len(m) == 0 {
				delete(b.subs, s)
			}
		}
	}
}

// byType groups subscribed symbols by SubType.
func (b *subBook) byType() map[int64][]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	res := map[int64][]string{}
	for s, m := range b.subs {
		for t := range m {
			res[t] = append(res[t], s)
		}
	}
	return res
}

func (e *Longbridge) quoteSubscribe(acc string, symbols []string, typ int64, on bool) *errs.Error {
	name, _, err := e.GetAccountCreds(acc)
	if err != nil {
		return err
	}
	conn := e.connFor("quote", name)
	conn.setKeep(true)
	if on {
		_, err = conn.call(qcmdSubscribe, pbEnc{}.strs(1, symbols...).ints(2, typ).bool(3, true))
	} else {
		_, err = conn.call(qcmdUnsubscribe, pbEnc{}.strs(1, symbols...).ints(2, typ))
	}
	if err == nil {
		e.quoteSub.set(symbols, typ, on)
	}
	return err
}

func (e *Longbridge) resubscribeQuote(acc string) {
	conn := e.connFor("quote", acc)
	for typ, symbols := range e.quoteSub.byType() {
		if _, err := conn.call(qcmdSubscribe, pbEnc{}.strs(1, symbols...).ints(2, typ)); err != nil {
			log.Warn("longbridge resubscribe failed", zap.Error(err))
		}
	}
}

func (e *Longbridge) lbSymbols(symbols []string, params map[string]interface{}) ([]string, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	if err := e.ensureMarkets(e.GetAccName(params), symbols...); err != nil {
		return nil, err
	}
	lbs := make([]string, len(symbols))
	for i, s := range symbols {
		lbs[i] = toLB(s)
	}
	return lbs, nil
}

// Output channel keys; the channels are shared by all accounts and registered with Exchange.WsOutChans, so
// SetOnWsChan sees them.
const (
	chanBooks    = "longbridge#book"
	chanTrades   = "longbridge#trades"
	chanMyTrades = "longbridge#mytrades"
)

// outChan returns the shared output channel key (created on first use, capacity from params OptChanCap).
func outChan[T any](e *Longbridge, key string, params map[string]interface{}) chan T {
	return banexg.GetWsOutChan(e.Exchange, key, func(n int) chan T { return make(chan T, n) }, utils.SafeParams(params))
}

// WatchOrderBooks subscribes depth pushes (HK LV1 gives one level, deeper books need a LV2 quote card);
// every push is a full snapshot.
func (e *Longbridge) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	lbs, err := e.lbSymbols(symbols, params)
	if err != nil {
		return nil, err
	}
	e.quoteSub.mu.Lock()
	for _, s := range lbs {
		e.quoteSub.limits[s] = limit
	}
	e.quoteSub.mu.Unlock()
	out := outChan[*banexg.OrderBook](e, chanBooks, params)
	return out, e.quoteSubscribe(e.GetAccName(params), lbs, subDepth, true)
}

func (e *Longbridge) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	lbs, err := e.lbSymbols(symbols, params)
	if err != nil {
		return err
	}
	return e.quoteSubscribe(e.GetAccName(params), lbs, subDepth, false)
}

func (e *Longbridge) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	lbs, err := e.lbSymbols(symbols, params)
	if err != nil {
		return nil, err
	}
	out := outChan[*banexg.Trade](e, chanTrades, params)
	return out, e.quoteSubscribe(e.GetAccName(params), lbs, subTrade, true)
}

func (e *Longbridge) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	lbs, err := e.lbSymbols(symbols, params)
	if err != nil {
		return err
	}
	return e.quoteSubscribe(e.GetAccName(params), lbs, subTrade, false)
}

func (e *Longbridge) onQuotePush(cmd byte, body []byte) {
	m := pbDecode(body)
	switch cmd {
	case qcmdPushDepth:
		e.quoteSub.mu.Lock()
		limit := e.quoteSub.limits[m.str(1)]
		e.quoteSub.mu.Unlock()
		ob := parseDepth(toStd(m.str(1)), m.msgs(3), m.msgs(4), limit, e.MilliSeconds())
		ob.Nonce = m.int(2)
		banexg.WriteOutChan(e.Exchange, chanBooks, ob, true)
	case qcmdPushTrade:
		sym := toStd(m.str(1))
		for _, t := range m.msgs(3) {
			banexg.WriteOutChan(e.Exchange, chanTrades, &banexg.Trade{
				Symbol: sym, Side: tradeSide(t.int(5)), Price: t.num(1), Amount: float64(t.int(2)),
				Cost: t.num(1) * float64(t.int(2)), Timestamp: t.int(3) * 1000,
				Info: banexg.InfoOf(map[string]interface{}{"trade_type": t.str(4), "trade_session": t.int(6)}),
			}, true)
		}
	}
}

// tradeSide maps TradeDirection (0 neutral, 1 down, 2 up) to the aggressor side.
func tradeSide(dir int64) string {
	switch dir {
	case 1:
		return banexg.OdSideSell
	case 2:
		return banexg.OdSideBuy
	}
	return ""
}

// WatchMyTrades streams fills of the account from the trade gateway's `private` topic. Each order push
// that raises the cumulative executed quantity yields one MyTrade for the increment.
func (e *Longbridge) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	name, _, err := e.GetAccountCreds(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	out := outChan[*banexg.MyTrade](e, chanMyTrades, params)
	conn := e.connFor("trade", name)
	conn.setKeep(true)
	return out, e.subscribeTrade(name)
}

func (e *Longbridge) subscribeTrade(acc string) *errs.Error {
	_, err := e.connFor("trade", acc).call(tcmdSub, pbEnc{}.strs(1, "private"))
	return err
}

func (e *Longbridge) onTradePush(acc string, cmd byte, body []byte) {
	if cmd != tcmdNotify {
		return
	}
	m := pbDecode(body)
	if m.str(1) != "private" {
		return
	}
	var msg struct {
		Event string          `json:"event"`
		Data  json.RawMessage `json:"data"`
	}
	data := m[4]
	if len(data) == 0 {
		return
	}
	raw, _ := data[0].([]byte)
	if json.Unmarshal(raw, &msg) != nil || (msg.Event != "" && !strings.HasPrefix(msg.Event, "order_changed")) {
		return
	}
	if mt := e.fillFromPush(msg.Data); mt != nil {
		banexg.WriteOutChan(e.Exchange, chanMyTrades, mt, true)
	}
}

// fillFromPush converts an order-changed push into the MyTrade of its newly executed quantity, or nil.
func (e *Longbridge) fillFromPush(data json.RawMessage) *banexg.MyTrade {
	var o Order
	if json.Unmarshal(data, &o) != nil || o.OrderID == "" {
		return nil
	}
	info := banexg.NewInfo(data)
	var lastShare utils.Num
	var tmp struct {
		LastShare utils.Num `json:"last_share"`
	}
	if json.Unmarshal(data, &tmp) == nil {
		lastShare = tmp.LastShare
	}
	cum := float64(o.ExecutedQuantity)
	e.pushLock.Lock()
	prev := e.fills[o.OrderID]
	if cum > prev {
		e.fills[o.OrderID] = cum
	}
	if st := statusMap[o.Status]; st == banexg.OdStatusFilled || st == banexg.OdStatusCanceled || st == banexg.OdStatusRejected || st == banexg.OdStatusExpired {
		delete(e.fills, o.OrderID)
	}
	e.pushLock.Unlock()
	delta := cum - prev
	if delta <= 0 {
		return nil
	}
	if prev == 0 && lastShare > 0 && float64(lastShare) < delta {
		delta = float64(lastShare) // first push seen after a reconnect: report the last fill only
	}
	price := float64(o.LastPrice)
	if price == 0 {
		price = float64(o.ExecutedPrice)
	}
	od := orderFrom(&o, info)
	ts := od.LastUpdateTimestamp
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: o.OrderID + "-" + fmtNum(cum), Symbol: od.Symbol, Side: od.Side, Type: od.Type, Amount: delta,
			Price: price, Cost: delta * price, Order: o.OrderID, Timestamp: ts, Info: info},
		Filled: cum, Average: float64(o.ExecutedPrice), State: od.Status, Info: info,
	}
}
