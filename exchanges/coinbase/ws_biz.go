package coinbase

import (
	"encoding/json"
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

type wsEnvelope struct {
	Channel string            `json:"channel"`
	Type    string            `json:"type"` // "error" for failures
	Message string            `json:"message"`
	Seq     *int64            `json:"sequence_num"`
	Events  []json.RawMessage `json:"events"`
}

// seqTracker detects gaps in sequence_num, a per-connection counter (all channels) that restarts at 0 on a new connection.
type seqTracker struct {
	lock sync.Mutex
	last map[*banexg.WsClient]int64
}

// gap records seq of client and reports whether messages were dropped since the previous one.
func (t *seqTracker) gap(client *banexg.WsClient, seq int64) bool {
	t.lock.Lock()
	defer t.lock.Unlock()
	if t.last == nil {
		t.last = map[*banexg.WsClient]int64{}
	}
	prev, ok := t.last[client]
	t.last[client] = seq
	return ok && seq != 0 && seq != prev+1
}

// checkSeq resubscribes everything of client when a gap in sequence_num shows dropped messages; each subscribe
// brings fresh snapshots. With several connections the counters interleave, so no check is possible.
func (e *Coinbase) checkSeq(client *banexg.WsClient, seq *int64) {
	if seq == nil || !e.seqs.gap(client, *seq) {
		return
	}
	conns, lock := client.LockConns()
	ids := utils.KeysOfMap(conns)
	lock.Unlock()
	if len(ids) != 1 {
		return
	}
	log.Warn("coinbase ws sequence gap, resubscribing", zap.Int64("seq", *seq))
	go e.resubscribe(client, map[int][]string{ids[0]: client.GetSubKeys(ids[0])})
}

// resubscribe subscribes the keys of each connection again to receive fresh snapshots.
func (e *Coinbase) resubscribe(client *banexg.WsClient, byConn map[int][]string) {
	_ = client.Unsubscribe(banexg.FlatKeys(byConn))
	for connID, keys := range byConn {
		_ = client.Subscribe(connID, keys, false)
	}
}

func (e *Coinbase) getWsClient(user bool, accName string) (*banexg.WsClient, *errs.Error) {
	if user {
		return e.GetClient(e.GetHost(HostWsUser), banexg.MarketSpot, accName)
	}
	return e.GetClient(e.GetHost(HostWs), banexg.MarketSpot, "")
}

// wsRequests builds one subscribe/unsubscribe message per channel of keys (a message holds one channel
// only; batching products keeps within the 8 messages/s limit). The user channel carries a fresh JWT.
func (e *Coinbase) wsRequests(client *banexg.WsClient, event string, keys []string) ([]interface{}, *errs.Error) {
	var channels []string
	ids := map[string][]string{}
	for _, key := range keys {
		ch, payload := banexg.ParseWsKey(key)
		if _, ok := ids[ch]; !ok {
			channels = append(channels, ch)
		}
		ids[ch] = append(ids[ch], payload...)
	}
	reqs := make([]interface{}, 0, len(channels))
	for _, ch := range channels {
		req := map[string]interface{}{"type": event, "channel": ch}
		if len(ids[ch]) > 0 {
			req["product_ids"] = ids[ch]
		}
		if ch == WsChanUser {
			_, creds, err := e.GetAccountCreds(client.AccName)
			if err != nil {
				return nil, err
			}
			if req["jwt"], err = buildJWT(creds.ApiKey, creds.Secret, "", time.UnixMilli(e.VenueMilliSeconds())); err != nil {
				return nil, err
			}
		}
		reqs = append(reqs, req)
	}
	return reqs, nil
}

// watch subscribes keys (plus the heartbeats channel, which keeps idle connections open) and returns the
// shared output channel.
func watch[T any](e *Coinbase, client *banexg.WsClient, outName string, keys, refs []string, params map[string]interface{}, dumpName string) (chan T, *errs.Error) {
	return banexg.Watch[T](e.Exchange, client, outName, dumpName, append(keys, banexg.WsKey(WsChanHeartbeats)), refs, params)
}

// unwatch unsubscribes the keys of channel whose product id is in ids.
func (e *Coinbase) unwatch(channel, outName string, ids, refs []string) *errs.Error {
	client, err := e.getWsClient(false, "")
	if err != nil {
		return err
	}
	return e.Unwatch(client, outName, banexg.FlatKeys(banexg.MatchSubIds(client, channel, ids)), refs)
}

func (e *Coinbase) wsMarkets(symbols []string) ([]*banexg.Market, []string, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(markets))
	for i, m := range markets {
		ids[i] = m.ID
	}
	return markets, ids, nil
}

func channelKeys(channel string, ids []string) []string {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = banexg.WsKey(channel, id)
	}
	return keys
}

// WatchOrderBooks streams the full level2 book (snapshot then incremental updates); limit is informational.
func (e *Coinbase) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	_, ids, err := e.wsMarkets(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(false, "")
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, id := range ids {
		limits[id] = limit
	}
	lock.Unlock()
	return watch[*banexg.OrderBook](e, client, "book", channelKeys(WsChanLevel2, ids), symbols, params, "WatchOrderBooks")
}

func (e *Coinbase) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	_, ids, err := e.wsMarkets(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(WsChanLevel2, "book", ids, symbols)
}

func (e *Coinbase) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	_, ids, err := e.wsMarkets(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(false, "")
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, client, "trades", channelKeys(WsChanTrades, ids), symbols, params, "WatchTrades")
}

func (e *Coinbase) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	_, ids, err := e.wsMarkets(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(WsChanTrades, "trades", ids, symbols)
}

// candleJobs resolves [symbol, timeframe] jobs; the candles channel only streams 5m candles.
func (e *Coinbase) candleJobs(jobs [][2]string) (ids, refs []string, err *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		if job[1] != wsCandleTF {
			return nil, nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "coinbase websocket candles are %s only, got %s", wsCandleTF, job[1])
		}
		symbols[i], refs = job[0], append(refs, job[0]+"@"+job[1])
	}
	_, ids, err = e.wsMarkets(symbols)
	return ids, refs, err
}

func (e *Coinbase) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	ids, refs, err := e.candleJobs(jobs)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(false, "")
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, client, "candle", channelKeys(WsChanCandles, ids), refs, params, "WatchOHLCVs")
}

func (e *Coinbase) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	ids, refs, err := e.candleJobs(jobs)
	if err != nil {
		return err
	}
	return e.unwatch(WsChanCandles, "candle", ids, refs)
}

// WatchMyTrades streams fills (and terminal order states) derived from the user channel: each push
// yields one MyTrade for the newly filled quantity. Coinbase has no websocket balance or position feed.
func (e *Coinbase) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	var payload []string
	if symbol := utils.PopMapVal(args, banexg.ParamSymbol, ""); symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		payload = []string{m.ID}
	}
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(true, acc.Name)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.MyTrade](e, client, "mytrades", []string{banexg.WsKey(WsChanUser, payload...)}, []string{"account"}, args, "WatchMyTrades")
}

func makeHandleWsMsg(e *Coinbase) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsEnvelope
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		if msg.Type == "error" {
			log.Error("ws error", zap.String("msg", msg.Message))
			return
		}
		e.checkSeq(client, msg.Seq)
		var err *errs.Error
		for _, raw := range msg.Events {
			switch msg.Channel {
			case WsChanL2Data:
				err = e.handleWsBook(client, raw)
			case WsChanTrades:
				err = e.handleWsTrades(client, raw)
			case WsChanCandles:
				err = e.handleWsCandles(client, raw)
			case WsChanUser:
				err = e.handleWsUser(client, raw)
			}
			if err != nil {
				log.Error("handle ws msg fail", zap.String("channel", msg.Channel), zap.String("err", err.Short()))
			}
		}
	}
}

func (e *Coinbase) stamp(client *banexg.WsClient, channel, id string) {
	client.SetSubsKeyStamp(banexg.WsKey(channel, id), bntp.UTCStamp())
}

type wsBookEvent struct {
	Type      string `json:"type"`
	ProductId string `json:"product_id"`
	Updates   []struct {
		Side     string    `json:"side"`
		Time     string    `json:"event_time"`
		Price    utils.Num `json:"price_level"`
		Quantity utils.Num `json:"new_quantity"`
	} `json:"updates"`
}

// handleWsBook applies a level2 event. A snapshot (re)builds the book in place; an update on a book
// without snapshot is ignored. Coinbase's sequence_num counts messages of the whole connection (not per
// product), so consistency is guarded by the snapshot on every (re)subscribe, the connection-wide gap check (checkSeq) and a crossed-book check.
func (e *Coinbase) handleWsBook(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var ev wsBookEvent
	if err := utils.UnmarshalTo(raw, &ev); err != nil {
		return err
	}
	market := e.MarketByID(ev.ProductId, banexg.MarketSpot)
	if market == nil {
		return nil
	}
	var bids, asks [][2]float64
	var ts int64
	for _, u := range ev.Updates {
		lv := [2]float64{float64(u.Price), float64(u.Quantity)}
		if u.Side == wsOfferSide {
			asks = append(asks, lv)
		} else {
			bids = append(bids, lv)
		}
		ts = max(ts, utils.ParseTimeMs(u.Time))
	}
	limits, lock := client.LockOdBookLimits()
	limit := limits[market.ID]
	lock.Unlock()
	e.OdBookLock.Lock()
	book := e.OrderBooks[market.Symbol]
	switch {
	case ev.Type == wsSnapshot:
		fresh := toBook(market, ts, asks, bids, limit)
		if book == nil {
			book = fresh
			e.OrderBooks[market.Symbol] = book
		} else {
			book.Asks, book.Bids, book.Limit = fresh.Asks, fresh.Bids, limit
		}
	case book == nil:
		e.OdBookLock.Unlock()
		return nil
	default:
		book.Asks.Update(asks)
		book.Bids.Update(bids)
	}
	book.Apply(nil, nil, max(ts, book.TimeStamp), 0)
	crossed := len(book.Bids.Price) > 0 && len(book.Asks.Price) > 0 && book.Bids.Price[0] >= book.Asks.Price[0]
	if crossed {
		delete(e.OrderBooks, market.Symbol)
	}
	e.OdBookLock.Unlock()
	if crossed { // drop the book and ask for a fresh snapshot
		log.Warn("coinbase book crossed, resubscribing", zap.String("product", market.ID))
		go e.resubscribe(client, banexg.MatchSubKeys(client, WsChanLevel2, func(p []string) bool { return p[0] == market.ID }))
		return nil
	}
	e.stamp(client, WsChanLevel2, market.ID)
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), book, true)
	return nil
}

func (e *Coinbase) handleWsTrades(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var ev struct {
		Type   string `json:"type"`
		Trades []struct {
			ProductId string    `json:"product_id"`
			TradeId   string    `json:"trade_id"`
			Price     utils.Num `json:"price"`
			Size      utils.Num `json:"size"`
			Time      string    `json:"time"`
			Side      string    `json:"side"`
		} `json:"trades"`
	}
	if err := utils.UnmarshalTo(raw, &ev); err != nil {
		return err
	}
	if ev.Type == wsSnapshot { // recent history on subscribe
		return nil
	}
	chanKey := client.Prefix("trades")
	for _, t := range ev.Trades {
		market := e.MarketByID(t.ProductId, banexg.MarketSpot)
		if market == nil {
			continue
		}
		e.stamp(client, WsChanTrades, t.ProductId)
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.Trade{
			ID: t.TradeId, Symbol: market.Symbol, Side: strings.ToLower(t.Side), Amount: float64(t.Size),
			Price: float64(t.Price), Cost: float64(t.Size * t.Price), Timestamp: utils.ParseTimeMs(t.Time),
		}, true)
	}
	return nil
}

func (e *Coinbase) handleWsCandles(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var ev struct {
		Type    string `json:"type"`
		Candles []struct {
			Candle
			ProductId string `json:"product_id"`
		} `json:"candles"`
	}
	if err := utils.UnmarshalTo(raw, &ev); err != nil {
		return err
	}
	if ev.Type == wsSnapshot {
		return nil
	}
	chanKey := client.Prefix("candle")
	for i := range ev.Candles {
		c := &ev.Candles[i]
		market := e.MarketByID(c.ProductId, banexg.MarketSpot)
		if market == nil {
			continue
		}
		e.stamp(client, WsChanCandles, c.ProductId)
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.PairTFKline{Kline: *candleToKline(&c.Candle), Symbol: market.Symbol, TimeFrame: wsCandleTF}, true)
	}
	return nil
}

// wsOrder is an order of the user channel.
type wsOrder struct {
	AvgPrice      utils.Num `json:"avg_price"`
	ClientOrderId string    `json:"client_order_id"`
	Cumulative    utils.Num `json:"cumulative_quantity"`
	FilledValue   utils.Num `json:"filled_value"`
	Leaves        utils.Num `json:"leaves_quantity"`
	LimitPrice    utils.Num `json:"limit_price"`
	StopPrice     utils.Num `json:"stop_price"`
	OrderId       string    `json:"order_id"`
	Side          string    `json:"order_side"`
	OrderType     string    `json:"order_type"`
	PostOnly      string    `json:"post_only"`
	ProductId     string    `json:"product_id"`
	Status        string    `json:"status"`
	TimeInForce   string    `json:"time_in_force"`
	TotalFees     utils.Num `json:"total_fees"`
	CreationTime  string    `json:"creation_time"`
}

func parseWsOrder(e *Coinbase, o *wsOrder) *banexg.Order {
	symbol, quote := o.ProductId, ""
	if m := e.MarketByID(o.ProductId, banexg.MarketSpot); m != nil {
		symbol, quote = m.Symbol, m.Quote
	}
	filled := float64(o.Cumulative)
	status := orderStatus(o.Status, filled)
	amount, remaining := filled+float64(o.Leaves), float64(o.Leaves)
	if o.OrderType == "MARKET" || banexg.IsOrderDone(status) { // market buys are sized in quote
		remaining = 0
		if o.OrderType == "MARKET" {
			amount = filled
		}
	}
	var fee *banexg.Fee
	if o.TotalFees != 0 {
		fee = &banexg.Fee{Currency: quote, Cost: float64(o.TotalFees)}
	}
	ts := utils.ParseTimeMs(o.CreationTime)
	return &banexg.Order{
		ID: o.OrderId, ClientOrderID: o.ClientOrderId, Timestamp: ts, LastUpdateTimestamp: e.MilliSeconds(),
		Status: status, Symbol: symbol, Type: orderType(o.OrderType, o.PostOnly == "true"), TimeInForce: tifNames[o.TimeInForce],
		Side: strings.ToLower(o.Side), Price: float64(o.LimitPrice), Average: float64(o.AvgPrice), Amount: amount,
		Filled: filled, Remaining: remaining, StopPrice: float64(o.StopPrice), Cost: float64(o.FilledValue),
		PostOnly: o.PostOnly == "true", Fee: fee,
	}
}

func (e *Coinbase) handleWsUser(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var ev struct {
		Type   string     `json:"type"`
		Orders []*wsOrder `json:"orders"`
	}
	if err := utils.UnmarshalTo(raw, &ev); err != nil {
		return err
	}
	chanKey := client.Prefix("mytrades")
	for _, wo := range ev.Orders {
		o := parseWsOrder(e, wo)
		trade := e.fills.MyTrade(e, o, ev.Type == wsSnapshot)
		if trade != nil {
			banexg.WriteOutChan(e.Exchange, chanKey, trade, true)
		}
	}
	return nil
}
