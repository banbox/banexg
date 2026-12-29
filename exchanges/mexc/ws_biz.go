package mexc

import (
	"encoding/json"
	"slices"
	"strconv"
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

/*
MEXC streams.
Spot (wss://wbs-api.mexc.com/ws): requests are JSON, market data frames are protobuf (decoded in WsDecode),
at most 30 subscriptions per connection; private data uses a listenKey in the URL.
Contracts (wss://contract.mexc.com/edge): JSON both ways; private data needs a `login` request.
*/

const (
	wsPingEvery      = 15 * time.Second // spot closes idle connections after 60s, contracts after 60s without ping
	wsSpotMaxSubs    = 30
	wsSpotFreq       = "100ms" // aggregated depth/deal push interval (10ms or 100ms)
	wsDepthSnapLevel = 20      // default level count of the snapshot depth channel

	outBook      = "book"
	outTrades    = "trades"
	outCandle    = "candle"
	outMark      = "markPrice"
	outMyTrades  = "mytrades"
	outBalance   = "balance"
	outPositions = "positions"

	kindDeals   = "deals"   // public trades
	kindKline   = "kline"   // [id, interval]
	kindDepth   = "depth"   // incremental depth
	kindLimit   = "limit"   // snapshot depth [id, levels]
	kindMark    = "mark"    // contracts: fair (mark) price
	kindMyDeals = "myDeals" // spot private fills
	kindAccount = "account" // spot private balance changes
	kindLogin   = "login"   // contracts: private stream authentication
)

// futMethods maps subscription kinds to the contract request name suffix (sub.<name> / unsub.<name>).
var futMethods = map[string]string{kindDeals: "deal", kindKline: "kline", kindDepth: "depth", kindLimit: "depth.full", kindMark: "fair.price"}

// wsState holds the stream state of the adapter.
type wsState struct {
	books      map[string]*bookState // local order books by symbol
	bookLock   sync.Mutex
	listenKeys map[string]*listenKey // spot private stream keys by account
	keyLock    sync.Mutex
}

func newWsState() wsState {
	return wsState{books: map[string]*bookState{}, listenKeys: map[string]*listenKey{}}
}

type wsEnvelope struct {
	Channel string          `json:"channel"`
	Symbol  string          `json:"symbol"`
	Data    json.RawMessage `json:"data"`
	Ts      utils.Num       `json:"ts"`
	Msg     string          `json:"msg"` // spot request acknowledgements: {"id":0,"code":0,"msg":...}
}

// wsClient returns the connection group for a market type; a non empty accName selects the private stream.
func (e *MEXC) wsClient(marketType, accName string) (*banexg.WsClient, *errs.Error) {
	switch {
	case isFuturesType(marketType):
		// linear and inverse contracts share the connection; its market type is always linear
		return e.GetClient(e.GetHost(HostWsFut), banexg.MarketLinear, accName)
	case marketType != banexg.MarketSpot:
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "mexc websocket supports spot/linear/inverse, got: %s", marketType)
	case accName == "":
		return e.GetClient(e.GetHost(HostWsSpot), banexg.MarketSpot, "")
	}
	// the listen key is added to the url by WsRefreshURL on each dial
	return e.GetClient(e.GetHost(HostWsSpot), banexg.MarketSpot, accName)
}

// wsMarkets resolves symbols to markets of one stream class: spot, or contracts (linear and inverse together).
func (e *MEXC) wsMarkets(symbols []string) (string, []*banexg.Market, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return "", nil, err
	}
	if !banexg.SameGroup(markets, func(m *banexg.Market) bool { return m.Spot }) {
		return "", nil, errs.NewMsg(errs.CodeParamInvalid, "mexc ws: symbols of one call must be all spot or all contracts")
	}
	return markets[0].Type, markets, nil
}

// futMarket finds a contract by its id; linear ids (BTC_USDT) and inverse ids (BTC_USD) never collide.
func (e *MEXC) futMarket(id string) *banexg.Market {
	if m := e.MarketByID(id, banexg.MarketLinear); m != nil {
		return m
	}
	return e.MarketByID(id, banexg.MarketInverse)
}

func (e *MEXC) wsMarket(client *banexg.WsClient, id string) *banexg.Market {
	if client.MarketType == banexg.MarketSpot {
		return e.MarketByID(id, banexg.MarketSpot)
	}
	return e.futMarket(id)
}

// spotChannel builds the native channel of a subscription key.
func spotChannel(key string) string {
	kind, p := banexg.ParseWsKey(key)
	switch kind {
	case kindDeals:
		return "spot@public.aggre.deals.v3.api.pb@" + wsSpotFreq + "@" + p[0]
	case kindKline:
		return "spot@public.kline.v3.api.pb@" + p[0] + "@" + p[1]
	case kindDepth:
		return "spot@public.aggre.depth.v3.api.pb@" + wsSpotFreq + "@" + p[0]
	case kindLimit:
		return "spot@public.limit.depth.v3.api.pb@" + p[0] + "@" + p[1]
	case kindMyDeals:
		return "spot@private.deals.v3.api.pb"
	}
	return "spot@private." + kind + ".v3.api.pb"
}

// wsRequests builds the (un)subscribe messages of keys: one batch message for spot, one per key for contracts.
func (e *MEXC) wsRequests(client *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
	isSub := method == banexg.WsSubscribe
	if client.MarketType == banexg.MarketSpot {
		chans := make([]string, len(keys))
		for i, k := range keys {
			chans[i] = spotChannel(k)
		}
		method := "SUBSCRIPTION"
		if !isSub {
			method = "UNSUBSCRIPTION"
		}
		return []interface{}{map[string]interface{}{"method": method, "params": chans}}, nil
	}
	reqs := make([]interface{}, 0, len(keys))
	for _, key := range keys {
		kind, p := banexg.ParseWsKey(key)
		if kind == kindLogin {
			if isSub {
				req, err := e.loginRequest(client.AccName)
				if err != nil {
					return nil, err
				}
				reqs = append(reqs, req)
			}
			continue
		}
		param := map[string]interface{}{"symbol": p[0]}
		switch kind {
		case kindKline:
			param["interval"] = p[1]
		case kindLimit:
			param["limit"], _ = strconv.Atoi(p[1])
		}
		prefix := "sub."
		if !isSub {
			prefix = "unsub."
		}
		reqs = append(reqs, map[string]interface{}{"method": prefix + futMethods[kind], "param": param})
	}
	return reqs, nil
}

// loginRequest signs the contract private stream login: HMAC-SHA256(secret, apiKey + reqTime).
func (e *MEXC) loginRequest(accName string) (map[string]interface{}, *errs.Error) {
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return nil, err
	}
	ts := strconv.FormatInt(e.VenueMilliSeconds(), 10)
	sign, err := hmacHex(creds.Secret, creds.ApiKey+ts)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"method": kindLogin, "param": map[string]interface{}{
		"apiKey": creds.ApiKey, "reqTime": ts, "signature": sign}}, nil
}

// subscribe sends the keys that are not subscribed yet. The root client keeps each spot connection within its 30
// subscriptions: the keys go out in chunks of that size, over several connections when needed; if the connections
// are full the error comes back after the chunks sent before it, which stay subscribed.
func (e *MEXC) subscribe(client *banexg.WsClient, keys []string) *errs.Error {
	size := e.WsMaxSubs(client.MarketType)
	if size <= 0 {
		size = max(len(keys), 1)
	}
	for chunk := range slices.Chunk(keys, size) {
		if err := client.Subscribe(0, chunk, false); err != nil {
			return err
		}
	}
	return nil
}

// watchKeys subscribes keys on the client and returns the shared output channel named outName.
func watchKeys[T any](e *MEXC, client *banexg.WsClient, outName string, keys, refs []string, params map[string]interface{}, dump string) (chan T, *errs.Error) {
	chanKey := client.Prefix(outName)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan T { return make(chan T, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(chanKey, refs...)
	if err := e.subscribe(client, keys); err != nil {
		e.DelWsChanRefs(chanKey, refs...)
		return nil, err
	}
	e.DumpWS(dump, refs)
	return out, nil
}

// unwatchKeys unsubscribes the subscribed keys of the kinds whose payload matches and releases the refs.
func (e *MEXC) unwatchKeys(marketType, outName string, kinds, refs []string, match func(payload []string) bool) *errs.Error {
	client, err := e.wsClient(marketType, "")
	if err != nil {
		return err
	}
	byConn := map[int][]string{}
	for _, kind := range kinds {
		for id, keys := range banexg.MatchSubKeys(client, kind, match) {
			byConn[id] = append(byConn[id], keys...)
		}
	}
	return e.Unwatch(client, outName, banexg.FlatKeys(byConn), refs)
}

func idMatcher(markets []*banexg.Market) func(p []string) bool {
	ids := make([]string, len(markets))
	for i, m := range markets {
		ids[i] = m.ID
	}
	set := banexg.BuildSymbolSet(ids)
	return func(p []string) bool {
		_, ok := set[p[0]]
		return ok
	}
}

func (e *MEXC) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	class, markets, err := e.wsMarkets(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient(class, "")
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = banexg.WsKey(kindDeals, m.ID)
	}
	return watchKeys[*banexg.Trade](e, client, outTrades, keys, symbols, params, "WatchTrades")
}

func (e *MEXC) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	class, markets, err := e.wsMarkets(symbols)
	if err != nil {
		return err
	}
	return e.unwatchKeys(class, outTrades, []string{kindDeals}, symbols, idMatcher(markets))
}

// candleKeys builds the kline keys [id, interval] of jobs and the refs "symbol@timeframe".
func (e *MEXC) candleKeys(jobs [][2]string) (string, []string, []string, *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		symbols[i] = job[0]
	}
	class, markets, err := e.wsMarkets(symbols)
	if err != nil {
		return "", nil, nil, err
	}
	keys, refs := make([]string, len(jobs)), make([]string, len(jobs))
	for i, job := range jobs {
		iv, ok := futTimeFrames[job[1]] // spot and contracts share the interval names of the stream
		if !ok {
			return "", nil, nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "mexc ws does not support timeframe %s", job[1])
		}
		keys[i], refs[i] = banexg.WsKey(kindKline, markets[i].ID, iv), job[0]+"@"+job[1]
	}
	return class, keys, refs, nil
}

func (e *MEXC) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	class, keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient(class, "")
	if err != nil {
		return nil, err
	}
	return watchKeys[*banexg.PairTFKline](e, client, outCandle, keys, refs, params, "WatchOHLCVs")
}

func (e *MEXC) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	class, keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return err
	}
	set := banexg.BuildSymbolSet(keys)
	return e.unwatchKeys(class, outCandle, []string{kindKline}, refs, func(p []string) bool {
		_, ok := set[banexg.WsKey(kindKline, p...)]
		return ok
	})
}

// WatchMarkPrices streams the fair (mark) price of contracts.
func (e *MEXC) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	class, markets, err := e.wsMarkets(symbols)
	if err != nil {
		return nil, err
	}
	if class == banexg.MarketSpot {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "spot has no mark price")
	}
	client, err := e.wsClient(class, "")
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = banexg.WsKey(kindMark, m.ID)
	}
	return watchKeys[map[string]float64](e, client, outMark, keys, []string{outMark}, params, "WatchMarkPrices")
}

func (e *MEXC) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	class, markets, err := e.wsMarkets(symbols)
	if err != nil {
		return err
	}
	return e.unwatchKeys(class, outMark, []string{kindMark}, []string{outMark}, idMatcher(markets))
}

func makeHandleWsReCon(e *MEXC) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		keys := client.GetSubKeys(connID)
		e.resetBooks(client.MarketType == banexg.MarketSpot, keys)
		if len(keys) == 0 {
			return nil
		}
		return client.Subscribe(connID, keys, true)
	}
}

// makeCheckWsTimeout keeps listen keys alive.
func makeCheckWsTimeout(e *MEXC) func() {
	return func() {
		for e.WaitWsCheck(wsPingEvery) {
			e.keepListenKeys()
		}
	}
}

// makeWsDecode turns frames into messages: JSON text goes to OnWsMsg, spot protobuf frames are handled right away.
func makeWsDecode(e *MEXC) banexg.FuncWsDecode {
	return func(client *banexg.WsClient, raw []byte) (*banexg.WsMsg, *errs.Error) {
		if len(raw) == 0 {
			return nil, nil
		}
		if raw[0] != 0x0a { // protobuf frames start with the tag of field 1 (channel)
			return &banexg.WsMsg{Text: string(raw)}, nil
		}
		frame, err := decodeSpotFrame(raw)
		if err != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err)
		}
		e.handleSpotFrame(client, frame)
		return nil, nil
	}
}

func makeHandleWsMsg(e *MEXC) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsEnvelope
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Warn("mexc ws: unrecognized message", zap.String("text", item.Text))
			return
		}
		if client.MarketType == banexg.MarketSpot {
			if strings.Contains(msg.Msg, "Not Subscribed") || strings.Contains(msg.Msg, "listen key") {
				log.Error("mexc ws request failed", zap.String("url", client.LogURL), zap.String("msg", msg.Msg))
			}
			return
		}
		e.handleFutMsg(client, &msg)
	}
}

func (e *MEXC) stamp(client *banexg.WsClient, kind string, payload ...string) {
	client.SetSubsKeyStamp(banexg.WsKey(kind, payload...), bntp.UTCStamp())
}

// tfOfInterval maps a stream interval (Min1, Hour4, ...) back to the banexg timeframe.
func tfOfInterval(iv string) string {
	for tf, v := range futTimeFrames {
		if v == iv {
			return tf
		}
	}
	return iv
}

func (e *MEXC) handleSpotFrame(client *banexg.WsClient, f *spotFrame) {
	switch f.Body {
	case pbBodyAggreDeals:
		e.onSpotDeals(client, f)
	case pbBodyKline:
		e.onSpotKline(client, f)
	case pbBodyAggreDepth:
		e.onSpotDepth(client, f)
	case pbBodyLimitDepth:
		e.onSpotLimitDepth(client, f)
	case pbBodyMyDeal:
		e.onSpotMyDeal(client, f)
	case pbBodyAccount:
		e.onSpotAccount(client, f)
	}
}

func (e *MEXC) handleFutMsg(client *banexg.WsClient, msg *wsEnvelope) {
	var err *errs.Error
	switch msg.Channel {
	case "push.deal":
		err = e.onFutDeals(client, msg)
	case "push.kline":
		err = e.onFutKline(client, msg)
	case "push.depth":
		err = e.onFutDepth(client, msg)
	case "push.depth.full":
		err = e.onFutLimitDepth(client, msg)
	case "push.fair.price":
		err = e.onFutMark(client, msg)
	case "push.personal.order.deal":
		err = e.onFutMyDeal(client, msg)
	case "push.personal.asset":
		err = e.onFutAsset(client, msg)
	case "push.personal.position":
		err = e.onFutPosition(client, msg)
	case "rs.error":
		log.Error("mexc ws error", zap.String("url", client.LogURL), zap.ByteString("data", msg.Data))
	}
	if err != nil {
		log.Error("handle mexc ws msg fail", zap.String("channel", msg.Channel), zap.String("err", err.Short()))
	}
}

func (e *MEXC) onSpotDeals(client *banexg.WsClient, f *spotFrame) {
	m := e.MarketByID(f.Symbol, banexg.MarketSpot)
	if m == nil {
		return
	}
	e.stamp(client, kindDeals, f.Symbol)
	chanKey := client.Prefix(outTrades)
	for _, d := range f.Deals {
		price, qty := utils.StrToFloat(d.Price), utils.StrToFloat(d.Qty)
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.Trade{
			ID: d.ID, Symbol: m.Symbol, Side: sideOfType(d.TradeType), Amount: qty, Price: price, Cost: price * qty,
			Timestamp: d.Time,
		}, true)
	}
}

// sideOfType maps the spot tradeType (1 buy, 2 sell) to the order side.
func sideOfType(tradeType int64) string {
	if tradeType == pbTradeTypeBuy {
		return banexg.OdSideBuy
	}
	return banexg.OdSideSell
}

func (e *MEXC) onSpotKline(client *banexg.WsClient, f *spotFrame) {
	m, k := e.MarketByID(f.Symbol, banexg.MarketSpot), f.Kline
	if m == nil || k == nil {
		return
	}
	e.stamp(client, kindKline, f.Symbol, k.Interval)
	banexg.WriteOutChan(e.Exchange, client.Prefix(outCandle), &banexg.PairTFKline{
		Kline: banexg.Kline{Time: k.Start * 1000, Open: utils.StrToFloat(k.Open), High: utils.StrToFloat(k.High), Low: utils.StrToFloat(k.Low),
			Close: utils.StrToFloat(k.Close), Volume: utils.StrToFloat(k.Volume), Quote: utils.StrToFloat(k.Amt)},
		Symbol: m.Symbol, TimeFrame: tfOfInterval(k.Interval),
	}, true)
}

type wsFutDeal struct {
	P  utils.Num `json:"p"`
	V  utils.Num `json:"v"` // contracts
	T  int       `json:"T"` // 1 buy, 2 sell
	Ts utils.Num `json:"t"`
	I  utils.Str `json:"i"`
}

func (e *MEXC) onFutDeals(client *banexg.WsClient, msg *wsEnvelope) *errs.Error {
	m := e.futMarket(msg.Symbol)
	if m == nil {
		return nil
	}
	items, err := decodeOneOrMany[wsFutDeal](msg.Data)
	if err != nil {
		return err
	}
	e.stamp(client, kindDeals, msg.Symbol)
	chanKey := client.Prefix(outTrades)
	for _, d := range items {
		amount, cost := futAmountCost(m, float64(d.V), float64(d.P))
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.Trade{
			ID: string(d.I), Symbol: m.Symbol, Side: sideOfType(int64(d.T)), Amount: amount, Price: float64(d.P),
			Cost: cost, Timestamp: int64(d.Ts),
		}, true)
	}
	return nil
}

type wsFutKline struct {
	Interval string    `json:"interval"`
	T        utils.Num `json:"t"` // seconds
	O        utils.Num `json:"o"`
	C        utils.Num `json:"c"`
	H        utils.Num `json:"h"`
	L        utils.Num `json:"l"`
	Q        utils.Num `json:"q"` // volume in contracts
	A        utils.Num `json:"a"` // turnover (inverse: base coin volume)
}

func (e *MEXC) onFutKline(client *banexg.WsClient, msg *wsEnvelope) *errs.Error {
	m := e.futMarket(msg.Symbol)
	if m == nil {
		return nil
	}
	k, _, err := utils.DecodeItem[wsFutKline](msg.Data)
	if err != nil {
		return err
	}
	e.stamp(client, kindKline, msg.Symbol, k.Interval)
	volume, quote := futVolumes(m, float64(k.Q), float64(k.A))
	banexg.WriteOutChan(e.Exchange, client.Prefix(outCandle), &banexg.PairTFKline{
		Kline: banexg.Kline{Time: int64(k.T) * 1000, Open: float64(k.O), High: float64(k.H), Low: float64(k.L),
			Close: float64(k.C), Volume: volume, Quote: quote},
		Symbol: m.Symbol, TimeFrame: tfOfInterval(k.Interval),
	}, true)
	return nil
}

func (e *MEXC) onFutMark(client *banexg.WsClient, msg *wsEnvelope) *errs.Error {
	m := e.futMarket(msg.Symbol)
	if m == nil {
		return nil
	}
	d, _, err := utils.DecodeItem[struct {
		Price utils.Num `json:"price"`
	}](msg.Data)
	if err != nil {
		return err
	}
	e.stamp(client, kindMark, msg.Symbol)
	e.MarkPriceLock.Lock()
	if e.MarkPrices[m.Type] == nil {
		e.MarkPrices[m.Type] = map[string]float64{}
	}
	e.MarkPrices[m.Type][m.Symbol] = float64(d.Price)
	e.MarkPriceLock.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix(outMark), map[string]float64{m.Symbol: float64(d.Price)}, true)
	return nil
}

// decodeOneOrMany decodes a payload that is either one object or a list of them.
func decodeOneOrMany[T any](raw json.RawMessage) ([]T, *errs.Error) {
	var items []T
	if len(raw) > 0 && raw[0] == '[' {
		return items, utils.UnmarshalTo(raw, &items)
	}
	var one T
	err := utils.UnmarshalTo(raw, &one)
	return append(items, one), err
}
