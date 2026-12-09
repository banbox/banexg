package dydx

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// Subscription keys are banexg.WsKey(channel, id) with the id of the Indexer: the ticker for books and trades,
// "ticker/RESOLUTION" for candles and "address/subaccount" for the account feed. The order book and trades are
// subscribed batched (several updates in one message).

func (e *Dydx) wsClient(accName string) (*banexg.WsClient, *errs.Error) {
	return e.GetClient(e.GetHost(HostWs), banexg.MarketLinear, accName)
}

func wsRequest(op, key string) map[string]interface{} {
	channel, payload := banexg.ParseWsKey(key)
	req := map[string]interface{}{"type": op, "channel": channel, "id": strings.Join(payload, ",")}
	if channel == ChanBook || channel == ChanTrades {
		req["batched"] = true
	}
	return req
}

func watch[T any](e *Dydx, accName, outName string, keys, refs []string, params map[string]interface{}) (chan T, *errs.Error) {
	client, err := e.wsClient(accName)
	if err != nil {
		return nil, err
	}
	return banexg.Watch[T](e.Exchange, client, outName, "", keys, refs, params)
}

func (e *Dydx) unwatch(accName string, keys, refs []string, outName string) *errs.Error {
	client, err := e.wsClient(accName)
	if err != nil {
		return err
	}
	return e.Unwatch(client, outName, keys, refs)
}

func (e *Dydx) marketKeys(channel string, symbols []string) ([]string, *errs.Error) {
	ms, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(ms))
	for i, m := range ms {
		keys[i] = banexg.WsKey(channel, m.ID)
	}
	return keys, nil
}

// WatchOrderBooks streams the full local book of each market, trimmed to limit levels per side (default 100). The
// pushed *OrderBook of a market is one object that keeps being updated.
func (e *Dydx) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	keys, err := e.marketKeys(ChanBook, symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient("")
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, k := range keys {
		_, p := banexg.ParseWsKey(k)
		limits[p[0]] = limit
		e.books.Delete(p[0]) // start from the snapshot of this subscription
	}
	lock.Unlock()
	return watch[*banexg.OrderBook](e, "", "book", keys, symbols, params)
}

func (e *Dydx) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.marketKeys(ChanBook, symbols)
	if err != nil {
		return err
	}
	for _, k := range keys {
		_, p := banexg.ParseWsKey(k)
		e.books.Delete(p[0])
	}
	return e.unwatch("", keys, symbols, "book")
}

func (e *Dydx) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	keys, err := e.marketKeys(ChanTrades, symbols)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, "", "trades", keys, symbols, params)
}

func (e *Dydx) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.marketKeys(ChanTrades, symbols)
	if err != nil {
		return err
	}
	return e.unwatch("", keys, symbols, "trades")
}

func (e *Dydx) candleKeys(jobs [][2]string) ([]string, []string, *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, j := range jobs {
		symbols[i] = j[0]
	}
	ms, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, nil, err
	}
	keys, refs := make([]string, len(jobs)), make([]string, len(jobs))
	for i, j := range jobs {
		res, err := e.TimeFrame(j[1])
		if err != nil {
			return nil, nil, err
		}
		keys[i], refs[i] = banexg.WsKey(ChanCandles, ms[i].ID+"/"+res), j[0]+"|"+j[1]
	}
	return keys, refs, nil
}

// WatchOHLCVs streams the candle updates (one push per change of the running candle).
func (e *Dydx) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, "", "ohlcv", keys, refs, params)
}

func (e *Dydx) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return err
	}
	return e.unwatch("", keys, refs, "ohlcv")
}

func watchPrivate[T any](e *Dydx, params map[string]interface{}, outName string) (chan T, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	id, sub, err := e.acctQuery(args)
	if err != nil {
		return nil, err
	}
	return watch[T](e, id.name, outName, []string{banexg.WsKey(ChanSubaccount, subKey(id.address, sub))}, []string{"account"}, args)
}

// WatchMyTrades streams the fills of a subaccount (params: ParamSubaccount). Filled is the sum of the fills of the order
// seen by this process.
func (e *Dydx) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	return watchPrivate[*banexg.MyTrade](e, params, "mytrades")
}

// WatchPositions streams position changes of a subaccount: each push carries the changed market (size 0 means closed).
func (e *Dydx) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	return watchPrivate[[]*banexg.Position](e, params, "positions")
}

func makeHandleWsMsg(e *Dydx) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil || !strings.HasPrefix(item.Text, "{") {
			return
		}
		var msg wsMsg
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("dydx ws msg unmarshal fail", zap.Error(err))
			return
		}
		if msg.Type == "error" {
			log.Error("dydx ws error", zap.String("msg", msg.Message))
			return
		}
		if msg.Type != "subscribed" && msg.Type != "channel_data" && msg.Type != "channel_batch_data" {
			return // connected, unsubscribed, pong
		}
		var err *errs.Error
		switch msg.Channel {
		case ChanBook:
			err = e.handleWsBook(client, &msg)
		case ChanTrades:
			err = e.handleWsTrades(client, &msg)
		case ChanCandles:
			err = e.handleWsCandles(client, &msg)
		case ChanSubaccount:
			err = e.handleWsAccount(client, &msg)
		}
		if err != nil {
			log.Error("handle dydx ws msg fail", zap.String("channel", msg.Channel), zap.String("err", err.Short()))
		}
	}
}

// eachContent calls fn for the contents of a message: one object, or every element of a batch.
func eachContent(raw json.RawMessage, fn func(raw json.RawMessage) *errs.Error) *errs.Error {
	if len(raw) > 0 && raw[0] == '[' {
		var items []json.RawMessage
		if err := utils.UnmarshalTo(raw, &items); err != nil {
			return err
		}
		for _, it := range items {
			if err := fn(it); err != nil {
				return err
			}
		}
		return nil
	}
	return fn(raw)
}

func (e *Dydx) handleWsTrades(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	if msg.Type == "subscribed" {
		return nil // the recent history at subscribe time, not new trades
	}
	return eachContent(msg.Contents, func(raw json.RawMessage) *errs.Error {
		var c struct {
			Trades []json.RawMessage `json:"trades"`
		}
		if err := utils.UnmarshalTo(raw, &c); err != nil {
			return err
		}
		rows, infos, err := utils.DecodeRows[trade](c.Trades)
		if err != nil {
			return err
		}
		for i, t := range rows {
			price, size := float64(t.Price), float64(t.Size)
			banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{ID: t.ID, Symbol: e.SymbolByID(msg.ID, ""), Side: sideOf(t.Side),
				Type: banexg.OdTypeLimit, Amount: size, Price: price, Cost: price * size, Timestamp: utils.ParseTimeMs(t.CreatedAt), Info: infos[i]}, true)
		}
		return nil
	})
}

func (e *Dydx) handleWsCandles(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	if msg.Type == "subscribed" {
		return nil
	}
	ticker, resolution, _ := strings.Cut(msg.ID, "/")
	tf := ""
	for k, v := range timeFrameMap {
		if v == resolution {
			tf = k
		}
	}
	return eachContent(msg.Contents, func(raw json.RawMessage) *errs.Error {
		c, _, err := utils.DecodeItem[candle](raw)
		if err != nil {
			return err
		}
		banexg.WriteOutChan(e.Exchange, client.Prefix("ohlcv"), &banexg.PairTFKline{Symbol: e.SymbolByID(ticker, ""), TimeFrame: tf, Kline: *parseCandle(c)}, true)
		return nil
	})
}

// accountUpdate is the contents of the v4_subaccounts feed (v4-chain indexer SubaccountMessageContents).
type accountUpdate struct {
	Fills      []json.RawMessage `json:"fills"`
	Orders     []json.RawMessage `json:"orders"`
	Positions  []json.RawMessage `json:"perpetualPositions"`
	Subaccount json.RawMessage   `json:"subaccount"`
}

func (e *Dydx) handleWsAccount(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	if msg.Type == "subscribed" {
		return nil // the account snapshot at subscribe time; use FetchBalance / FetchPositions / FetchOpenOrders
	}
	return eachContent(msg.Contents, func(raw json.RawMessage) *errs.Error {
		var u accountUpdate
		if err := utils.UnmarshalTo(raw, &u); err != nil {
			return err
		}
		fills, finfos, err := utils.DecodeRows[fill](u.Fills)
		if err != nil {
			return err
		}
		for i, f := range fills {
			t := e.parseFill(f, finfos[i])
			t.Filled = e.fills.add(f.OrderID, float64(f.Size))
			banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), t, true)
		}
		orders, _, err := utils.DecodeRows[order](u.Orders)
		if err != nil {
			return err
		}
		for _, o := range orders {
			if s := orderStatus(o); s == banexg.OdStatusFilled || s == banexg.OdStatusCanceled {
				e.fills.drop(o.ID)
			}
		}
		poss, pinfos, err := utils.DecodeRows[position](u.Positions)
		if err != nil {
			return err
		}
		res := make([]*banexg.Position, 0, len(poss))
		for i, p := range poss {
			pos := e.parsePosition(p, pinfos[i], 0)
			if pos == nil { // closed
				pos = &banexg.Position{ID: p.Market, Symbol: e.SymbolByID(p.Market, ""), ContractSize: 1, MarginMode: banexg.MarginCross, Info: pinfos[i]}
			}
			res = append(res, pos)
		}
		if len(res) > 0 {
			banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), res, true)
		}
		return nil
	})
}
