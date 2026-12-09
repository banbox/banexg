package oanda

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// chanKey is the output channel key; it equals WsClient.Prefix(kind) so closing a client closes its channels.
func chanKey(name, acc, kind string) string { return acc + "@" + streamURL(name) + "#" + kind }

func newChan[T any](n int) chan T { return make(chan T, n) }

// restartPricing (re)connects the pricing stream of an account with its subscribed instruments, or closes
// it when none is left. A stream cannot change its instruments, so every change reconnects.
func (e *Oanda) restartPricing(acc string) *errs.Error {
	e.streamLock.Lock()
	num := len(e.priceSyms[acc])
	e.streamLock.Unlock()
	acc, _, err := e.accountID(acc)
	if err != nil {
		return err
	}
	client, ok := e.FindWSClient(acc + "@" + streamURL(streamPricing))
	switch {
	case num == 0:
		if ok {
			client.Close()
		}
	case !ok:
		_, err = e.GetClient(streamURL(streamPricing), banexg.MarketSpot, acc)
		return err
	default:
		conns, lock := client.LockConns()
		defer lock.Unlock()
		for _, conn := range conns {
			_ = conn.ReConnect()
		}
	}
	return nil
}

// WatchOrderBooks streams the price ladder (bids/asks with liquidity) of the pricing stream, about 4 updates
// per second per instrument. Every message is a full snapshot; limit truncates the levels. OANDA allows 20
// streams per IP and this adapter uses one per account, so any number of instruments share it.
func (e *Oanda) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	args := utils.SafeParams(params)
	acc := e.GetAccName(args)
	_, running := e.FindWSClient(acc + "@" + streamURL(streamPricing))
	changed := !running
	e.streamLock.Lock()
	if e.priceSyms[acc] == nil {
		e.priceSyms[acc] = make(map[string]int)
	}
	for _, m := range markets {
		if _, ok := e.priceSyms[acc][m.ID]; !ok {
			changed = true
		}
		e.priceSyms[acc][m.ID] = max(limit, 0)
	}
	e.streamLock.Unlock()
	chanKey := chanKey(streamPricing, acc, "book")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, newChan[*banexg.OrderBook], args)
	e.AddWsChanRefs(chanKey, marketSymbols(markets)...)
	if changed && !e.IsReplay() {
		if err = e.restartPricing(acc); err != nil {
			return nil, err
		}
	}
	e.DumpWS("WatchOrderBooks", symbols)
	return out, nil
}

func marketSymbols(markets []*banexg.Market) []string {
	res := make([]string, len(markets))
	for i, m := range markets {
		res[i] = m.Symbol
	}
	return res
}

func (e *Oanda) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return err
	}
	acc := e.GetAccName(params)
	e.streamLock.Lock()
	for _, m := range markets {
		delete(e.priceSyms[acc], m.ID)
	}
	e.streamLock.Unlock()
	e.DelWsChanRefs(chanKey(streamPricing, acc, "book"), marketSymbols(markets)...)
	return e.restartPricing(acc)
}

// watchTx opens the account transaction stream (shared by WatchMyTrades and WatchBalance) and returns the
// credential account name. Nothing connects in replay mode.
func (e *Oanda) watchTx(params map[string]interface{}) (string, *errs.Error) {
	acc := e.GetAccName(params)
	if e.IsReplay() {
		return acc, nil
	}
	acc, _, err := e.accountID(acc)
	if err != nil {
		return "", err
	}
	if _, _, err = e.accSummary(banexg.AccParams(params, banexg.ParamAccount, acc), false); err != nil { // fee currency
		return "", err
	}
	_, err = e.GetClient(streamURL(streamTx), banexg.MarketSpot, acc)
	return acc, err
}

// WatchMyTrades streams the account fills (ORDER_FILL transactions of the transaction stream). Fills missed
// during a reconnect are fetched again so none is lost.
func (e *Oanda) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	acc, err := e.watchTx(params)
	if err != nil {
		return nil, err
	}
	chanKey := chanKey(streamTx, acc, "mytrades")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, newChan[*banexg.MyTrade], utils.SafeParams(params))
	e.AddWsChanRefs(chanKey, acc)
	e.DumpWS("WatchMyTrades", []string{acc})
	return out, nil
}

// WatchBalance pushes the account balance (as FetchBalance) after every fill, daily financing and transfer.
func (e *Oanda) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	acc, err := e.watchTx(params)
	if err != nil {
		return nil, err
	}
	e.streamLock.Lock()
	e.balWatch[acc] = true
	e.streamLock.Unlock()
	chanKey := chanKey(streamTx, acc, "balance")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, newChan[*banexg.Balances], utils.SafeParams(params))
	e.AddWsChanRefs(chanKey, acc)
	e.DumpWS("WatchBalance", []string{acc})
	return out, nil
}

// handleWsMsg handles a decoded stream line.
func (e *Oanda) handleWsMsg(client *banexg.WsClient, msg *banexg.WsMsg) {
	if msg != nil {
		e.handleStreamLine(msg.Event, client.AccName, []byte(msg.Text))
	}
}

// handleStreamLine routes one stream line (also used when replaying a recorded session).
func (e *Oanda) handleStreamLine(name, acc string, line []byte) {
	switch name {
	case streamPricing:
		var p ClientPrice
		if err := json.Unmarshal(line, &p); err != nil || p.Instrument == "" {
			return
		}
		e.streamLock.Lock()
		limit := e.priceSyms[acc][p.Instrument]
		e.streamLock.Unlock()
		book := e.parseBook(&p, limit)
		e.OdBookLock.Lock()
		e.OrderBooks[book.Symbol] = book
		e.OdBookLock.Unlock()
		banexg.WriteOutChan(e.Exchange, chanKey(streamPricing, acc, "book"), book, true)
	case streamTx:
		var t Tx
		if err := json.Unmarshal(line, &t); err != nil {
			log.Warn("oanda invalid transaction", zap.Error(err))
			return
		}
		switch t.Type {
		case "ORDER_FILL":
			info := banexg.NewInfo(line)
			var sum *AccountSummary
			if a, err := e.GetAccount(acc); err == nil {
				a.LockData.Lock()
				sum, _ = a.Data[dataAccInfo].(*AccountSummary)
				a.LockData.Unlock()
			}
			banexg.WriteOutChan(e.Exchange, chanKey(streamTx, acc, "mytrades"), e.fillToMyTrade(&t, sum, info), false)
			fallthrough
		case "DAILY_FINANCING", "TRANSFER_FUNDS":
			e.streamLock.Lock()
			watched := e.balWatch[acc]
			e.streamLock.Unlock()
			if watched && !e.IsReplay() { // refreshing needs the network, and must not block the stream reader
				go e.pushBalance(acc)
			}
		}
	}
}

func (e *Oanda) pushBalance(acc string) {
	bal, err := e.FetchBalance(map[string]interface{}{banexg.ParamAccount: acc})
	if err != nil {
		log.Warn("oanda balance refresh fail", zap.Error(err))
		return
	}
	banexg.WriteOutChan(e.Exchange, chanKey(streamTx, acc, "balance"), bal, true)
}

// replayHandles re-creates watches and feeds recorded stream lines when replaying a dump.
func (e *Oanda) replayHandles() map[string]func(item *banexg.WsLog) *errs.Error {
	decode := func(item *banexg.WsLog) ([]string, *errs.Error) {
		var arr []string
		if err := json.Unmarshal([]byte(item.Content), &arr); err != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err)
		}
		return arr, nil
	}
	return map[string]func(item *banexg.WsLog) *errs.Error{
		"WatchOrderBooks": func(item *banexg.WsLog) *errs.Error {
			symbols, err := decode(item)
			if err != nil || len(symbols) == 0 {
				return err
			}
			_, err = e.WatchOrderBooks(symbols, 0, nil)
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
		"wsMsg": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item) // [url, marketType, account, line] as dumped by WsClient
			if err != nil || len(arr) < 4 {
				return err
			}
			e.handleStreamLine(streamName(arr[0]), arr[2], []byte(arr[3]))
			return nil
		},
	}
}
