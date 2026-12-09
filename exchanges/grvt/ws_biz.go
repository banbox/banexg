package grvt

import (
	"encoding/json"
	"strings"
	"sync/atomic"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// Subscription keys are banexg.WsKey(stream, payload...); the payload is turned into the GRVT selector:
//
//	v1.book.s   [instrument]            -> "<inst>@500-<depth>"
//	v1.trade    [instrument]            -> "<inst>@50"
//	v1.candle   [instrument, interval]  -> "<inst>@<interval>-TRADE"
//	private     [subAccount]            -> "<subAccount>" (all instruments)
//
// GRVT keeps one secondary selector (depth / interval) per instrument and stream and connection: subscribing
// another one replaces the previous.

var wsReqID atomic.Int64

type wsFeed struct {
	Stream   string          `json:"stream"`
	Selector string          `json:"selector"`
	Feed     json.RawMessage `json:"feed"`
	Error    *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (e *Grvt) wsClient(private bool, accName string) (*banexg.WsClient, *errs.Error) {
	if private {
		return e.GetClient(e.GetHost(HostWsTrades), banexg.MarketLinear, accName)
	}
	return e.GetClient(e.GetHost(HostWsMarket), banexg.MarketLinear, "")
}

// selector builds the selector string of a key.
func selector(client *banexg.WsClient, stream string, payload []string) string {
	switch stream {
	case StreamBook:
		depth := defBookDepth
		limits, lock := client.LockOdBookLimits()
		if v := limits[payload[0]]; v > 0 {
			depth = v
		}
		lock.Unlock()
		return payload[0] + "@" + utils.FmtFloat(wsBookRateMs) + "-" + utils.FmtFloat(float64(depth))
	case StreamTrade:
		return payload[0] + "@50"
	case StreamCandle:
		return payload[0] + "@" + payload[1] + "-TRADE"
	}
	return strings.Join(payload, "-")
}

func wsRequest(client *banexg.WsClient, key, method string) map[string]interface{} {
	stream, payload := banexg.ParseWsKey(key)
	return map[string]interface{}{
		"jsonrpc": "2.0", "method": method, "id": wsReqID.Add(1),
		"params": map[string]interface{}{"stream": stream, "selectors": []string{selector(client, stream, payload)}},
	}
}

func watch[T any](e *Grvt, private bool, accName, outName string, keys, refs []string, params map[string]interface{}) (chan T, *errs.Error) {
	client, err := e.wsClient(private, accName)
	if err != nil {
		return nil, err
	}
	return banexg.Watch[T](e.Exchange, client, outName, "", keys, refs, params)
}

func (e *Grvt) unwatch(keys, refs []string, outName string) *errs.Error {
	client, err := e.wsClient(false, "")
	if err != nil {
		return err
	}
	return e.Unwatch(client, outName, keys, refs)
}

func (e *Grvt) wsMarkets(symbols []string) ([]*banexg.Market, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	markets, err := e.symbolsOrAll(symbols)
	if err != nil {
		return nil, err
	}
	return markets, nil
}

func instKeys(stream string, markets []*banexg.Market, extra string) []string {
	keys := make([]string, len(markets))
	for i, m := range markets {
		if extra == "" {
			keys[i] = banexg.WsKey(stream, m.ID)
		} else {
			keys[i] = banexg.WsKey(stream, m.ID, extra)
		}
	}
	return keys
}

func (e *Grvt) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.wsMarkets(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient(false, "")
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, m := range markets {
		limits[m.ID] = bookDepth(limit)
	}
	lock.Unlock()
	return watch[*banexg.OrderBook](e, false, "", "book", instKeys(StreamBook, markets, ""), symbols, params)
}

func (e *Grvt) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.wsMarkets(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(instKeys(StreamBook, markets, ""), symbols, "book")
}

func (e *Grvt) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	markets, err := e.wsMarkets(symbols)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, false, "", "trades", instKeys(StreamTrade, markets, ""), symbols, params)
}

func (e *Grvt) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.wsMarkets(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(instKeys(StreamTrade, markets, ""), symbols, "trades")
}

// candleKeys builds [instrument, interval] keys and their refs. One interval per instrument per connection.
func (e *Grvt) candleKeys(jobs [][2]string) ([]string, []string, *errs.Error) {
	keys, refs := make([]string, len(jobs)), make([]string, len(jobs))
	seen := map[string]string{}
	for i, job := range jobs {
		iv, err := e.TimeFrame(job[1])
		if err != nil {
			return nil, nil, err
		}
		m, err := e.GetMarket(job[0])
		if err != nil {
			return nil, nil, err
		}
		if old, ok := seen[m.ID]; ok && old != iv {
			return nil, nil, errs.NewMsg(errs.CodeParamInvalid, "grvt serves one candle interval per instrument per connection: %s", job[0])
		}
		seen[m.ID] = iv
		keys[i], refs[i] = banexg.WsKey(StreamCandle, m.ID, iv), job[0]+"|"+job[1]
	}
	return keys, refs, nil
}

func (e *Grvt) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, false, "", "candle", keys, refs, params)
}

func (e *Grvt) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return err
	}
	keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return err
	}
	return e.unwatch(keys, refs, "candle")
}

// watchPrivate subscribes a trading stream of the sub account.
func watchPrivate[T any](e *Grvt, params map[string]interface{}, stream, outName string) (chan T, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	sub, err := e.subAccount(acc.Name)
	if err != nil {
		return nil, err
	}
	return watch[T](e, true, acc.Name, outName, []string{banexg.WsKey(stream, sub)}, []string{"account"}, args)
}

// WatchMyTrades streams the fills of the sub account.
func (e *Grvt) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	return watchPrivate[*banexg.MyTrade](e, params, StreamFill, "mytrades")
}

// WatchPositions streams position updates of the sub account: each push carries the changed instrument
// (size 0 means the position was closed).
func (e *Grvt) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	return watchPrivate[[]*banexg.Position](e, params, StreamPosition, "positions")
}

func makeHandleWsMsg(e *Grvt) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil || !strings.HasPrefix(item.Text, "{") {
			return
		}
		var msg wsFeed
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("grvt ws msg unmarshal fail", zap.Error(err))
			return
		}
		if msg.Error != nil {
			log.Error("grvt ws error", zap.Int("code", msg.Error.Code), zap.String("msg", msg.Error.Message))
			return
		}
		if len(msg.Feed) == 0 {
			return // subscribe / unsubscribe acknowledgements
		}
		var err *errs.Error
		switch msg.Stream {
		case StreamBook:
			err = e.handleWsBook(client, msg.Feed)
		case StreamTrade:
			err = e.handleWsTrade(client, msg.Feed)
		case StreamCandle:
			err = e.handleWsCandle(client, msg.Feed)
		case StreamFill:
			err = e.handleWsFill(client, msg.Feed)
		case StreamPosition:
			err = e.handleWsPosition(client, msg.Feed)
		}
		if err != nil {
			log.Error("handle grvt ws msg fail", zap.String("stream", msg.Stream), zap.String("err", err.Short()))
		}
	}
}

func (e *Grvt) handleWsBook(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	b, _, err := utils.DecodeItem[Book](raw)
	if err != nil {
		return err
	}
	limits, lock := client.LockOdBookLimits()
	limit := limits[b.Instrument]
	lock.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), parseBook(e.SymbolByID(b.Instrument, ""), b, limit), true)
	return nil
}

func (e *Grvt) handleWsTrade(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	t, info, err := utils.DecodeItem[Trade](raw)
	if err != nil {
		return err
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), parseTrade(e.SymbolByID(t.Instrument, ""), t, info), true)
	return nil
}

func parseTrade(symbol string, t *Trade, info *banexg.Info) *banexg.Trade {
	price, size := float64(t.Price), float64(t.Size)
	return &banexg.Trade{ID: t.TradeID, Symbol: symbol, Side: sideOf(t.IsTakerBuyer), Type: banexg.OdTypeLimit,
		Amount: size, Price: price, Cost: price * size, Timestamp: nsMs(t.EventTime), Info: info}
}

// tfOfCandle derives the timeframe from the candle span: the feed does not name its interval.
func tfOfCandle(c *Candle, closeTime utils.Str) string {
	span := nsMs(closeTime) - nsMs(c.OpenTime)
	for tf, iv := range timeFrameMap {
		if secs, err := utils.TFToSecSafe(tf); err == nil && iv != "" && int64(secs)*1000 == span {
			return tf
		}
	}
	return ""
}

func (e *Grvt) handleWsCandle(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var ct struct {
		CloseTime utils.Str `json:"close_time"`
	}
	if err := utils.UnmarshalTo(raw, &ct); err != nil {
		return err
	}
	c, _, err := utils.DecodeItem[Candle](raw)
	if err != nil {
		return err
	}
	tf := tfOfCandle(c, ct.CloseTime)
	if tf == "" {
		return nil
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("candle"), &banexg.PairTFKline{
		Kline: *parseCandle(c), Symbol: e.SymbolByID(c.Instrument, ""), TimeFrame: tf}, true)
	return nil
}

func (e *Grvt) handleWsFill(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	f, info, err := utils.DecodeItem[Fill](raw)
	if err != nil {
		return err
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), e.parseFill(f, info), true)
	return nil
}

func (e *Grvt) handleWsPosition(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	p, info, err := utils.DecodeItem[Position](raw)
	if err != nil {
		return err
	}
	pos := e.parsePosition(p, info)
	if pos == nil { // closed: report a flat position
		pos = &banexg.Position{ID: p.Instrument, Symbol: e.SymbolByID(p.Instrument, ""), TimeStamp: nsMs(p.EventTime),
			ContractSize: 1, MarginMode: banexg.MarginCross, Info: info}
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), []*banexg.Position{pos}, true)
	return nil
}
