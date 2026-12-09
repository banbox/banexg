package massive

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

const wsStocksPath = "/stocks"

// dataURL is the stocks cluster of the feed (params[banexg.ParamFeed], else banexg.OptFeed, else realtime).
func (e *Massive) dataURL(args map[string]interface{}) (string, *errs.Error) {
	switch feed := utils.PopMapVal(args, banexg.ParamFeed, e.feed); feed {
	case FeedRealtime, "":
		return e.GetHost(HostWsRT) + wsStocksPath, nil
	case FeedDelayed:
		return e.GetHost(HostWsDelayed) + wsStocksPath, nil
	default:
		return "", errs.NewMsg(errs.CodeParamInvalid, "massive websocket feed must be %q or %q, got %q", FeedRealtime, FeedDelayed, feed)
	}
}

func (e *Massive) authMsg(accName string) (interface{}, *errs.Error) {
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"action": "auth", "params": creds.ApiKey}, nil
}

// subMsg builds the (un)subscribe message of keys made by banexg.WsKey(channel, ticker): params "T.AAPL,Q.AAPL".
func subMsg(action string, keys []string) map[string]interface{} {
	params := make([]string, len(keys))
	for i, key := range keys {
		channel, payload := banexg.ParseWsKey(key)
		params[i] = channel + "." + payload[0]
	}
	return map[string]interface{}{"action": action, "params": strings.Join(params, ",")}
}

func channelKeys(channel string, symbols []string) []string {
	keys := make([]string, len(symbols))
	for i, sym := range symbols {
		keys[i] = banexg.WsKey(channel, idOf(sym))
	}
	return keys
}

// watchMarket subscribes one channel for all symbols and returns the shared output channel.
func watchMarket[T any](e *Massive, symbols []string, channel, outName, dumpName string, params map[string]interface{}) (chan T, *errs.Error) {
	args := utils.SafeParams(params)
	url, err := e.dataURL(args)
	if err != nil {
		return nil, err
	}
	client, err := e.GetClient(url, banexg.MarketSpot, e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	if err = e.ws.Subscribe(client, channelKeys(channel, symbols)); err != nil {
		return nil, err
	}
	return banexg.WatchChan[T](e.Exchange, client, outName, dumpName, symbols, args), nil
}

func (e *Massive) unwatchMarket(symbols []string, channel, outName string, params map[string]interface{}) *errs.Error {
	args := utils.SafeParams(params)
	url, err := e.dataURL(args)
	if err != nil {
		return err
	}
	client, err := e.GetClient(url, banexg.MarketSpot, e.GetAccName(args))
	if err != nil {
		return err
	}
	if err = e.ws.Unsubscribe(client, channelKeys(channel, symbols)); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix(outName), symbols...)
	return nil
}

// WatchOrderBooks streams the top of book (NBBO) from the quotes channel (real-time, Advanced plan); limit is ignored.
func (e *Massive) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	return watchMarket[*banexg.OrderBook](e, symbols, WsChanQuotes, "book", "WatchOrderBooks", params)
}

func (e *Massive) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	return e.unwatchMarket(symbols, WsChanQuotes, "book", params)
}

// WatchTrades streams ticks from the trades channel (Developer plan delayed, Advanced real-time).
func (e *Massive) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	return watchMarket[*banexg.Trade](e, symbols, WsChanTrades, "trades", "WatchTrades", params)
}

func (e *Massive) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	return e.unwatchMarket(symbols, WsChanTrades, "trades", params)
}

// candleSymbols checks that every job asks for 1m bars, the only bar stream served here, and returns the symbols.
func candleSymbols(jobs [][2]string) ([]string, *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		if job[1] != "1m" {
			return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "massive streams 1m bars only, got %q", job[1])
		}
		symbols[i] = job[0]
	}
	return symbols, nil
}

// WatchOHLCVs streams 1m bars from the minute aggregates channel (Starter plan delayed, Advanced real-time).
// A bar is emitted per minute with trades and is final when sent.
func (e *Massive) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	symbols, err := candleSymbols(jobs)
	if err != nil {
		return nil, err
	}
	return watchMarket[*banexg.PairTFKline](e, symbols, WsChanMinute, "candle", "WatchOHLCVs", params)
}

func (e *Massive) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	symbols, err := candleSymbols(jobs)
	if err != nil {
		return err
	}
	return e.unwatchMarket(symbols, WsChanMinute, "candle", params)
}

func makeHandleWsMsg(e *Massive) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		if err := e.handleStream(client, item.Text); err != nil {
			log.Error("handle ws msg fail", zap.String("url", client.LogURL), zap.String("err", err.Short()))
		}
	}
}

// handleStream routes the array messages of the stream by their ev field.
func (e *Massive) handleStream(client *banexg.WsClient, text string) *errs.Error {
	var rows []json.RawMessage
	if err := json.Unmarshal([]byte(text), &rows); err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	for _, raw := range rows {
		var head wsHead
		if err := json.Unmarshal(raw, &head); err != nil {
			return errs.New(errs.CodeUnmarshalFail, err)
		}
		var err *errs.Error
		switch head.Ev {
		case WsChanTrades:
			err = e.handleWsTrade(client, raw)
		case WsChanQuotes:
			err = e.handleWsQuote(client, raw)
		case WsChanMinute:
			err = e.handleWsMinute(client, raw)
		case "status":
			e.handleWsStatus(client, raw)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// handleWsStatus logs failures; "connected", "auth_success" and "success" need no action.
func (e *Massive) handleWsStatus(client *banexg.WsClient, raw json.RawMessage) {
	var st wsStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	switch st.Status {
	case "auth_failed", "max_connections", "error":
		log.Error("massive ws status", zap.String("url", client.LogURL), zap.String("status", st.Status), zap.String("msg", st.Message))
	}
}

func (e *Massive) handleWsTrade(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var t wsTrade
	if err := utils.UnmarshalTo(raw, &t); err != nil {
		return err
	}
	size := float64(t.S)
	if t.Ds != "" { // fractional size
		size = utils.StrToFloat(t.Ds)
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{
		ID: t.I, Symbol: symbolOf(t.Sym), Amount: size, Price: float64(t.P), Cost: size * float64(t.P), Timestamp: t.T,
	}, true)
	return nil
}

func (e *Massive) handleWsQuote(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var q wsQuote
	if err := utils.UnmarshalTo(raw, &q); err != nil {
		return err
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"),
		e.QuoteBook(symbolOf(q.Sym), float64(q.Bp), float64(q.Bs), float64(q.Ap), float64(q.As), quoteTS(q.T, e.MilliSeconds())), true)
	return nil
}

func (e *Massive) handleWsMinute(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var b wsMinute
	if err := utils.UnmarshalTo(raw, &b); err != nil {
		return err
	}
	vol := float64(b.V)
	if b.Dv != "" {
		vol = utils.StrToFloat(b.Dv)
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("candle"), &banexg.PairTFKline{
		Kline: banexg.Kline{Time: b.S, Open: float64(b.O), High: float64(b.H), Low: float64(b.L), Close: float64(b.C),
			Volume: vol, Quote: vol * float64(b.Vw)},
		Symbol: symbolOf(b.Sym), TimeFrame: "1m",
	}, true)
	return nil
}
