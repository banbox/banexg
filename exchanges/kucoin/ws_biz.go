package kucoin

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

const (
	wsPingEvery  = 10 * time.Second // KuCoin asks for a ping every pingInterval (18s) and a pong within pingTimeout
	wsDefaultBk  = 5
	wsDeepBk     = 50
	wsMsgMessage = "message"
)

// wsEnvelope is every websocket frame: welcome/ack/pong/error control frames and "message" data frames.
type wsEnvelope struct {
	Id      string          `json:"id"`
	Type    string          `json:"type"`
	Topic   string          `json:"topic"`
	Subject string          `json:"subject"`
	Code    json.Number     `json:"code"`
	Data    json.RawMessage `json:"data"`
}

func wsKey(topic, arg string) string { return topic + wsKeySep + arg }

// subTopic is the topic string of a subscription key ("<topic>:<arg>", or the bare topic for all-symbol channels).
func subTopic(key string) string {
	topic, arg := splitKey(key)
	if arg == "" {
		return topic
	}
	return topic + wsKeySep + arg
}

func isPrivateTopic(topic string) bool {
	switch topic {
	case topicSpotOrders, topicSpotBalance, topicFutOrders, topicFutBalance, topicFutPosition:
		return true
	}
	return false
}

func isSpotMarketType(marketType string) bool { return marketType == banexg.MarketSpot }

// wsGroup is the websocket endpoint family of a market type: linear and inverse contracts share one.
func wsGroup(marketType string) string {
	if isSpotMarketType(marketType) {
		return banexg.MarketSpot
	}
	return banexg.MarketLinear
}

// stableWsURL is the placeholder url of an endpoint family: it only keys the ws client (WSClients key and
// subscription state stay stable across token refreshes); the real url is resolved by freshWsURL on every dial.
func stableWsURL(group string) string {
	if group == banexg.MarketSpot {
		return "wss://ws-api-spot.kucoin.com"
	}
	return "wss://ws-api-futures.kucoin.com"
}

// freshWsURL fetches a bullet token and returns endpoint+token for an endpoint family; called by the root
// package before every (re)connect since tokens expire after 24h. accName is empty for public streams.
func (e *KuCoin) freshWsURL(group, accName string) (string, error) {
	methods := [2]string{MethodSpotBullet, MethodSpotBulletPriv} // public, private
	if group != banexg.MarketSpot {
		methods = [2]string{MethodFutBullet, MethodFutBulletPriv}
	}
	method, args := methods[0], map[string]interface{}{}
	if accName != "" {
		method, args[banexg.ParamAccount] = methods[1], accName
	}
	data, _, err := banexg.RequestItem[Bullet](e.Exchange, "WsToken", method, args)
	if err != nil {
		return "", err
	}
	if len(data.InstanceServers) == 0 || data.Token == "" {
		return "", errs.NewMsg(errs.CodeInvalidResponse, "kucoin bullet response has no websocket server")
	}
	return data.InstanceServers[0].Endpoint + "?token=" + data.Token + "&connectId=" + strconv.FormatInt(time.Now().UnixNano(), 36), nil
}

func (e *KuCoin) getWsClient(marketType, accName string) (*banexg.WsClient, *errs.Error) {
	group := wsGroup(marketType)
	return e.GetClient(stableWsURL(group), group, accName)
}

// wsRequest builds the subscribe/unsubscribe message of a key.
func wsRequest(key, typ string) map[string]interface{} {
	topic, _ := splitKey(key)
	return map[string]interface{}{
		"id": strconv.FormatInt(time.Now().UnixNano(), 10), "type": typ, "topic": subTopic(key),
		"privateChannel": isPrivateTopic(topic), "response": true,
	}
}

// watch subscribes keys and returns the shared output channel named outName.
func watch[T any](e *KuCoin, marketType, accName, outName string, keys, refs []string, params map[string]interface{}, dumpName string) (chan T, *errs.Error) {
	client, err := e.getWsClient(marketType, accName)
	if err != nil {
		return nil, err
	}
	return banexg.Watch[T](e.Exchange, client, outName, dumpName, keys, refs, params)
}

// unwatch unsubscribes the subscribed keys among candidates and drops the channel refs.
func (e *KuCoin) unwatch(marketType, outName string, candidates, refs []string) *errs.Error {
	client, err := e.getWsClient(marketType, "")
	if err != nil {
		return err
	}
	return e.Unwatch(client, outName, candidates, refs)
}

// wsSymbols resolves symbols to markets of a single endpoint family (spot, or linear/inverse contracts).
func (e *KuCoin) wsSymbols(symbols []string) (string, []*banexg.Market, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return "", nil, err
	}
	if !banexg.SameGroup(markets, func(m *banexg.Market) string { return wsGroup(m.Type) }) {
		return "", nil, errs.NewMsg(errs.CodeParamInvalid, "kucoin ws: symbols of one call must be all spot or all contracts")
	}
	return markets[0].Type, markets, nil
}

func marketKeys(topic string, markets []*banexg.Market) []string {
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = wsKey(topic, m.ID)
	}
	return keys
}

func bookTopic(marketType string, deep bool) string {
	switch {
	case isSpotMarketType(marketType) && deep:
		return topicSpotBook50
	case isSpotMarketType(marketType):
		return topicSpotBook5
	case deep:
		return topicFutBook50
	}
	return topicFutBook5
}

func tradeTopic(marketType string) string {
	if isSpotMarketType(marketType) {
		return topicSpotTrade
	}
	return topicFutTrade
}

// WatchOrderBooks streams the depth-5 (limit <= 5) or depth-50 snapshot channels.
func (e *KuCoin) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, err
	}
	topic := bookTopic(marketType, limit > wsDefaultBk || limit <= 0)
	return watch[*banexg.OrderBook](e, marketType, "", "book", marketKeys(topic, markets), symbols, params, "WatchOrderBooks")
}

func (e *KuCoin) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return err
	}
	keys := append(marketKeys(bookTopic(marketType, false), markets), marketKeys(bookTopic(marketType, true), markets)...)
	return e.unwatch(marketType, "book", keys, symbols)
}

func (e *KuCoin) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, marketType, "", "trades", marketKeys(tradeTopic(marketType), markets), symbols, params, "WatchTrades")
}

func (e *KuCoin) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(marketType, "trades", marketKeys(tradeTopic(marketType), markets), symbols)
}

// candleKeys builds candle keys "<topic>:<id>_<type>" for [symbol, timeframe] jobs.
func (e *KuCoin) candleKeys(jobs [][2]string) (string, []string, []string, *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		symbols[i] = job[0]
	}
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return "", nil, nil, err
	}
	topic, tfs := topicSpotCandle, spotTFMap
	if !isSpotMarketType(marketType) {
		topic = topicFutCandle
		tfs = futWsTFMap
	}
	keys, refs := make([]string, len(jobs)), make([]string, len(jobs))
	for i, job := range jobs {
		tf, ok := tfs[job[1]]
		if !ok {
			return "", nil, nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "kucoin ws does not support timeframe %s", job[1])
		}
		keys[i] = wsKey(topic, markets[i].ID+"_"+tf)
		refs[i] = job[0] + "@" + job[1]
	}
	return marketType, keys, refs, nil
}

func (e *KuCoin) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	marketType, keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, marketType, "", "candle", keys, refs, params, "WatchOHLCVs")
}

func (e *KuCoin) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	marketType, keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return err
	}
	return e.unwatch(marketType, "candle", keys, refs)
}

// WatchMarkPrices streams mark prices from the contract instrument channel.
func (e *KuCoin) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, err
	}
	if isSpotMarketType(marketType) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "spot has no mark price")
	}
	return watch[map[string]float64](e, marketType, "", "markPrice", marketKeys(topicFutInstr, markets), []string{"markPrice"}, params, "WatchMarkPrices")
}

func (e *KuCoin) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(marketType, "markPrice", marketKeys(topicFutInstr, markets), []string{"markPrice"})
}

// WatchMyTrades streams fills ("match" events) and cancels of the order channel of the market type
// (spot, or all contracts when params market is linear/inverse).
func (e *KuCoin) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args, marketType, accName, err := e.PrivateArgs(params)
	if err != nil {
		return nil, err
	}
	topic := topicSpotOrders
	if !isSpotMarketType(marketType) {
		topic = topicFutOrders
	}
	return watch[*banexg.MyTrade](e, marketType, accName, "mytrades", []string{wsKey(topic, "")}, []string{"account"}, args, "WatchMyTrades")
}

// WatchBalance streams balances: every account push triggers a REST refresh of the market type's balance.
func (e *KuCoin) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	args, marketType, accName, err := e.PrivateArgs(params)
	if err != nil {
		return nil, err
	}
	topic := topicSpotBalance
	if !isSpotMarketType(marketType) {
		topic = topicFutBalance
	}
	out, err := watch[*banexg.Balances](e, marketType, accName, "balance", []string{wsKey(topic, "")}, []string{"account"}, args, "WatchBalance")
	if err != nil {
		return nil, err
	}
	if bal, err := e.FetchBalance(banexg.AccParams(args, banexg.ParamMarket, marketType)); err == nil && bal != nil {
		e.storeBalance(accName, marketType, bal)
		select {
		case out <- bal:
		default:
		}
	}
	return out, nil
}

func (e *KuCoin) storeBalance(accName, marketType string, bal *banexg.Balances) {
	if acc, err := e.GetAccount(accName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[marketType] = bal
		acc.LockBalance.Unlock()
	}
}

func (e *KuCoin) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	args, marketType, accName, err := e.PrivateArgs(params)
	if err != nil {
		return nil, err
	}
	if isSpotMarketType(marketType) {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "positions require a futures market type")
	}
	out, err := watch[[]*banexg.Position](e, marketType, accName, "positions", []string{wsKey(topicFutPosition, "")}, []string{"account"}, args, "WatchPositions")
	if err != nil {
		return nil, err
	}
	if positions, err := e.FetchPositions(nil, banexg.AccParams(args, banexg.ParamMarket, marketType)); err == nil && len(positions) > 0 {
		e.mergePositions(accName, marketType, positions)
		select {
		case out <- positions:
		default:
		}
	}
	return out, nil
}

func makeHandleWsMsg(e *KuCoin) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsEnvelope
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		switch msg.Type {
		case wsMsgMessage:
		case "error":
			log.Error("ws error", zap.String("code", msg.Code.String()), zap.ByteString("data", msg.Data))
			return
		default:
			return // welcome, ack, pong
		}
		topic, arg := splitKey(msg.Topic)
		var err *errs.Error
		switch topic {
		case topicSpotBook5, topicSpotBook50, topicFutBook5, topicFutBook50:
			err = e.handleWsBook(client, topic, arg, msg.Data)
		case topicSpotTrade, topicFutTrade:
			err = e.handleWsTrade(client, topic, msg.Data)
		case topicSpotCandle, topicFutCandle:
			err = e.handleWsCandle(client, topic, arg, msg.Data)
		case topicFutInstr:
			err = e.handleWsInstrument(client, arg, msg.Subject, msg.Data)
		case topicSpotOrders, topicFutOrders:
			err = e.handleWsOrder(client, topic, msg.Data)
		case topicSpotBalance, topicFutBalance:
			e.handleWsBalance(client, topic, msg.Data)
		case topicFutPosition:
			err = e.handleWsPosition(client, msg.Subject, msg.Data)
		default:
			log.Debug("unhandled ws topic", zap.String("topic", msg.Topic))
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("topic", msg.Topic), zap.String("err", err.Short()))
		}
	}
}

func (e *KuCoin) stamp(client *banexg.WsClient, topic, arg string) {
	client.SetSubsKeyStamp(wsKey(topic, arg), bntp.UTCStamp())
}

// wsMarket resolves a websocket id by the topic family.
func (e *KuCoin) wsMarket(id string, spot bool) *banexg.Market {
	if spot {
		return e.MarketByID(id, banexg.MarketSpot)
	}
	return e.futMarket(id)
}

func isSpotTopic(topic string) bool {
	return strings.HasPrefix(topic, "/spotMarket") || strings.HasPrefix(topic, "/market") || strings.HasPrefix(topic, "/account")
}

func (e *KuCoin) handleWsBook(client *banexg.WsClient, topic, id string, raw json.RawMessage) *errs.Error {
	market := e.wsMarket(id, isSpotTopic(topic))
	if market == nil {
		return nil
	}
	b, _, err := utils.DecodeItem[Book](raw)
	if err != nil {
		return err
	}
	book := parseBook(market, b, len(b.Bids))
	e.stamp(client, topic, id)
	e.OdBookLock.Lock()
	e.OrderBooks[book.Symbol] = book
	e.OdBookLock.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), book, true)
	return nil
}

type wsTrade struct {
	Symbol  string    `json:"symbol"`
	Side    string    `json:"side"`
	Price   utils.Num `json:"price"`
	Size    utils.Num `json:"size"`
	TradeId string    `json:"tradeId"`
	Time    utils.Num `json:"time"` // spot, ns
	Ts      utils.Num `json:"ts"`   // futures, ns
}

func (e *KuCoin) handleWsTrade(client *banexg.WsClient, topic string, raw json.RawMessage) *errs.Error {
	t, _, err := utils.DecodeItem[wsTrade](raw)
	if err != nil {
		return err
	}
	market := e.wsMarket(t.Symbol, isSpotTopic(topic))
	if market == nil {
		return nil
	}
	amount := float64(t.Size) * banexg.SizeMul(market)
	cost := banexg.FillCost(market, amount, float64(t.Price))
	ts := nsToMs(t.Time)
	if ts == 0 {
		ts = nsToMs(t.Ts)
	}
	e.stamp(client, topic, t.Symbol)
	banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{
		ID: t.TradeId, Symbol: market.Symbol, Side: t.Side, Amount: amount, Price: float64(t.Price), Cost: cost, Timestamp: ts,
	}, true)
	return nil
}

func (e *KuCoin) handleWsCandle(client *banexg.WsClient, topic, arg string, raw json.RawMessage) *errs.Error {
	var data struct {
		Candles []string `json:"candles"`
	}
	if err := utils.UnmarshalTo(raw, &data); err != nil || len(data.Candles) < 7 {
		return err
	}
	spot := isSpotTopic(topic)
	id, tfName, _ := strings.Cut(arg, "_") // the topic arg is "<id>_<type>"
	market := e.wsMarket(id, spot)
	if market == nil {
		return nil
	}
	tfs := spotTFMap
	if !spot {
		tfs = futWsTFMap
	}
	tf := tfName
	for k, v := range tfs {
		if v == tfName {
			tf = k
		}
	}
	c := data.Candles
	ts := int64(utils.StrToFloat(c[0]))
	if ts < 1e11 { // seconds
		ts *= 1000
	}
	kline := banexg.Kline{Time: ts, Open: utils.StrToFloat(c[1]), Close: utils.StrToFloat(c[2]), High: utils.StrToFloat(c[3]), Low: utils.StrToFloat(c[4]),
		Volume: utils.StrToFloat(c[5]), Quote: utils.StrToFloat(c[6])}
	if !spot { // futures pushes carry the turnover at [5] and the volume in lots at [6] (observed live)
		kline.Volume, kline.Quote = utils.StrToFloat(c[6])*banexg.SizeMul(market), utils.StrToFloat(c[5])
	}
	e.stamp(client, topic, arg)
	banexg.WriteOutChan(e.Exchange, client.Prefix("candle"), &banexg.PairTFKline{Kline: kline, Symbol: market.Symbol, TimeFrame: tf}, true)
	return nil
}

func (e *KuCoin) handleWsInstrument(client *banexg.WsClient, id, subject string, raw json.RawMessage) *errs.Error {
	if subject != "mark.index.price" {
		return nil
	}
	var data struct {
		MarkPrice utils.Num `json:"markPrice"`
	}
	if err := utils.UnmarshalTo(raw, &data); err != nil {
		return err
	}
	market := e.futMarket(id)
	if market == nil || data.MarkPrice == 0 {
		return nil
	}
	e.MarkPriceLock.Lock()
	if e.MarkPrices[market.Type] == nil {
		e.MarkPrices[market.Type] = map[string]float64{}
	}
	e.MarkPrices[market.Type][market.Symbol] = float64(data.MarkPrice)
	e.MarkPriceLock.Unlock()
	e.stamp(client, topicFutInstr, id)
	banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), map[string]float64{market.Symbol: float64(data.MarkPrice)}, true)
	return nil
}

// wsOrder is an order push of the spot V2 / futures trade order channels. Futures sizes are lots.
type wsOrder struct {
	Symbol       string    `json:"symbol"`
	OrderType    string    `json:"orderType"`
	Side         string    `json:"side"`
	OrderId      string    `json:"orderId"`
	ClientOid    string    `json:"clientOid"`
	Type         string    `json:"type"` // open, match, update, filled, canceled
	Size         utils.Num `json:"size"`
	OriginSize   utils.Num `json:"originSize"`
	FilledSize   utils.Num `json:"filledSize"`
	RemainSize   utils.Num `json:"remainSize"`
	CanceledSize utils.Num `json:"canceledSize"`
	Price        utils.Num `json:"price"`
	MatchPrice   utils.Num `json:"matchPrice"`
	MatchSize    utils.Num `json:"matchSize"`
	TradeId      string    `json:"tradeId"`
	Liquidity    string    `json:"liquidity"`
	Ts           utils.Num `json:"ts"` // ns
}

func (e *KuCoin) handleWsOrder(client *banexg.WsClient, topic string, raw json.RawMessage) *errs.Error {
	o, info, err := utils.DecodeItem[wsOrder](raw)
	if err != nil {
		return err
	}
	market := e.wsMarket(o.Symbol, isSpotTopic(topic))
	if market == nil {
		return nil
	}
	if trade := wsOrderToMyTrade(o, info, market); trade != nil {
		banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), trade, true)
	}
	return nil
}

// wsOrderToMyTrade turns "match" pushes into fills and "canceled" pushes into a terminal state record;
// other push types (open, update, filled) carry no new execution and yield nil.
func wsOrderToMyTrade(o *wsOrder, info *banexg.Info, market *banexg.Market) *banexg.MyTrade {
	mul := banexg.SizeMul(market)
	total := float64(o.OriginSize)
	if total == 0 {
		total = float64(o.Size)
	}
	total *= mul
	filled := float64(o.FilledSize) * mul
	trade := banexg.Trade{Symbol: market.Symbol, Side: o.Side, Type: o.OrderType, Order: o.OrderId, Timestamp: nsToMs(o.Ts), Info: info}
	res := &banexg.MyTrade{Trade: trade, Filled: filled, ClientID: o.ClientOid, PosSide: posSideOf(market), Info: info}
	switch o.Type {
	case "match":
		res.Amount, res.Price = float64(o.MatchSize)*mul, float64(o.MatchPrice)
		res.Cost = banexg.FillCost(market, res.Amount, res.Price)
		res.ID, res.Maker = o.TradeId, o.Liquidity == "maker"
		res.State = banexg.OdStatusPartFilled
		if o.RemainSize == 0 {
			res.State = banexg.OdStatusFilled
		}
		res.Average = res.Price
	case "canceled":
		res.Amount, res.Price = total, float64(o.Price)
		res.ID, res.State = o.OrderId+":canceled", banexg.OdStatusCanceled
	default:
		return nil
	}
	return res
}

// handleWsBalance refreshes the market type's balance over REST (pushes carry one currency of one sub account type).
func (e *KuCoin) handleWsBalance(client *banexg.WsClient, topic string, raw json.RawMessage) {
	marketType := banexg.MarketSpot
	if topic == topicFutBalance {
		marketType = banexg.MarketLinear
	}
	var data struct {
		Currency string `json:"currency"`
	}
	_ = json.Unmarshal(raw, &data)
	go func() {
		args := map[string]interface{}{banexg.ParamAccount: client.AccName, banexg.ParamMarket: marketType}
		if marketType != banexg.MarketSpot && data.Currency != "" {
			args[banexg.ParamCurrency] = data.Currency
		}
		bal, err := e.FetchBalance(args)
		if err != nil {
			return
		}
		e.storeBalance(client.AccName, marketType, bal)
		banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), bal, true)
	}()
}

func (e *KuCoin) handleWsPosition(client *banexg.WsClient, subject string, raw json.RawMessage) *errs.Error {
	if subject != "position.change" {
		return nil // position.settlement reports funding settlement only
	}
	p, info, err := utils.DecodeItem[FutPosition](raw)
	if err != nil {
		return err
	}
	market := e.futMarket(p.Symbol)
	if market == nil {
		return nil
	}
	positions := []*banexg.Position{parsePosition(p, info, market)}
	e.mergePositions(client.AccName, market.Type, positions)
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), positions, true)
	return nil
}

// mergePositions applies pushed positions to the account cache (closed ones are removed).
func (e *KuCoin) mergePositions(accName, marketType string, positions []*banexg.Position) {
	if acc, err := e.GetAccount(accName); err == nil {
		acc.MergePositions(marketType, nil, positions)
	}
}
