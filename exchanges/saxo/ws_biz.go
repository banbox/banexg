package saxo

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func newChan[T any](n int) chan T { return make(chan T, n) }

func priceRef(m *banexg.Market) string {
	uic, at := uicOf(m)
	return "p" + strconv.FormatInt(uic, 10) + "-" + at
}

// WatchOrderBooks streams quotes with market depth: one subscription (trade/v1/prices) per instrument on the
// one socket of the account, refreshed about once per second. limit truncates the levels (0: all). Without
// market depth permission the book has the best bid and ask only. The pushed *OrderBook of a symbol is one
// object that is updated in place.
func (e *Saxo) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	args := utils.SafeParams(params)
	acc := e.GetAccName(args)
	keys := &accKeys{}
	if !e.IsReplay() {
		if keys, err = e.keysOf(args); err != nil {
			return nil, err
		}
	}
	key := chanKey(e.wsURL(), acc, kindPrice)
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[*banexg.OrderBook], args)
	rate := utils.PopMapVal(args, "refreshRate", refreshRate)
	for _, m := range markets {
		uic, at := uicOf(m)
		s := &sub{ref: priceRef(m), kind: kindPrice, method: MethodSubPrices, del: MethodSubPricesDel, symbol: m.Symbol, uic: uic, at: at,
			limit: limit, body: map[string]interface{}{"RefreshRate": rate, "Arguments": map[string]interface{}{
				"Uic": uic, "AssetType": at, "AccountKey": keys.account,
				"FieldGroups": []string{"Quote", "PriceInfoDetails", "MarketDepth"}}}}
		if err = e.subscribe(acc, s); err != nil {
			return nil, err
		}
	}
	e.AddWsChanRefs(key, marketSymbols(markets)...)
	e.DumpWS("WatchOrderBooks", append([]string{strconv.Itoa(limit)}, symbols...))
	return out, nil
}

func marketSymbols(markets []*banexg.Market) []string {
	res := make([]string, len(markets))
	for i, m := range markets {
		res[i] = m.Symbol
	}
	return res
}

func (e *Saxo) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	acc := e.GetAccName(params)
	refs := make([]string, 0, len(markets))
	st := e.streamOf(acc)
	st.lock.Lock()
	for _, m := range markets {
		for _, s := range st.subs {
			if s.kind == kindPrice && s.symbol == m.Symbol {
				refs = append(refs, s.ref)
			}
		}
	}
	st.lock.Unlock()
	e.unsubscribe(acc, refs...)
	e.DelWsChanRefs(chanKey(e.wsURL(), acc, kindPrice), marketSymbols(markets)...)
	return nil
}

// WatchMyTrades streams the fills of the account from the ENS "Orders" activities (about real time). The
// events are not replayed after a reconnect: reconcile with FetchOrder / FetchOrders.
func (e *Saxo) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	acc := e.GetAccName(args)
	keys := &accKeys{}
	var err *errs.Error
	if !e.IsReplay() {
		if keys, err = e.keysOf(args); err != nil {
			return nil, err
		}
	}
	key := chanKey(e.wsURL(), acc, kindEns)
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[*banexg.MyTrade], args)
	s := &sub{ref: "ens-orders", kind: kindEns, method: MethodSubEns, del: MethodSubEnsDel,
		body: map[string]interface{}{"Arguments": map[string]interface{}{"AccountKey": keys.account,
			"Activities": []string{ensActivity}, "FieldGroups": []string{"DisplayAndFormat"}}}}
	if err = e.subscribe(acc, s); err != nil {
		return nil, err
	}
	e.AddWsChanRefs(key, acc)
	e.DumpWS("WatchMyTrades", []string{acc})
	return out, nil
}

// WatchBalance pushes the cash balance (as FetchBalance) when it changes, at most every 10 seconds.
func (e *Saxo) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	acc := e.GetAccName(args)
	keys := &accKeys{}
	var err *errs.Error
	if !e.IsReplay() {
		if keys, err = e.keysOf(args); err != nil {
			return nil, err
		}
	}
	key := chanKey(e.wsURL(), acc, kindBalance)
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[*banexg.Balances], args)
	s := &sub{ref: "balance", kind: kindBalance, method: MethodSubBalance, del: MethodSubBalanceDel,
		body: map[string]interface{}{"RefreshRate": balanceRate, "Arguments": map[string]interface{}{
			"AccountKey": keys.account, "ClientKey": keys.client}}}
	if err = e.subscribe(acc, s); err != nil {
		return nil, err
	}
	e.AddWsChanRefs(key, acc)
	e.DumpWS("WatchBalance", []string{acc})
	return out, nil
}

// replayHandles re-creates watches, snapshots and frames of a recorded session. Frames are dumped as UTF-8
// text, or "base64:" + standard base64 when they hold binary data (the Saxo frames always do).
func (e *Saxo) replayHandles() map[string]func(item *banexg.WsLog) *errs.Error {
	decode := func(item *banexg.WsLog) ([]string, *errs.Error) {
		var arr []string
		if err := json.Unmarshal([]byte(item.Content), &arr); err != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err)
		}
		return arr, nil
	}
	return map[string]func(item *banexg.WsLog) *errs.Error{
		"WatchOrderBooks": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil || len(arr) < 2 {
				return err
			}
			limit, _ := strconv.Atoi(arr[0])
			_, err = e.WatchOrderBooks(arr[1:], limit, nil)
			return err
		},
		"WatchMyTrades": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil || len(arr) == 0 {
				return err
			}
			_, err = e.WatchMyTrades(map[string]interface{}{banexg.ParamAccount: arr[0]})
			return err
		},
		"WatchBalance": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil || len(arr) == 0 {
				return err
			}
			_, err = e.WatchBalance(map[string]interface{}{banexg.ParamAccount: arr[0]})
			return err
		},
		"saxoSnap": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item) // [account, reference id, snapshot]
			if err != nil || len(arr) < 3 {
				return err
			}
			e.setSnapshot(arr[0], arr[1], json.RawMessage(arr[2]))
			return nil
		},
		"wsMsg": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item) // [url, marketType, account, frame] as dumped by WsClient
			if err != nil || len(arr) < 4 {
				return err
			}
			frame := []byte(arr[3])
			if text, ok := strings.CutPrefix(arr[3], "base64:"); ok {
				b, err2 := base64.StdEncoding.DecodeString(text)
				if err2 != nil {
					return errs.New(errs.CodeUnmarshalFail, err2)
				}
				frame = b
			}
			e.handleFrame(arr[2], frame)
			return nil
		},
	}
}
