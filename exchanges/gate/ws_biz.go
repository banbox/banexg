package gate

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

const (
	defBookLevel = 20
	wsSpotBookIv = "100ms"
	wsFutBookIv  = "0" // snapshot on every change
)

type wsEnvelope struct {
	Channel string          `json:"channel"`
	Event   string          `json:"event"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func wsPrefix(marketType string) string {
	if marketType == banexg.MarketSpot {
		return "spot."
	}
	return "futures."
}

func isPrivateChan(channel string) bool {
	switch channel[strings.IndexByte(channel, '.')+1:] {
	case WsChanOrders, WsChanBalances, WsChanPositions, "usertrades":
		return true
	}
	return false
}

func (e *Gate) getWsClient(marketType, accName string) (*banexg.WsClient, *errs.Error) {
	hostKey := HostWsSpot
	switch marketType {
	case banexg.MarketLinear:
		hostKey = HostWsLinear
	case banexg.MarketInverse:
		hostKey = HostWsInverse
	case banexg.MarketSpot:
	default:
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "gate websocket supports spot/linear/inverse, got: %s", marketType)
	}
	return e.GetClient(e.GetHost(hostKey), marketType, accName)
}

// wsRequest builds the subscribe/unsubscribe message of a key; private channels carry a signed auth block.
func (e *Gate) wsRequest(client *banexg.WsClient, key, event string) (map[string]interface{}, *errs.Error) {
	channel, payload := banexg.ParseWsKey(key)
	if strings.HasSuffix(channel, WsChanOrderBook) && len(payload) == 1 {
		level, iv := defBookLevel, wsSpotBookIv
		if client.MarketType != banexg.MarketSpot {
			iv = wsFutBookIv
		}
		limits, lock := client.LockOdBookLimits()
		if v := limits[payload[0]]; v > 0 {
			level = v
		}
		lock.Unlock()
		payload = []string{payload[0], strconv.Itoa(level), iv}
	}
	now := e.MilliSeconds() / 1000
	if isPrivateChan(channel) {
		now = e.VenueMilliSeconds() / 1000 // signed below
	}
	req := map[string]interface{}{"time": now, "channel": channel, "event": event, "payload": payload}
	if isPrivateChan(channel) {
		_, creds, err := e.GetAccountCreds(client.AccName)
		if err != nil {
			return nil, err
		}
		sign, err := wsSignature(creds.Secret, channel, event, now)
		if err != nil {
			return nil, err
		}
		req["auth"] = map[string]interface{}{"method": "api_key", "KEY": creds.ApiKey, "SIGN": sign}
	}
	return req, nil
}

// watch subscribes keys on the client of the market type and returns the shared output channel.
func watch[T any](e *Gate, marketType, accName, outName string, keys, refs []string, params map[string]interface{}, dumpName string) (chan T, *errs.Error) {
	client, err := e.getWsClient(marketType, accName)
	if err != nil {
		return nil, err
	}
	return banexg.Watch[T](e.Exchange, client, outName, dumpName, keys, refs, params)
}

// unwatch unsubscribes the keys of channel whose first payload item (the id) is in ids.
func (e *Gate) unwatch(marketType, channel, outName string, ids []string) *errs.Error {
	client, err := e.getWsClient(marketType, "")
	if err != nil {
		return err
	}
	return e.Unwatch(client, outName, banexg.FlatKeys(banexg.MatchSubIds(client, wsPrefix(marketType)+channel, ids)), ids)
}

// wsSymbols resolves symbols to markets of a single market type (one ws connection group per call).
func (e *Gate) wsSymbols(symbols []string) (string, []*banexg.Market, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return "", nil, err
	}
	if !banexg.SameGroup(markets, func(m *banexg.Market) string { return m.Type }) {
		return "", nil, errs.NewMsg(errs.CodeParamInvalid, "gate ws: symbols of one call must share a market type (spot/linear/inverse)")
	}
	return markets[0].Type, markets, nil
}

func marketIDs(markets []*banexg.Market) []string {
	ids := make([]string, len(markets))
	for i, m := range markets {
		ids[i] = m.ID
	}
	return ids
}

func marketKeys(marketType, channel string, markets []*banexg.Market) []string {
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = banexg.WsKey(wsPrefix(marketType)+channel, m.ID)
	}
	return keys
}

// bookLevel picks the smallest depth level Gate offers that covers limit.
func bookLevel(marketType string, limit int) int {
	levels := futBookLevels
	if marketType == banexg.MarketSpot {
		levels = spotBookLevels
	}
	if limit <= 0 {
		return defBookLevel
	}
	for _, l := range levels {
		if l >= limit {
			return l
		}
	}
	return levels[len(levels)-1]
}

func (e *Gate) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(marketType, "")
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, m := range markets {
		limits[m.ID] = bookLevel(marketType, limit)
	}
	lock.Unlock()
	return watch[*banexg.OrderBook](e, marketType, "", "book", marketKeys(marketType, WsChanOrderBook, markets), symbols, params, "WatchOrderBooks")
}

func (e *Gate) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(marketType, WsChanOrderBook, "book", marketIDs(markets))
}

func (e *Gate) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, marketType, "", "trades", marketKeys(marketType, WsChanTrades, markets), symbols, params, "WatchTrades")
}

func (e *Gate) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(marketType, WsChanTrades, "trades", marketIDs(markets))
}

// candleKeys builds candlestick keys; the payload is [timeframe, id].
func (e *Gate) candleKeys(jobs [][2]string) (string, []string, []string, *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		symbols[i] = job[0]
	}
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return "", nil, nil, err
	}
	keys, refs := make([]string, len(jobs)), make([]string, len(jobs))
	for i, job := range jobs {
		tf, err := e.TimeFrame(job[1])
		if err != nil {
			return "", nil, nil, err
		}
		keys[i] = banexg.WsKey(wsPrefix(marketType)+WsChanCandles, tf, markets[i].ID)
		refs[i] = job[0] + "@" + job[1]
	}
	return marketType, keys, refs, nil
}

func (e *Gate) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	marketType, keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, marketType, "", "candle", keys, refs, params, "WatchOHLCVs")
}

func (e *Gate) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	marketType, keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return err
	}
	client, err := e.getWsClient(marketType, "")
	if err != nil {
		return err
	}
	return e.Unwatch(client, "candle", keys, refs)
}

// WatchMarkPrices streams mark prices from the futures.tickers channel (contracts only).
func (e *Gate) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		return nil, errs.NewMsg(errs.CodeNotSupport, "spot has no mark price")
	}
	return watch[map[string]float64](e, marketType, "", "markPrice", marketKeys(marketType, WsChanTickers, markets), []string{"markPrice"}, params, "WatchMarkPrices")
}

func (e *Gate) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	marketType, markets, err := e.wsSymbols(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(marketType, WsChanTickers, "markPrice", marketIDs(markets))
}

// accInfo returns (and caches) the account detail of an account name.
func (e *Gate) accInfo(accName string) (*accInfo, *errs.Error) {
	e.accInfoLock.Lock()
	info, ok := e.accInfos[accName]
	e.accInfoLock.Unlock()
	if ok {
		return info, nil
	}
	detail, _, err := banexg.RequestItem[struct {
		UserId utils.Num `json:"user_id"`
		Key    struct {
			Mode utils.Num `json:"mode"`
		} `json:"key"`
	}](e.Exchange, "AccountDetail", MethodAccountGetDetail, map[string]interface{}{banexg.ParamAccount: accName})
	if err != nil {
		return nil, err
	}
	info = &accInfo{UserId: int64(detail.UserId), Unified: detail.Key.Mode == unifiedKeyMode}
	e.accInfoLock.Lock()
	e.accInfos[accName] = info
	e.accInfoLock.Unlock()
	return info, nil
}

// userID returns the Gate user id required in futures private channel payloads.
func (e *Gate) userID(accName string) (int64, *errs.Error) {
	info, err := e.accInfo(accName)
	if err != nil {
		return 0, err
	}
	return info.UserId, nil
}

// privateKey builds a private channel key; futures channels lead with the user id.
func (e *Gate) privateKey(marketType, accName, channel string, payload ...string) (string, *errs.Error) {
	if marketType != banexg.MarketSpot {
		uid, err := e.userID(accName)
		if err != nil {
			return "", err
		}
		payload = append([]string{strconv.FormatInt(uid, 10)}, payload...)
	}
	return banexg.WsKey(wsPrefix(marketType)+channel, payload...), nil
}

// WatchMyTrades streams order fills (and terminal order states) derived from the orders channel:
// each push yields one MyTrade for the newly filled quantity, or the final state of an order without new fills.
func (e *Gate) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	symbol := utils.PopMapVal(args, banexg.ParamSymbol, "")
	var symbols []string
	payload := wsAll
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		payload, symbols = m.ID, []string{symbol}
	}
	args, marketType, accName, err := e.PrivateArgs(args, symbols...)
	if err != nil {
		return nil, err
	}
	key, err := e.privateKey(marketType, accName, WsChanOrders, payload)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.MyTrade](e, marketType, accName, "mytrades", []string{key}, []string{"account"}, args, "WatchMyTrades")
}

func (e *Gate) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	args, marketType, accName, err := e.PrivateArgs(params)
	if err != nil {
		return nil, err
	}
	key, err := e.privateKey(marketType, accName, WsChanBalances)
	if err != nil {
		return nil, err
	}
	out, err := watch[*banexg.Balances](e, marketType, accName, "balance", []string{key}, []string{"account"}, args, "WatchBalance")
	if err != nil {
		return nil, err
	}
	if bal, err := e.FetchBalance(args); err == nil && bal != nil {
		e.storeBalance(accName, marketType, bal)
		select {
		case out <- bal:
		default:
		}
	}
	return out, nil
}

func (e *Gate) storeBalance(accName, marketType string, bal *banexg.Balances) {
	if acc, err := e.GetAccount(accName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[marketType] = bal
		acc.LockBalance.Unlock()
	}
}

func (e *Gate) watchPositions(params map[string]interface{}, outName, dumpName string) (map[string]interface{}, string, string, *banexg.WsClient, *errs.Error) {
	args, marketType, accName, err := e.PrivateArgs(params)
	if err != nil {
		return nil, "", "", nil, err
	}
	if marketType == banexg.MarketSpot {
		return nil, "", "", nil, errs.NewMsg(errs.CodeUnsupportMarket, "positions require a futures market type")
	}
	key, err := e.privateKey(marketType, accName, WsChanPositions, wsAll)
	if err != nil {
		return nil, "", "", nil, err
	}
	client, err := e.getWsClient(marketType, accName)
	if err != nil {
		return nil, "", "", nil, err
	}
	if err = client.Subscribe(0, []string{key}, false); err != nil {
		return nil, "", "", nil, err
	}
	e.AddWsChanRefs(client.Prefix(outName), "account")
	e.DumpWS(dumpName, nil)
	return args, marketType, accName, client, nil
}

func (e *Gate) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	args, marketType, accName, client, err := e.watchPositions(params, "positions", "WatchPositions")
	if err != nil {
		return nil, err
	}
	out := banexg.GetWsOutChan(e.Exchange, client.Prefix("positions"), func(n int) chan []*banexg.Position { return make(chan []*banexg.Position, n) }, args)
	if positions, err := e.FetchPositions(nil, args); err == nil && len(positions) > 0 {
		e.mergePositions(accName, marketType, positions)
		select {
		case out <- positions:
		default:
		}
	}
	return out, nil
}

func (e *Gate) WatchAccountConfig(params map[string]interface{}) (chan *banexg.AccountConfig, *errs.Error) {
	args, _, _, client, err := e.watchPositions(params, "accConfig", "WatchAccountConfig")
	if err != nil {
		return nil, err
	}
	return banexg.GetWsOutChan(e.Exchange, client.Prefix("accConfig"), func(n int) chan *banexg.AccountConfig { return make(chan *banexg.AccountConfig, n) }, args), nil
}

func makeHandleWsMsg(e *Gate) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsEnvelope
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		if msg.Error != nil {
			log.Error("ws error", zap.String("channel", msg.Channel), zap.Int("code", msg.Error.Code), zap.String("msg", msg.Error.Message))
			return
		}
		if msg.Event != wsEventUpdate && msg.Event != wsEventAll {
			return // subscribe/unsubscribe acks and pongs
		}
		name := msg.Channel[strings.IndexByte(msg.Channel, '.')+1:]
		var err *errs.Error
		switch name {
		case WsChanTrades:
			err = e.handleWsTrades(client, msg.Result)
		case WsChanOrderBook:
			err = e.handleWsOrderBook(client, msg)
		case WsChanCandles:
			err = e.handleWsCandles(client, msg.Result)
		case WsChanTickers:
			err = e.handleWsTickers(client, msg.Result)
		case WsChanOrders:
			err = e.handleWsOrders(client, msg.Result)
		case WsChanBalances:
			err = e.handleWsBalances(client, msg.Result)
		case WsChanPositions:
			err = e.handleWsPositions(client, msg.Result)
		default:
			log.Debug("unhandled ws channel", zap.String("channel", msg.Channel))
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("channel", msg.Channel), zap.String("err", err.Short()))
		}
	}
}

// decodeOneOrMany decodes a ws result that is either one object (spot) or a list (futures).
func decodeOneOrMany[T any](raw json.RawMessage) ([]T, *errs.Error) {
	var items []T
	if len(raw) > 0 && raw[0] == '[' {
		return items, utils.UnmarshalTo(raw, &items)
	}
	var one T
	err := utils.UnmarshalTo(raw, &one)
	return append(items, one), err
}

func (e *Gate) stamp(client *banexg.WsClient, key string) {
	client.SetSubsKeyStamp(key, bntp.UTCStamp())
}

type wsTrade struct {
	Id           json.Number `json:"id"`
	CreateTimeMs utils.Num   `json:"create_time_ms"`
	Side         string      `json:"side"`
	CurrencyPair string      `json:"currency_pair"`
	Contract     string      `json:"contract"`
	Amount       utils.Num   `json:"amount"`
	Size         utils.Num   `json:"size"`
	Price        utils.Num   `json:"price"`
}

func (e *Gate) handleWsTrades(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, err := decodeOneOrMany[wsTrade](raw)
	if err != nil {
		return err
	}
	chanKey := client.Prefix("trades")
	for _, t := range items {
		id := t.CurrencyPair + t.Contract
		market := e.MarketByID(id, client.MarketType)
		symbol, amount, side := id, float64(t.Amount), t.Side
		if market != nil {
			symbol = market.Symbol
		}
		if client.MarketType != banexg.MarketSpot { // futures size is signed contracts
			amount, side = math.Abs(float64(t.Size))*banexg.SizeMul(market), banexg.OdSideBuy
			if t.Size < 0 {
				side = banexg.OdSideSell
			}
		}
		e.stamp(client, banexg.WsKey(wsPrefix(client.MarketType)+WsChanTrades, id))
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.Trade{
			ID: t.Id.String(), Symbol: symbol, Side: side, Amount: amount, Price: float64(t.Price),
			Cost: banexg.FillCost(market, amount, float64(t.Price)), Timestamp: int64(t.CreateTimeMs),
		}, true)
	}
	return nil
}

func (e *Gate) handleWsOrderBook(client *banexg.WsClient, msg wsEnvelope) *errs.Error {
	var book *banexg.OrderBook
	if client.MarketType == banexg.MarketSpot {
		b, _, err := utils.DecodeItem[SpotBook](msg.Result)
		if err != nil {
			return err
		}
		market := e.MarketByID(b.S, client.MarketType)
		if market == nil {
			return nil
		}
		book = parseSpotBook(market, b, len(b.Bids))
		book.Nonce = int64(b.Id)
		e.stamp(client, banexg.WsKey(msg.Channel, b.S))
	} else {
		if msg.Event != wsEventAll { // only snapshot pushes are subscribed
			return nil
		}
		b, _, err := utils.DecodeItem[FutBook](msg.Result)
		if err != nil {
			return err
		}
		market := e.MarketByID(b.Contract, client.MarketType)
		if market == nil {
			return nil
		}
		book = parseFutBook(market, b, len(b.Bids))
		e.stamp(client, banexg.WsKey(msg.Channel, b.Contract))
	}
	e.OdBookLock.Lock()
	e.OrderBooks[book.Symbol] = book
	e.OdBookLock.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), book, true)
	return nil
}

func (e *Gate) handleWsCandles(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, err := decodeOneOrMany[FutCandle](raw)
	if err != nil {
		return err
	}
	chanKey := client.Prefix("candle")
	for i := range items {
		c := &items[i]
		gateTf, id, _ := strings.Cut(c.N, "_")
		market := e.MarketByID(id, client.MarketType)
		if market == nil {
			continue
		}
		kline := futCandleToKline(c, market)
		if market.Spot { // spot pushes: v is quote volume, a base volume
			kline.Volume, kline.Quote = float64(c.A), float64(c.V)
		}
		tf := gateTf
		for k, v := range timeFrameMap {
			if v == gateTf {
				tf = k
			}
		}
		e.stamp(client, banexg.WsKey(wsPrefix(client.MarketType)+WsChanCandles, gateTf, id))
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.PairTFKline{Kline: *kline, Symbol: market.Symbol, TimeFrame: tf}, true)
	}
	return nil
}

func (e *Gate) handleWsTickers(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, err := decodeOneOrMany[Ticker](raw)
	if err != nil {
		return err
	}
	prices := map[string]float64{}
	e.MarkPriceLock.Lock()
	for _, t := range items {
		if t.MarkPrice == 0 {
			continue
		}
		symbol := e.SymbolByID(t.Contract, client.MarketType)
		if e.MarkPrices[client.MarketType] == nil {
			e.MarkPrices[client.MarketType] = map[string]float64{}
		}
		e.MarkPrices[client.MarketType][symbol] = float64(t.MarkPrice)
		prices[symbol] = float64(t.MarkPrice)
		e.stamp(client, banexg.WsKey(wsPrefix(client.MarketType)+WsChanTickers, t.Contract))
	}
	e.MarkPriceLock.Unlock()
	if len(prices) > 0 {
		banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), prices, true)
	}
	return nil
}

func (e *Gate) handleWsOrders(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var orders []*banexg.Order
	if client.MarketType == banexg.MarketSpot {
		items, err := decodeOneOrMany[SpotOrder](raw)
		if err != nil {
			return err
		}
		for i := range items {
			orders = append(orders, parseSpotOrder(e, &items[i], nil))
		}
	} else {
		items, err := decodeOneOrMany[FutOrder](raw)
		if err != nil {
			return err
		}
		for i := range items {
			orders = append(orders, parseFutOrder(e, &items[i], nil, e.MarketByID(items[i].Contract, client.MarketType)))
		}
	}
	chanKey := client.Prefix("mytrades")
	for _, o := range orders {
		if trade := e.fills.MyTrade(e, o, false); trade != nil {
			banexg.WriteOutChan(e.Exchange, chanKey, trade, true)
		}
	}
	return nil
}

type wsBalance struct {
	TimestampMs utils.Num `json:"timestamp_ms"`
	Currency    string    `json:"currency"`
	Total       utils.Num `json:"total"`
	Available   utils.Num `json:"available"`
	Freeze      utils.Num `json:"freeze"`
}

func (e *Gate) handleWsBalances(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	chanKey := client.Prefix("balance")
	unified := false
	if info, err := e.accInfo(client.AccName); err == nil {
		unified = info.Unified
	}
	if client.MarketType != banexg.MarketSpot || unified {
		// futures pushes carry only the wallet balance and unified accounts hold collateral across
		// currencies (spot.balances is not aware of that); refetch the account instead
		go func() {
			bal, err := e.FetchBalance(map[string]interface{}{banexg.ParamAccount: client.AccName, banexg.ParamMarket: client.MarketType})
			if err == nil {
				e.storeBalance(client.AccName, client.MarketType, bal)
				banexg.WriteOutChan(e.Exchange, chanKey, bal, true)
			}
		}()
		return nil
	}
	items, err := decodeOneOrMany[wsBalance](raw)
	if err != nil {
		return err
	}
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for _, it := range items {
		code := e.SafeCurrencyCode(it.Currency)
		res.Assets[code] = &banexg.Asset{Code: code, Free: float64(it.Available), Used: float64(it.Freeze), Total: float64(it.Total)}
		res.TimeStamp = int64(it.TimestampMs)
	}
	e.storeBalance(client.AccName, client.MarketType, res.Init())
	banexg.WriteOutChan(e.Exchange, chanKey, res, true)
	return nil
}

func (e *Gate) handleWsPositions(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, infos, err := utils.DecodeList[FutPosition](raw)
	if err != nil {
		return err
	}
	positions := make([]*banexg.Position, 0, len(items))
	for i, it := range items {
		positions = append(positions, parsePosition(e, it, infos[i], e.MarketByID(it.Contract, client.MarketType)))
	}
	configs := e.mergePositions(client.AccName, client.MarketType, positions)
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), positions, true)
	for _, cfg := range configs {
		banexg.WriteOutChan(e.Exchange, client.Prefix("accConfig"), cfg, true)
	}
	return nil
}

// mergePositions applies pushed positions to the account cache (closed ones are removed) and
// returns the leverage changes.
func (e *Gate) mergePositions(accName, marketType string, positions []*banexg.Position) []*banexg.AccountConfig {
	acc, err := e.GetAccount(accName)
	if err != nil {
		return nil
	}
	acc.MergePositions(marketType, func(p *banexg.Position) string { return p.Symbol + "|" + p.Side }, positions)
	var configs []*banexg.AccountConfig
	for _, p := range positions {
		if p.Leverage > 0 && e.CurLeverage(accName, p.Symbol) != p.Leverage {
			e.SetCurLeverage(accName, p.Symbol, float64(p.Leverage))
			configs = append(configs, &banexg.AccountConfig{Symbol: p.Symbol, Leverage: p.Leverage})
		}
	}
	return configs
}
