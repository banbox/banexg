package bingx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

/*
BingX websocket. Spot (wss://open-api-ws.bingx.com/market) and swap (wss://open-api-swap.bingx.com/swap-market)
are separate endpoints; frames are gzip-compressed (the shared WebSocket.ReadMsg inflates them).
Heartbeat: swap sends the text frame "Ping" and expects "Pong"; spot sends {"ping":"<id>","time":"<t>"} and
expects {"pong":"<id>","time":"<t>"}. Subscribe with {"id","reqType":"sub"|"unsub","dataType":"BTC-USDT@trade"}.
Depth channels push full top-N snapshots. Private streams connect with ?listenKey=<key> (valid 1h, renewed
every 25 min): swap pushes ORDER_TRADE_UPDATE/ACCOUNT_UPDATE/ACCOUNT_CONFIG_UPDATE without subscription, spot needs
the dataTypes spot.executionReport and ACCOUNT_UPDATE.
*/

const (
	wsChanDepth       = "depth"
	wsChanTrade       = "trade"
	wsChanKline       = "kline"
	wsChanSpotOrders  = "spot.executionReport"
	wsChanSpotBalance = "ACCOUNT_UPDATE"
)

var wsReqSeq atomic.Int64

// wsMsg is the common shape of push and ack messages (Go matches exact JSON keys first, so e/E etc. stay apart).
type wsMsg struct {
	Code      int             `json:"code"`
	Msg       string          `json:"msg"`
	DataType  string          `json:"dataType"`
	Data      json.RawMessage `json:"data"`
	Ts        int64           `json:"ts"`
	Timestamp int64           `json:"timestamp"`
	Event     string          `json:"e"`
	EventTs   int64           `json:"E"`
	S         string          `json:"s"`
	O         json.RawMessage `json:"o"`
	A         json.RawMessage `json:"a"`
	Ac        json.RawMessage `json:"ac"`
}

type wsTrade struct {
	Event  string    `json:"e"`
	Time   int64     `json:"E"`
	Symbol string    `json:"s"`
	Id     utils.Str `json:"t"`
	Price  utils.Num `json:"p"`
	Qty    utils.Num `json:"q"`
	Ts     int64     `json:"T"`
	Maker  bool      `json:"m"` // the buyer is the maker, so the taker sold
}

type wsKline struct {
	Open   utils.Num `json:"o"`
	High   utils.Num `json:"h"`
	Low    utils.Num `json:"l"`
	Close  utils.Num `json:"c"`
	Volume utils.Num `json:"v"`
	Quote  utils.Num `json:"q"`
	Count  int64     `json:"n"`
	Start  int64     `json:"t"`
	Ts     int64     `json:"T"` // swap: open time; spot: close time (see parse)
	Symbol string    `json:"s"`
}

// wsPong is WsPing.OnFrame: it answers the heartbeats ("Ping" text and {"ping":id,"time":t}) and passes other
// frames on; the transport has inflated them already.
func wsPong(frame []byte) (interface{}, bool) {
	if string(frame) == "Ping" || string(frame) == "ping" {
		return []byte("Pong"), true
	}
	if bytes.HasPrefix(frame, []byte(`{"ping"`)) {
		var ping struct {
			Ping string `json:"ping"`
			Time string `json:"time"`
		}
		if json.Unmarshal(frame, &ping) == nil && ping.Ping != "" {
			return map[string]string{"pong": ping.Ping, "time": ping.Time}, true
		}
	}
	return nil, false
}

func wsHost(marketType string) string {
	if marketType == banexg.MarketSpot {
		return HostWsSpot
	}
	return HostWsLinear
}

// getWsClient returns the public (accName "") or private client of a market type.
func (e *BingX) getWsClient(marketType, accName string) (*banexg.WsClient, *errs.Error) {
	return e.GetClient(e.GetHost(wsHost(marketType)), marketType, accName)
}

// refreshWsURL appends the listenKey of private clients before every (re)connect.
func (e *BingX) refreshWsURL(url, marketType, accName string) (string, error) {
	if accName == "" {
		return url, nil
	}
	key, err := e.ensureListenKey(accName)
	if err != nil {
		return "", err
	}
	return url + "?listenKey=" + key, nil
}

// dataTypeOf converts a subscription key (banexg.WsKey) into the BingX dataType.
func dataTypeOf(key, marketType string) string {
	ch, p := banexg.ParseWsKey(key)
	switch ch {
	case wsChanDepth:
		dt := p[0] + "@depth" + p[1]
		if marketType != banexg.MarketSpot {
			dt += "@500ms"
		}
		return dt
	case wsChanTrade:
		return p[0] + "@trade"
	case wsChanKline:
		tf := timeFrameMap[p[1]]
		if marketType == banexg.MarketSpot {
			tf = spotWsFrames[p[1]]
		}
		return p[0] + "@kline_" + tf
	}
	return ch
}

func subRequest(reqType, dataType string) map[string]string {
	return map[string]string{"id": fmt.Sprintf("bx%d", wsReqSeq.Add(1)), "reqType": reqType, "dataType": dataType}
}

// subscribe adds subscription keys for symbols grouped per market type and returns the clients used.
func (e *BingX) subscribe(symbols []string, keyOf func(*banexg.Market) string) ([]*banexg.WsClient, *errs.Error) {
	byType, order, err := e.groupByType(symbols)
	if err != nil {
		return nil, err
	}
	var clients []*banexg.WsClient
	for _, mt := range order {
		client, err := e.getWsClient(mt, "")
		if err != nil {
			return nil, err
		}
		keys := make([]string, 0, len(byType[mt]))
		for _, m := range byType[mt] {
			keys = append(keys, keyOf(m))
		}
		if err = client.Subscribe(0, keys, false); err != nil {
			return nil, err
		}
		clients = append(clients, client)
	}
	return clients, nil
}

func (e *BingX) groupByType(symbols []string) (map[string][]*banexg.Market, []string, *errs.Error) {
	if len(symbols) == 0 {
		return nil, nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, nil, err
	}
	byType := map[string][]*banexg.Market{}
	var order []string
	for _, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			return nil, nil, err
		}
		if _, ok := byType[m.Type]; !ok {
			order = append(order, m.Type)
		}
		byType[m.Type] = append(byType[m.Type], m)
	}
	return byType, order, nil
}

// unsubscribe drops the subscribed keys of a channel matching the given market ids and tells the server.
func (e *BingX) unsubscribe(channel string, symbols []string, match func(payload []string) bool) ([]*banexg.WsClient, *errs.Error) {
	byType, order, err := e.groupByType(symbols)
	if err != nil {
		return nil, err
	}
	var clients []*banexg.WsClient
	for _, mt := range order {
		client, err := e.getWsClient(mt, "")
		if err != nil {
			return nil, err
		}
		ids := map[string]bool{}
		for _, m := range byType[mt] {
			ids[m.ID] = true
		}
		byConn := banexg.MatchSubKeys(client, channel, func(p []string) bool { return ids[p[0]] && match(p) })
		err = client.Unsubscribe(banexg.FlatKeys(byConn))
		if err != nil {
			return nil, err
		}
		clients = append(clients, client)
	}
	return clients, nil
}

// depthLevels picks the smallest documented level (5/10/20/50/100) that covers limit; 100 for no limit.
func depthLevels(limit int) string {
	for _, n := range []int{5, 10, 20, 50, 100} {
		if limit > 0 && limit <= n {
			return fmt.Sprint(n)
		}
	}
	return "100"
}

func (e *BingX) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	levels := depthLevels(limit)
	clients, err := e.subscribe(symbols, func(m *banexg.Market) string { return banexg.WsKey(wsChanDepth, m.ID, levels) })
	if err != nil {
		return nil, err
	}
	out := banexg.GetWsOutChan(e.Exchange, clients[0].Prefix("books"), func(n int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, n) }, params)
	for _, c := range clients {
		e.AddWsChanRefs(c.Prefix("books"), symbols...)
	}
	e.DumpWS("WatchOrderBooks", symbols)
	return out, nil
}

func (e *BingX) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	clients, err := e.unsubscribe(wsChanDepth, symbols, func([]string) bool { return true })
	if err != nil {
		return err
	}
	for _, c := range clients {
		e.DelWsChanRefs(c.Prefix("books"), symbols...)
	}
	return nil
}

func (e *BingX) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	clients, err := e.subscribe(symbols, func(m *banexg.Market) string { return banexg.WsKey(wsChanTrade, m.ID) })
	if err != nil {
		return nil, err
	}
	out := banexg.GetWsOutChan(e.Exchange, clients[0].Prefix("trades"), func(n int) chan *banexg.Trade { return make(chan *banexg.Trade, n) }, params)
	for _, c := range clients {
		e.AddWsChanRefs(c.Prefix("trades"), symbols...)
	}
	e.DumpWS("WatchTrades", symbols)
	return out, nil
}

func (e *BingX) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	clients, err := e.unsubscribe(wsChanTrade, symbols, func([]string) bool { return true })
	if err != nil {
		return err
	}
	for _, c := range clients {
		e.DelWsChanRefs(c.Prefix("trades"), symbols...)
	}
	return nil
}

// WatchOHLCVs subscribes klines; spot supports 1m/5m/15m/30m/1h/1d, swap every REST timeframe.
func (e *BingX) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	if len(jobs) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "jobs required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var out chan *banexg.PairTFKline
	for _, job := range jobs {
		m, err := e.GetMarket(job[0])
		if err != nil {
			return nil, err
		}
		frames := timeFrameMap
		if m.Spot {
			frames = spotWsFrames
		}
		if frames[job[1]] == "" {
			return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "bingx %s websocket does not support timeframe %s", m.Type, job[1])
		}
		client, err := e.getWsClient(m.Type, "")
		if err != nil {
			return nil, err
		}
		if err = client.Subscribe(0, []string{banexg.WsKey(wsChanKline, m.ID, job[1])}, false); err != nil {
			return nil, err
		}
		chanKey := client.Prefix("candle")
		out = banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan *banexg.PairTFKline { return make(chan *banexg.PairTFKline, n) }, params)
		e.AddWsChanRefs(chanKey, job[0]+"@"+job[1])
	}
	e.DumpWS("WatchOHLCVs", jobs)
	return out, nil
}

func (e *BingX) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	for _, job := range jobs {
		clients, err := e.unsubscribe(wsChanKline, []string{job[0]}, func(p []string) bool { return p[1] == job[1] })
		if err != nil {
			return err
		}
		for _, c := range clients {
			e.DelWsChanRefs(c.Prefix("candle"), job[0]+"@"+job[1])
		}
	}
	return nil
}

// ---------------------------------- handlers ----------------------------------

func makeHandleWsMsg(e *BingX) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsMsg
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil { // not utils.Unmarshal*: ids must keep full precision
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		switch {
		case msg.Code != 0:
			log.Error("ws error", zap.Int("code", msg.Code), zap.String("msg", msg.Msg), zap.String("type", msg.DataType))
		case msg.DataType == wsChanSpotOrders:
			e.handleSpotOrder(client, msg.Data)
		case strings.Contains(msg.DataType, "@"):
			e.handleMarketData(client, &msg)
		case msg.Event == "ORDER_TRADE_UPDATE" || msg.Event == "TRADE_UPDATE":
			e.handleSwapOrder(client, msg.O)
		case msg.Event == "ACCOUNT_UPDATE":
			e.handleAccountUpdate(client, msg.A)
		case msg.Event == "ACCOUNT_CONFIG_UPDATE":
			e.handleAccountConfig(client, msg.Ac)
		}
	}
}

func (e *BingX) handleMarketData(client *banexg.WsClient, msg *wsMsg) {
	parts := strings.Split(msg.DataType, "@")
	market := e.MarketByID(parts[0], client.MarketType)
	if market == nil || len(parts) < 2 {
		return
	}
	switch kind := parts[1]; {
	case strings.HasPrefix(kind, wsChanDepth):
		e.handleWsBook(client, market, msg)
	case kind == wsChanTrade:
		e.handleWsTrades(client, market, msg)
	case strings.HasPrefix(kind, wsChanKline+"_"):
		e.handleWsKline(client, market, strings.TrimPrefix(kind, wsChanKline+"_"), msg)
	}
}

func (e *BingX) handleWsBook(client *banexg.WsClient, market *banexg.Market, msg *wsMsg) {
	var d struct {
		depth
		LastUpdateId int64 `json:"lastUpdateId"`
	}
	if err := json.Unmarshal(msg.Data, &d); err != nil {
		log.Error("ws depth decode fail", zap.Error(err))
		return
	}
	if d.Ts == 0 {
		d.Ts = max(msg.Ts, msg.Timestamp)
	}
	book := toBook(market.Symbol, &d.depth, 0)
	book.Nonce = d.LastUpdateId
	banexg.WriteOutChan(e.Exchange, client.Prefix("books"), book, true)
}

// handleWsTrades accepts both shapes of the trade push: an object, or an array of trades.
func (e *BingX) handleWsTrades(client *banexg.WsClient, market *banexg.Market, msg *wsMsg) {
	rows, _, err := decodeRows[wsTrade](msg.Data)
	if err != nil {
		log.Error("ws trade decode fail", zap.Error(err))
		return
	}
	chanKey := client.Prefix("trades")
	for _, t := range rows {
		side := banexg.OdSideBuy
		if t.Maker {
			side = banexg.OdSideSell
		}
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.Trade{
			ID: string(t.Id), Symbol: market.Symbol, Side: side, Amount: float64(t.Qty), Price: float64(t.Price),
			Cost: float64(t.Qty * t.Price), Timestamp: t.Ts,
		}, true)
	}
}

// handleWsKline parses the swap push (data: [{o,h,l,c,v,T}]) and the spot push (data: {K:{t,T,o,h,l,c,v,q,n}}).
func (e *BingX) handleWsKline(client *banexg.WsClient, market *banexg.Market, interval string, msg *wsMsg) {
	var rows []*wsKline
	if strings.HasPrefix(strings.TrimSpace(string(msg.Data)), "[") {
		if err := json.Unmarshal(msg.Data, &rows); err != nil {
			log.Error("ws kline decode fail", zap.Error(err))
			return
		}
	} else {
		var d struct {
			K wsKline `json:"K"`
		}
		if err := json.Unmarshal(msg.Data, &d); err != nil {
			log.Error("ws kline decode fail", zap.Error(err))
			return
		}
		d.K.Ts = d.K.Start // spot: t is the open time, T the close time
		rows = []*wsKline{&d.K}
	}
	tf := ""
	frames := timeFrameMap
	if market.Spot {
		frames = spotWsFrames
	}
	for name, v := range frames {
		if v == interval {
			tf = name
		}
	}
	for _, k := range rows {
		banexg.WriteOutChan(e.Exchange, client.Prefix("candle"), &banexg.PairTFKline{
			Symbol: market.Symbol, TimeFrame: tf, Kline: banexg.Kline{Time: k.Ts, Open: float64(k.Open), High: float64(k.High),
				Low: float64(k.Low), Close: float64(k.Close), Volume: float64(k.Volume), Quote: float64(k.Quote), TradeNum: k.Count},
		}, true)
	}
}
