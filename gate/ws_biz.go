package gate

import (
	"encoding/json"
	"maps"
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
	defBookLevel = 20
	wsSpotBookIv = "100ms"
	wsFutBookIv  = "0" // snapshot on every change
)

// wsFill remembers the cumulative state of an order so pushes can be turned into per-fill MyTrades.
type wsFill struct{ filled, cost, fee float64 }

type wsEnvelope struct {
	Channel string          `json:"channel"`
	Event   string          `json:"event"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// wsKey identifies one subscription: "<channel>|<payload,...>". Order book depth and interval are not part
// of the key; the depth is kept in the client's order book limits.
func wsKey(channel string, payload ...string) string {
	return channel + wsKeySep + strings.Join(payload, wsPayloadSep)
}

func parseWsKey(key string) (string, []string) {
	channel, rest, _ := strings.Cut(key, wsKeySep)
	if rest == "" {
		return channel, []string{}
	}
	return channel, strings.Split(rest, wsPayloadSep)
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
	channel, payload := parseWsKey(key)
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
	now := time.Now().Unix()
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

func (e *Gate) writeSubs(client *banexg.WsClient, connID int, keys []string, recovery bool) *errs.Error {
	_, conn := client.UpdateSubs(connID, true, keys)
	if conn == nil {
		return errs.NewMsg(errs.CodeRunTime, "get ws conn fail")
	}
	for _, key := range keys {
		req, err := e.wsRequest(client, key, wsEventSubscribe)
		if err == nil && recovery {
			err = client.WriteRecoveryFor(conn, 0, req, nil)
		} else if err == nil {
			err = client.Write(conn, req, nil)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// matchSubKeys returns the subscribed keys of a channel whose payload satisfies pred.
func matchSubKeys(client *banexg.WsClient, channel string, pred func(payload []string) bool) map[int][]string {
	conns, lock := client.LockConns()
	conns = maps.Clone(conns)
	lock.Unlock()
	res := map[int][]string{}
	for connID := range conns {
		for _, key := range client.GetSubKeys(connID) {
			if ch, payload := parseWsKey(key); ch == channel && pred(payload) {
				res[connID] = append(res[connID], key)
			}
		}
	}
	return res
}

func (e *Gate) writeUnsubs(client *banexg.WsClient, byConn map[int][]string) *errs.Error {
	conns, lock := client.LockConns()
	conns = maps.Clone(conns)
	lock.Unlock()
	for connID, keys := range byConn {
		client.UpdateSubs(connID, false, keys)
		for _, key := range keys {
			req, err := e.wsRequest(client, key, wsEventUnsubscribe)
			if err == nil {
				err = client.Write(conns[connID], req, nil)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// watch subscribes keys on the client of the market type and returns the shared output channel.
func watch[T any](e *Gate, marketType, accName, outName string, keys, refs []string, params map[string]interface{}, dumpName string) (chan T, *errs.Error) {
	client, err := e.getWsClient(marketType, accName)
	if err != nil {
		return nil, err
	}
	if err = e.writeSubs(client, 0, keys, false); err != nil {
		return nil, err
	}
	chanKey := client.Prefix(outName)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan T { return make(chan T, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(chanKey, refs...)
	e.DumpWS(dumpName, refs)
	return out, nil
}

// unwatch unsubscribes the keys of channel whose first payload item (the id) is in ids.
func (e *Gate) unwatch(marketType, channel, outName string, ids []string) *errs.Error {
	client, err := e.getWsClient(marketType, "")
	if err != nil {
		return err
	}
	set := banexg.BuildSymbolSet(ids)
	byConn := matchSubKeys(client, wsPrefix(marketType)+channel, func(p []string) bool {
		_, ok := set[p[0]]
		return ok
	})
	if err = e.writeUnsubs(client, byConn); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix(outName), ids...)
	return nil
}

// wsSymbols resolves symbols to markets of a single market type (one ws connection group per call).
func (e *Gate) wsSymbols(symbols []string) (string, []*banexg.Market, *errs.Error) {
	if len(symbols) == 0 {
		return "", nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return "", nil, err
	}
	markets := make([]*banexg.Market, 0, len(symbols))
	for _, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			return "", nil, err
		}
		if len(markets) > 0 && m.Type != markets[0].Type {
			return "", nil, errs.NewMsg(errs.CodeParamInvalid, "gate ws: symbols of one call must share a market type (spot/linear/inverse)")
		}
		markets = append(markets, m)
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
		keys[i] = wsKey(wsPrefix(marketType)+channel, m.ID)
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
		keys[i] = wsKey(wsPrefix(marketType)+WsChanCandles, e.GetTimeFrame(job[1]), markets[i].ID)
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
	set := banexg.BuildSymbolSet(keys)
	byConn := matchSubKeys(client, wsPrefix(marketType)+WsChanCandles, func(p []string) bool {
		_, ok := set[wsKey(wsPrefix(marketType)+WsChanCandles, p...)]
		return ok
	})
	if err = e.writeUnsubs(client, byConn); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix("candle"), refs...)
	return nil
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
	detail, _, err := requestItem[struct {
		UserId Num `json:"user_id"`
		Key    struct {
			Mode Num `json:"mode"`
		} `json:"key"`
	}](e, "AccountDetail", MethodAccountGetDetail, map[string]interface{}{banexg.ParamAccount: accName})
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
	return wsKey(wsPrefix(marketType)+channel, payload...), nil
}

// privateArgs resolves market type and account name of a private watch call.
func (e *Gate) privateArgs(params map[string]interface{}, symbols ...string) (map[string]interface{}, string, string, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, "", "", err
	}
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, "", "", err
	}
	return args, marketType, acc.Name, nil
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
	args, marketType, accName, err := e.privateArgs(args, symbols...)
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
	args, marketType, accName, err := e.privateArgs(params)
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
	args, marketType, accName, err := e.privateArgs(params)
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
	if err = e.writeSubs(client, 0, []string{key}, false); err != nil {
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

func makeHandleWsReCon(e *Gate) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		keys := client.GetSubKeys(connID)
		if len(keys) == 0 {
			return nil
		}
		return e.writeSubs(client, connID, keys, true)
	}
}

// makeCheckWsTimeout keeps connections alive with Gate's application-level ping.
func makeCheckWsTimeout(e *Gate) func() {
	return func() {
		for e.WaitWsCheck(10 * time.Second) {
			for _, client := range e.WSClientSnapshot() {
				req := map[string]interface{}{"time": time.Now().Unix(), "channel": wsPrefix(client.MarketType) + wsPingChan}
				conns, lock := client.LockConns()
				for _, conn := range conns {
					if err := client.Write(conn, req, nil); err != nil {
						log.Warn("send ping fail", zap.String("url", client.LogURL), zap.Int("conn", conn.GetID()), zap.Error(err))
					}
				}
				lock.Unlock()
			}
		}
	}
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
		return items, unmarshalTo(raw, &items)
	}
	var one T
	err := unmarshalTo(raw, &one)
	return append(items, one), err
}

func (e *Gate) stamp(client *banexg.WsClient, key string) {
	client.SetSubsKeyStamp(key, bntp.UTCStamp())
}

type wsTrade struct {
	Id           json.Number `json:"id"`
	CreateTimeMs Num         `json:"create_time_ms"`
	Side         string      `json:"side"`
	CurrencyPair string      `json:"currency_pair"`
	Contract     string      `json:"contract"`
	Amount       Num         `json:"amount"`
	Size         Num         `json:"size"`
	Price        Num         `json:"price"`
}

func (e *Gate) handleWsTrades(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, err := decodeOneOrMany[wsTrade](raw)
	if err != nil {
		return err
	}
	chanKey := client.Prefix("trades")
	for _, t := range items {
		id := t.CurrencyPair + t.Contract
		market := e.marketByID(id, client.MarketType)
		symbol, amount, side := id, float64(t.Amount), t.Side
		if market != nil {
			symbol = market.Symbol
		}
		if client.MarketType != banexg.MarketSpot { // futures size is signed contracts
			amount, side = abs(float64(t.Size))*sizeMul(market), banexg.OdSideBuy
			if t.Size < 0 {
				side = banexg.OdSideSell
			}
		}
		e.stamp(client, wsKey(wsPrefix(client.MarketType)+WsChanTrades, id))
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.Trade{
			ID: t.Id.String(), Symbol: symbol, Side: side, Amount: amount, Price: float64(t.Price),
			Cost: amount * float64(t.Price), Timestamp: int64(t.CreateTimeMs),
		}, true)
	}
	return nil
}

func (e *Gate) handleWsOrderBook(client *banexg.WsClient, msg wsEnvelope) *errs.Error {
	var book *banexg.OrderBook
	if client.MarketType == banexg.MarketSpot {
		b, _, err := decodeItem[SpotBook](msg.Result)
		if err != nil {
			return err
		}
		market := e.marketByID(b.S, client.MarketType)
		if market == nil {
			return nil
		}
		book = parseSpotBook(market, b, len(b.Bids))
		book.Nonce = int64(b.Id)
		e.stamp(client, wsKey(msg.Channel, b.S))
	} else {
		if msg.Event != wsEventAll { // only snapshot pushes are subscribed
			return nil
		}
		b, _, err := decodeItem[FutBook](msg.Result)
		if err != nil {
			return err
		}
		market := e.marketByID(b.Contract, client.MarketType)
		if market == nil {
			return nil
		}
		book = parseFutBook(market, b, len(b.Bids))
		e.stamp(client, wsKey(msg.Channel, b.Contract))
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
		market := e.marketByID(id, client.MarketType)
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
		e.stamp(client, wsKey(wsPrefix(client.MarketType)+WsChanCandles, gateTf, id))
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
		symbol := e.symbolOf(t.Contract, client.MarketType)
		if e.MarkPrices[client.MarketType] == nil {
			e.MarkPrices[client.MarketType] = map[string]float64{}
		}
		e.MarkPrices[client.MarketType][symbol] = float64(t.MarkPrice)
		prices[symbol] = float64(t.MarkPrice)
		e.stamp(client, wsKey(wsPrefix(client.MarketType)+WsChanTickers, t.Contract))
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
			orders = append(orders, parseFutOrder(e, &items[i], nil, e.marketByID(items[i].Contract, client.MarketType)))
		}
	}
	chanKey := client.Prefix("mytrades")
	for _, o := range orders {
		if trade := e.orderToMyTrade(o); trade != nil {
			banexg.WriteOutChan(e.Exchange, chanKey, trade, true)
		}
	}
	return nil
}

// orderToMyTrade turns a pushed order snapshot into a MyTrade for the quantity filled since the last push,
// or for a terminal order that has no new fill; other pushes yield nil.
func (e *Gate) orderToMyTrade(o *banexg.Order) *banexg.MyTrade {
	done := banexg.IsOrderDone(o.Status)
	fee := 0.0
	if o.Fee != nil {
		fee = o.Fee.Cost
	}
	e.wsFillLock.Lock()
	prev := e.wsFills[o.ID]
	if prev == nil {
		prev = &wsFill{}
	}
	delta := o.Filled - prev.filled
	if done {
		delete(e.wsFills, o.ID)
	} else if delta > 0 {
		e.wsFills[o.ID] = &wsFill{filled: o.Filled, cost: o.Cost, fee: fee}
	}
	e.wsFillLock.Unlock()
	if delta <= 0 && !done {
		return nil
	}
	amount, price, cost := delta, o.Average, o.Cost-prev.cost
	if delta > 0 && cost > 0 {
		price = cost / delta
	} else if delta <= 0 {
		amount, price = o.Amount, o.Price // terminal order without new fill
	}
	var tradeFee *banexg.Fee
	if o.Fee != nil && fee-prev.fee != 0 {
		tradeFee = &banexg.Fee{Currency: o.Fee.Currency, Cost: fee - prev.fee}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{
			ID:        o.ID + ":" + fmtFloat(o.Filled),
			Symbol:    o.Symbol,
			Side:      o.Side,
			Type:      o.Type,
			Amount:    amount,
			Price:     price,
			Cost:      amount * price,
			Order:     o.ID,
			Timestamp: banexg.NormalizeOrderTimestamp(e, o, 0),
			Fee:       tradeFee,
			Info:      o.Info,
		},
		Filled:     o.Filled,
		ClientID:   o.ClientOrderID,
		Average:    o.Average,
		State:      o.Status,
		ReduceOnly: o.ReduceOnly,
		Info:       o.Info,
	}
}

type wsBalance struct {
	TimestampMs Num    `json:"timestamp_ms"`
	Currency    string `json:"currency"`
	Total       Num    `json:"total"`
	Available   Num    `json:"available"`
	Freeze      Num    `json:"freeze"`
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
	items, infos, err := decodeList[FutPosition](raw)
	if err != nil {
		return err
	}
	positions := make([]*banexg.Position, 0, len(items))
	for i, it := range items {
		positions = append(positions, parsePosition(e, it, infos[i], e.marketByID(it.Contract, client.MarketType)))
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
	idKey := func(p *banexg.Position) string { return p.Symbol + "|" + p.Side }
	acc.LockPos.Lock()
	cur := map[string]*banexg.Position{}
	for _, p := range acc.MarPositions[marketType] {
		cur[idKey(p)] = p
	}
	for _, p := range positions {
		if p.Contracts > 0 {
			cur[idKey(p)] = p
		} else {
			delete(cur, idKey(p))
		}
	}
	acc.MarPositions[marketType] = acc.MarPositions[marketType][:0]
	for _, p := range cur {
		acc.MarPositions[marketType] = append(acc.MarPositions[marketType], p)
	}
	acc.LockPos.Unlock()
	var configs []*banexg.AccountConfig
	acc.LockLeverage.Lock()
	for _, p := range positions {
		if p.Leverage > 0 && acc.Leverages[p.Symbol] != p.Leverage {
			acc.Leverages[p.Symbol] = p.Leverage
			configs = append(configs, &banexg.AccountConfig{Symbol: p.Symbol, Leverage: p.Leverage})
		}
	}
	acc.LockLeverage.Unlock()
	return configs
}
