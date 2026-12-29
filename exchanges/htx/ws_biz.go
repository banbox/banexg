package htx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

/*
HTX public websocket. Frames are gzip-compressed (the shared WebSocket.ReadMsg inflates them before
OnWsMsg sees the text; inflate also tolerates plain JSON). The server sends {"ping": ts} every 5s (spot) /
20s (contracts) and expects {"pong": ts}. Depth channels push full snapshots, so no local book merge exists.
Private streams (spot /ws/v2, contract V5 /ws/v5/notification) live in ws_private.go; their connections are the
clients that carry a credential account name.
*/

const (
	wsChanTrade = "trade.detail"
	wsChanKline = "kline"
)

// wsMsg is the common shape of push, ack and ping messages.
type wsMsg struct {
	Action  string          `json:"action"` // private spot: ping, push, sub, req
	Op      string          `json:"op"`     // private contracts: ping, notify, sub, auth
	Topic   string          `json:"topic"`
	Ch      string          `json:"ch"`
	Ts      utils.Num       `json:"ts"` // a string in contract ping frames
	Status  string          `json:"status"`
	Code    utils.Str       `json:"code"`
	ErrCode utils.Str       `json:"err-code"` // text in public errors, a number in contract private frames
	ErrMsg  string          `json:"err-msg"`
	Message string          `json:"message"`
	Tick    json.RawMessage `json:"tick"`
	Data    json.RawMessage `json:"data"`
}

type wsTrade struct {
	Id        utils.Str `json:"id"`
	TradeId   utils.Str `json:"tradeId"`
	Ts        int64     `json:"ts"`
	Amount    utils.Num `json:"amount"`
	Quantity  utils.Num `json:"quantity"`
	Price     utils.Num `json:"price"`
	Direction string    `json:"direction"`
}

// getWsClient returns the public client of a market type, or the private one of the credential account accName.
func (e *HTX) getWsClient(marketType, accName string) (*banexg.WsClient, *errs.Error) {
	var host string
	switch {
	case marketType == banexg.MarketSpot && accName == "":
		host = HostWsSpot
	case marketType == banexg.MarketSpot:
		host = HostWsSpotPri
	case marketType == banexg.MarketLinear && accName == "":
		host = HostWsLinear
	case marketType == banexg.MarketLinear:
		host = HostWsLinearPri
	case marketType == banexg.MarketInverse && accName == "":
		host = HostWsInverse
	default:
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "htx websocket does not support market type %s here", marketType)
	}
	return e.GetClient(e.GetHost(host), marketType, accName)
}

func subRequest(op, key string) map[string]interface{} {
	return map[string]interface{}{op: key, "id": key}
}

// subscribe (un)subscribes the keys derived from symbols, grouped per market type; it returns the clients used.
func (e *HTX) subscribe(isSub bool, symbols []string, keyOf func(*banexg.Market) (string, *errs.Error)) ([]*banexg.WsClient, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	byType := map[string][]string{}
	var order []string
	for _, m := range markets {
		key, err := keyOf(m)
		if err != nil {
			return nil, err
		}
		if _, ok := byType[m.Type]; !ok {
			order = append(order, m.Type)
		}
		byType[m.Type] = append(byType[m.Type], key)
	}
	var clients []*banexg.WsClient
	for _, mt := range order {
		client, err := e.getWsClient(mt, "")
		if err != nil {
			return nil, err
		}
		if isSub {
			err = client.Subscribe(0, byType[mt], false)
		} else {
			err = client.Unsubscribe(byType[mt])
		}
		if err != nil {
			return nil, err
		}
		clients = append(clients, client)
	}
	return clients, nil
}

func marketKey(m *banexg.Market, suffix string) string {
	return "market." + m.ID + "." + suffix
}

// bookKey picks the depth channel: spot mbp.refresh.N (5/10/20/150 levels), contracts depth.step6 (20) / step0 (150).
func bookKey(limit int) func(*banexg.Market) (string, *errs.Error) {
	return func(m *banexg.Market) (string, *errs.Error) {
		levels := 150
		for _, n := range []int{5, 10, 20} {
			if limit > 0 && limit <= n && (m.Spot || n == 20) {
				levels = n
				break
			}
		}
		if m.Spot {
			return marketKey(m, fmt.Sprintf("mbp.refresh.%d", levels)), nil
		}
		if levels == 150 {
			return marketKey(m, "depth.step0"), nil
		}
		return marketKey(m, "depth.step6"), nil
	}
}

func constKey(suffix string) func(*banexg.Market) (string, *errs.Error) {
	return func(m *banexg.Market) (string, *errs.Error) { return marketKey(m, suffix), nil }
}

func (e *HTX) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	clients, err := e.subscribe(true, symbols, bookKey(limit))
	if err != nil {
		return nil, err
	}
	chanKey := clients[0].Prefix("books")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, n) }, params)
	for _, c := range clients {
		e.AddWsChanRefs(c.Prefix("books"), symbols...)
	}
	e.DumpWS("WatchOrderBooks", symbols)
	return out, nil
}

func (e *HTX) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	// the depth level is not remembered, so every level variant is unsubscribed
	for _, limit := range []int{5, 10, 20, 0} {
		clients, err := e.subscribe(false, symbols, bookKey(limit))
		if err != nil {
			return err
		}
		for _, c := range clients {
			e.DelWsChanRefs(c.Prefix("books"), symbols...)
		}
	}
	return nil
}

func (e *HTX) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	clients, err := e.subscribe(true, symbols, constKey(wsChanTrade))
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

func (e *HTX) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	clients, err := e.subscribe(false, symbols, constKey(wsChanTrade))
	if err != nil {
		return err
	}
	for _, c := range clients {
		e.DelWsChanRefs(c.Prefix("trades"), symbols...)
	}
	return nil
}

func (e *HTX) watchCandles(isSub bool, jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	if len(jobs) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "jobs required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var out chan *banexg.PairTFKline
	for _, job := range jobs {
		period, err := e.TimeFrame(job[1])
		if err != nil {
			return nil, err
		}
		if m, err := e.GetMarket(job[0]); err != nil {
			return nil, err
		} else if !m.Spot {
			period = linTimeFrames[job[1]]
		}
		if period == "" {
			return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "invalid timeframe for htx ws: %s", job[1])
		}
		clients, err := e.subscribe(isSub, []string{job[0]}, constKey(wsChanKline+"."+period))
		if err != nil {
			return nil, err
		}
		for _, c := range clients {
			chanKey := c.Prefix("candle")
			if !isSub {
				e.DelWsChanRefs(chanKey, job[0]+"@"+job[1])
				continue
			}
			out = banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan *banexg.PairTFKline { return make(chan *banexg.PairTFKline, n) }, params)
			e.AddWsChanRefs(chanKey, job[0]+"@"+job[1])
		}
	}
	if isSub {
		e.DumpWS("WatchOHLCVs", jobs)
	}
	return out, nil
}

func (e *HTX) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	return e.watchCandles(true, jobs, params)
}

func (e *HTX) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	_, err := e.watchCandles(false, jobs, nil)
	return err
}

// ---------------------------------- handlers ----------------------------------

func makeHandleWsMsg(e *HTX) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsMsg
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil { // not utils.Unmarshal*: ids must keep full precision
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		if client.AccName != "" {
			e.handlePrivate(client, &msg)
			return
		}
		if msg.Status == "error" {
			log.Error("ws error", zap.String("msg", msg.ErrMsg))
			return
		}
		if msg.Ch == "" || len(msg.Tick) == 0 {
			return // subscribe / unsubscribe acks
		}
		// ch: market.<id>.<kind...>
		parts := strings.SplitN(msg.Ch, ".", 3)
		if len(parts) < 3 {
			return
		}
		market := e.MarketByID(parts[1], client.MarketType)
		if market == nil {
			return
		}
		client.SetSubsKeyStamp(msg.Ch, bntp.UTCStamp())
		switch kind := parts[2]; {
		case strings.HasPrefix(kind, "mbp.refresh") || strings.HasPrefix(kind, "depth."):
			e.handleWsBook(client, market, &msg)
		case kind == wsChanTrade:
			e.handleWsTrades(client, market, &msg)
		case strings.HasPrefix(kind, wsChanKline+"."):
			e.handleWsKline(client, market, strings.TrimPrefix(kind, wsChanKline+"."), &msg)
		}
	}
}

// wsPong is WsPing.OnFrame: it answers the server ping (public {"ping":ts}, private spot
// {"action":"ping","data":{"ts":ts}}, private contracts {"op":"ping","ts":"ts"}) and passes other frames on.
// The transport has inflated the frame already; the markers are looked up in its head, no JSON parsing.
func wsPong(frame []byte) (interface{}, bool) {
	head := frame[:min(len(frame), 48)]
	switch {
	case bytes.HasPrefix(head, []byte(`{"ping":`)):
		return []byte(`{"pong":` + digitsAfter(frame, `"ping":`) + `}`), true
	case bytes.Contains(head, []byte(`"action":"ping"`)):
		return []byte(`{"action":"pong","data":{"ts":` + digitsAfter(frame, `"ts":`) + `}}`), true
	case bytes.Contains(head, []byte(`"op":"ping"`)):
		return []byte(`{"op":"pong","ts":` + digitsAfter(frame, `"ts":`) + `}`), true
	}
	return nil, false
}

// digitsAfter returns the number that follows key in frame, whether quoted or not.
func digitsAfter(frame []byte, key string) string {
	i := bytes.Index(frame, []byte(key))
	if i < 0 {
		return "0"
	}
	rest := bytes.TrimLeft(frame[i+len(key):], `" `)
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	return string(rest[:n])
}

func (e *HTX) handleWsBook(client *banexg.WsClient, market *banexg.Market, msg *wsMsg) {
	var tick depthTick
	if err := json.Unmarshal(msg.Tick, &tick); err != nil {
		log.Error("ws depth decode fail", zap.Error(err))
		return
	}
	if tick.Ts == 0 {
		tick.Ts = int64(msg.Ts)
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("books"), toBook(market, &tick, 0), true)
}

func (e *HTX) handleWsTrades(client *banexg.WsClient, market *banexg.Market, msg *wsMsg) {
	var tick struct {
		Data []wsTrade `json:"data"`
	}
	if err := json.Unmarshal(msg.Tick, &tick); err != nil {
		log.Error("ws trade decode fail", zap.Error(err))
		return
	}
	chanKey := client.Prefix("trades")
	for _, t := range tick.Data {
		amount := float64(t.Amount) * banexg.SizeMul(market) // contract amounts count contracts
		if market.Spot {
			amount = float64(t.Amount)
		} else if t.Quantity > 0 && !market.Inverse { // inverse amounts count contracts
			amount = float64(t.Quantity)
		}
		id := string(t.TradeId)
		if id == "" {
			id = string(t.Id)
		}
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.Trade{
			ID: id, Symbol: market.Symbol, Side: t.Direction, Amount: amount, Price: float64(t.Price),
			Cost: banexg.FillCost(market, amount, float64(t.Price)), Timestamp: t.Ts,
		}, true)
	}
}

func (e *HTX) handleWsKline(client *banexg.WsClient, market *banexg.Market, period string, msg *wsMsg) {
	var k kline
	if err := json.Unmarshal(msg.Tick, &k); err != nil {
		log.Error("ws kline decode fail", zap.Error(err))
		return
	}
	tf := ""
	for name, p := range timeFrameMap {
		if p == period {
			tf = name
		}
	}
	line := &banexg.Kline{Time: k.Id * 1000, Open: float64(k.Open), High: float64(k.High), Low: float64(k.Low),
		Close: float64(k.Close), Volume: float64(k.Amount), Quote: float64(k.Vol), TradeNum: int64(k.Count)}
	if market.Linear {
		line.Quote = float64(k.Turn)
	} else if market.Inverse { // amount is the base coin volume, vol counts contracts
		line.Quote = banexg.FillCost(market, float64(k.Vol), 0)
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("candle"),
		&banexg.PairTFKline{Symbol: market.Symbol, TimeFrame: tf, Kline: *line}, true)
}
