package alpaca

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// wsFeeds are the market data streams served under /v2 of HostWsData.
var wsFeeds = []string{"iex", "sip", "delayed_sip", "test"}

// dataURL is the market data stream of the feed (params[banexg.ParamFeed], else banexg.OptFeed, else iex).
func (e *Alpaca) dataURL(args map[string]interface{}) (string, *errs.Error) {
	feed := utils.PopMapVal(args, banexg.ParamFeed, e.feed)
	if feed == "" {
		feed = "iex"
	}
	if !slices.Contains(wsFeeds, feed) {
		return "", errs.NewMsg(errs.CodeParamInvalid, "alpaca websocket feed must be one of %v, got %q", wsFeeds, feed)
	}
	return e.GetHost(HostWsData) + "/" + feed, nil
}

func (e *Alpaca) isTradeClient(client *banexg.WsClient) bool {
	return client.URL == e.GetHost(HostWsTrd)
}

func (e *Alpaca) authMsg(accName string) (interface{}, *errs.Error) {
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"action": "auth", "key": creds.ApiKey, "secret": creds.Secret}, nil
}

// subMsg builds the message that adds (subscribe/unsubscribe) the keys of the market data stream,
// or the listen message of the trade updates stream.
func subMsg(trade bool, action string, keys []string) map[string]interface{} {
	if trade {
		streams := []string{}
		if action == "subscribe" && len(keys) > 0 {
			streams = append(streams, wsTradeStrm)
		}
		return map[string]interface{}{"action": "listen", "data": map[string]interface{}{"streams": streams}}
	}
	msg := map[string]interface{}{"action": action}
	for _, key := range keys {
		channel, payload := banexg.ParseWsKey(key)
		ids, _ := msg[channel].([]string)
		msg[channel] = append(ids, payload...)
	}
	return msg
}

// watch subscribes keys and returns the shared output channel.
func watch[T any](e *Alpaca, url, accName, outName string, keys, refs []string, params map[string]interface{}, dumpName string) (chan T, *errs.Error) {
	client, err := e.GetClient(url, banexg.MarketSpot, accName)
	if err != nil {
		return nil, err
	}
	if err = e.ws.Subscribe(client, keys); err != nil {
		return nil, err
	}
	return banexg.WatchChan[T](e.Exchange, client, outName, dumpName, refs, params), nil
}

func (e *Alpaca) unwatch(params map[string]interface{}, outName string, keys, refs []string) *errs.Error {
	args := utils.SafeParams(params)
	url, err := e.dataURL(args)
	if err != nil {
		return err
	}
	client, err := e.GetClient(url, banexg.MarketSpot, e.GetAccName(args))
	if err != nil {
		return err
	}
	if err = e.ws.Unsubscribe(client, keys); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix(outName), refs...)
	return nil
}

// watchMarket resolves symbols and subscribes one market data channel for all of them.
func watchMarket[T any](e *Alpaca, symbols []string, channel, outName, dumpName string, params map[string]interface{}) (chan T, *errs.Error) {
	args := utils.SafeParams(params)
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	url, err := e.dataURL(args)
	if err != nil {
		return nil, err
	}
	return watch[T](e, url, e.GetAccName(args), outName, channelKeys(channel, markets), symbols, args, dumpName)
}

func channelKeys(channel string, markets []*banexg.Market) []string {
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = banexg.WsKey(channel, m.ID)
	}
	return keys
}

func (e *Alpaca) unwatchMarket(symbols []string, channel, outName string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(params, outName, channelKeys(channel, markets), symbols)
}

// WatchOrderBooks streams the top of book (NBBO) from the quotes channel; limit is ignored (one level).
func (e *Alpaca) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	return watchMarket[*banexg.OrderBook](e, symbols, WsChanQuotes, "book", "WatchOrderBooks", params)
}

func (e *Alpaca) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	return e.unwatchMarket(symbols, WsChanQuotes, "book", params)
}

func (e *Alpaca) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	return watchMarket[*banexg.Trade](e, symbols, WsChanTrades, "trades", "WatchTrades", params)
}

func (e *Alpaca) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	return e.unwatchMarket(symbols, WsChanTrades, "trades", params)
}

// candleSymbols checks that every job asks for 1m bars, the only bar stream of stocks, and returns the symbols.
func candleSymbols(jobs [][2]string) ([]string, []string, *errs.Error) {
	symbols, refs := make([]string, len(jobs)), make([]string, len(jobs))
	for i, job := range jobs {
		if job[1] != "1m" {
			return nil, nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "alpaca streams 1m bars only, got %q", job[1])
		}
		symbols[i], refs[i] = job[0], job[0]+"@"+job[1]
	}
	return symbols, refs, nil
}

func (e *Alpaca) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	symbols, _, err := candleSymbols(jobs)
	if err != nil {
		return nil, err
	}
	return watchMarket[*banexg.PairTFKline](e, symbols, WsChanBars, "candle", "WatchOHLCVs", params)
}

func (e *Alpaca) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	symbols, _, err := candleSymbols(jobs)
	if err != nil {
		return err
	}
	return e.unwatchMarket(symbols, WsChanBars, "candle", params)
}

// WatchMyTrades streams fills (and canceled/expired/rejected states) from the trade_updates stream.
// Alpaca sends that stream in binary frames; see the readme for the root package support it needs.
func (e *Alpaca) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	return watch[*banexg.MyTrade](e, e.GetHost(HostWsTrd), e.GetAccName(args), "mytrades", []string{wsTradeStrm}, []string{"account"}, args, "WatchMyTrades")
}

func makeHandleWsMsg(e *Alpaca) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var err *errs.Error
		if e.isTradeClient(client) {
			err = e.handleTradeStream(client, item.Text)
		} else {
			err = e.handleDataStream(client, item.Text)
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("url", client.LogURL), zap.String("err", err.Short()))
		}
	}
}

// handleDataStream routes the array messages of the market data stream by their T field.
func (e *Alpaca) handleDataStream(client *banexg.WsClient, text string) *errs.Error {
	var rows []json.RawMessage
	if err := json.Unmarshal([]byte(text), &rows); err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	for _, raw := range rows {
		// a map keeps "T" (message type) apart from "t" (timestamp); structs would fold the keys together
		var head map[string]json.RawMessage
		if err := json.Unmarshal(raw, &head); err != nil {
			return errs.New(errs.CodeUnmarshalFail, err)
		}
		var typ string
		_ = json.Unmarshal(head["T"], &typ)
		var err *errs.Error
		switch typ {
		case "t":
			err = e.handleWsTrade(client, raw)
		case "q":
			err = e.handleWsQuote(client, raw)
		case "b":
			err = e.handleWsBar(client, raw)
		case "error":
			log.Error("alpaca ws error", zap.ByteString("msg", raw))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (e *Alpaca) handleWsTrade(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	t, _, err := utils.DecodeItem[Trade](raw)
	if err != nil {
		return err
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{
		ID: utils.FmtFloat(float64(t.I)), Symbol: e.SymbolByID(t.S, ""), Amount: float64(t.Sz), Price: float64(t.P),
		Cost: float64(t.Sz * t.P), Timestamp: utils.ParseTimeMs(t.T),
	}, true)
	return nil
}

func (e *Alpaca) handleWsQuote(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	q, _, err := utils.DecodeItem[Quote](raw)
	if err != nil {
		return err
	}
	book := e.QuoteBook(e.SymbolByID(q.S, ""), float64(q.Bp), float64(q.Bs), float64(q.Ap), float64(q.As), quoteTS(q, e.MilliSeconds()))
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), book, true)
	return nil
}

func (e *Alpaca) handleWsBar(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	b, _, err := utils.DecodeItem[Bar](raw)
	if err != nil {
		return err
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("candle"), &banexg.PairTFKline{
		Kline: *barToKline(b), Symbol: e.SymbolByID(b.S, ""), TimeFrame: "1m",
	}, true)
	return nil
}

// handleTradeStream handles {"stream": ..., "data": ...} messages of the trade updates stream.
func (e *Alpaca) handleTradeStream(client *banexg.WsClient, text string) *errs.Error {
	var msg struct {
		Stream string          `json:"stream"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(text), &msg); err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	if msg.Stream != wsTradeStrm {
		if strings.Contains(string(msg.Data), "unauthorized") {
			log.Error("alpaca trade stream unauthorized", zap.String("url", client.LogURL))
		}
		return nil // authorization / listening acknowledgements
	}
	trade, err := e.parseTradeUpdate(msg.Data)
	if err != nil || trade == nil {
		return err
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), trade, true)
	return nil
}

// parseTradeUpdate turns a trade_updates event into a MyTrade: one per fill (execution price and quantity),
// and one for canceled/expired/rejected orders; other events give nil.
func (e *Alpaca) parseTradeUpdate(raw json.RawMessage) (*banexg.MyTrade, *errs.Error) {
	u, info, err := utils.DecodeItem[struct {
		Event       string    `json:"event"`
		ExecutionId string    `json:"execution_id"`
		Price       utils.Num `json:"price"`
		Qty         utils.Num `json:"qty"`
		Timestamp   string    `json:"timestamp"`
		Order       Order     `json:"order"`
	}](raw)
	if err != nil {
		return nil, err
	}
	od := e.parseOrder(&u.Order, nil)
	if orderInfo, ok := info.Map()["order"].(map[string]interface{}); ok {
		od.Info = banexg.InfoOf(orderInfo)
	}
	trade := banexg.Trade{
		ID: u.Order.Id + ":" + u.Event, Symbol: od.Symbol, Side: od.Side, Type: od.Type, Order: od.ID,
		Amount: od.Amount, Price: od.Price, Timestamp: utils.ParseTimeMs(u.Timestamp), Info: info,
	}
	switch u.Event {
	case "fill", "partial_fill":
		trade.ID, trade.Amount, trade.Price = u.ExecutionId, float64(u.Qty), float64(u.Price)
	case "canceled", "expired", "rejected":
	default:
		return nil, nil
	}
	trade.Cost = trade.Amount * trade.Price
	return &banexg.MyTrade{Trade: trade, Filled: od.Filled, ClientID: od.ClientOrderID, Average: od.Average,
		State: od.Status, Info: info}, nil
}
