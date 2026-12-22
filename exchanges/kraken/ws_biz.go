package kraken

import (
	"encoding/json"
	"hash/crc32"
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

const (
	wsChanBook     = "book"
	wsChanTrade    = "trade"
	wsChanOHLC     = "ohlc"
	wsChanTicker   = "ticker"
	wsChanExec     = "executions"
	wsChanBalances = "balances"
	defSpotDepth   = 25
	checksumLevels = 10
)

// spotBookDepths are the depths Spot WS v2 offers for the book channel.
var spotBookDepths = []int{10, 25, 100, 500, 1000}

func isPrivateChan(channel string) bool {
	return channel == wsChanExec || channel == wsChanBalances
}

func (e *Kraken) getWsClient(marketType, accName string, private bool) (*banexg.WsClient, *errs.Error) {
	hostKey := HostWsSpot
	switch {
	case marketType == banexg.MarketLinear:
		hostKey = HostWsFutures
		if !private {
			accName = ""
		}
	case marketType != banexg.MarketSpot:
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "kraken websocket supports spot/linear, got: %s", marketType)
	case private:
		hostKey = HostWsSpotAuth
	default:
		accName = ""
	}
	host := e.GetHost(hostKey)
	if host == "" {
		return nil, errs.NewMsg(errs.CodeSandboxNotSupport, "kraken %s has no test environment", marketType)
	}
	client, err := e.GetClient(host, marketType, accName)
	if err != nil || marketType != banexg.MarketLinear {
		return client, err
	}
	// futures connections are silent unless subscribed (they reject the ping event): the heartbeat feed keeps
	// them under Exchange.WsReadLimit
	return client, client.Subscribe(0, []string{wsFeedHeartbeat}, false)
}

// wsID is the id used in subscriptions: Spot WS v2 names pairs like the symbol (BTC/USD), futures by product id.
func wsID(m *banexg.Market) string {
	if m.Spot {
		return m.Symbol
	}
	return m.ID
}

func (e *Kraken) wsMarket(client *banexg.WsClient, id string) *banexg.Market {
	if client.MarketType == banexg.MarketSpot {
		m, _ := e.GetMarketBy(id)
		return m
	}
	return e.marketByID(id, client.MarketType)
}

// spotToken fetches a fresh Spot websocket token; it only needs to be valid when the subscription is sent.
func (e *Kraken) spotToken(accName string) (string, *errs.Error) {
	rsp, err := requestTo[struct {
		Token string `json:"token"`
	}](e, "WsToken", MethodSpotWsToken, map[string]interface{}{banexg.ParamAccount: accName})
	if err != nil {
		return "", err
	}
	return rsp.Token, nil
}

// wsRequest builds the subscribe/unsubscribe message of a key.
func (e *Kraken) wsRequest(client *banexg.WsClient, key string, subscribe bool) (map[string]interface{}, *errs.Error) {
	channel, payload := banexg.ParseWsKey(key)
	if client.MarketType == banexg.MarketLinear {
		event := "unsubscribe"
		if subscribe {
			event = "subscribe"
		}
		req := map[string]interface{}{"event": event, "feed": channel}
		if len(payload) > 0 {
			req["product_ids"] = payload
		}
		return req, nil
	}
	params := map[string]interface{}{"channel": channel}
	switch channel {
	case wsChanBook:
		depth := defSpotDepth
		limits, lock := client.LockOdBookLimits()
		if v := limits[payload[0]]; v > 0 {
			depth = v
		}
		lock.Unlock()
		params["symbol"], params["depth"] = []string{payload[0]}, depth
	case wsChanTrade:
		params["symbol"], params["snapshot"] = []string{payload[0]}, false
	case wsChanOHLC:
		interval, _ := strconv.Atoi(payload[1])
		params["symbol"], params["interval"] = []string{payload[0]}, interval
	case wsChanExec:
		params["snap_orders"], params["snap_trades"] = false, false
	}
	if isPrivateChan(channel) && subscribe {
		token, err := e.spotToken(client.AccName)
		if err != nil {
			return nil, err
		}
		params["token"] = token
	}
	method := "unsubscribe"
	if subscribe {
		method = "subscribe"
	}
	return map[string]interface{}{"method": method, "params": params}, nil
}

// resubscribe drops and re-adds one key to receive a fresh snapshot (after a checksum or sequence mismatch).
func (e *Kraken) resubscribe(client *banexg.WsClient, channel, id string) {
	e.bookResubs.Add(1)
	byConn := banexg.MatchSubKeys(client, channel, func(p []string) bool { return p[0] == id })
	if err := client.Unsubscribe(banexg.FlatKeys(byConn)); err != nil {
		log.Warn("kraken resubscribe unsub fail", zap.String("id", id), zap.String("err", err.Short()))
		return
	}
	for connID, keys := range byConn {
		if err := client.Subscribe(connID, keys, false); err != nil {
			log.Warn("kraken resubscribe fail", zap.String("id", id), zap.String("err", err.Short()))
		}
	}
}

func watch[T any](e *Kraken, marketType, accName, outName string, keys, refs []string, params map[string]interface{}, dumpName string) (chan T, *errs.Error) {
	client, err := e.getWsClient(marketType, accName, accName != "")
	if err != nil {
		return nil, err
	}
	return banexg.Watch[T](e.Exchange, client, outName, dumpName, keys, refs, params)
}

// unwatch unsubscribes the keys of channel whose first payload item (the id) is in ids.
func (e *Kraken) unwatch(marketType, channel, outName string, ids []string) *errs.Error {
	client, err := e.getWsClient(marketType, "", false)
	if err != nil {
		return err
	}
	return e.Unwatch(client, outName, banexg.FlatKeys(banexg.MatchSubIds(client, channel, ids)), ids)
}

// wsSymbols resolves symbols to markets of a single market type and their subscription ids.
func (e *Kraken) wsSymbols(symbols []string) (string, []*banexg.Market, []string, *errs.Error) {
	if len(symbols) == 0 {
		return "", nil, nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return "", nil, nil, err
	}
	markets := make([]*banexg.Market, len(symbols))
	ids := make([]string, len(symbols))
	for i, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			return "", nil, nil, err
		}
		if i > 0 && m.Type != markets[0].Type {
			return "", nil, nil, errs.NewMsg(errs.CodeParamInvalid, "kraken ws: symbols of one call must share a market type (spot/linear)")
		}
		markets[i], ids[i] = m, wsID(m)
	}
	return markets[0].Type, markets, ids, nil
}

func idKeys(channel string, ids []string) []string {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = banexg.WsKey(channel, id)
	}
	return keys
}

// bookDepth picks the smallest Spot depth that covers limit.
func bookDepth(limit int) int {
	if limit <= 0 {
		return defSpotDepth
	}
	for _, d := range spotBookDepths {
		if d >= limit {
			return d
		}
	}
	return spotBookDepths[len(spotBookDepths)-1]
}

func (e *Kraken) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	marketType, _, ids, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(marketType, "", false)
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, id := range ids {
		limits[id] = limit // spot: depth; futures: number of levels emitted (the full book is kept)
		if marketType == banexg.MarketSpot {
			limits[id] = bookDepth(limit)
		}
	}
	lock.Unlock()
	return watch[*banexg.OrderBook](e, marketType, "", "book", idKeys(wsChanBook, ids), symbols, params, "WatchOrderBooks")
}

func (e *Kraken) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	marketType, _, ids, err := e.wsSymbols(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(marketType, wsChanBook, "book", ids)
}

func (e *Kraken) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	marketType, _, ids, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, marketType, "", "trades", idKeys(wsChanTrade, ids), symbols, params, "WatchTrades")
}

func (e *Kraken) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	marketType, _, ids, err := e.wsSymbols(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(marketType, wsChanTrade, "trades", ids)
}

// ohlcKeys builds Spot candle keys; the payload is [symbol, interval minutes].
func (e *Kraken) ohlcKeys(jobs [][2]string) ([]string, []string, *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		symbols[i] = job[0]
	}
	marketType, _, ids, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, nil, err
	}
	if marketType != banexg.MarketSpot {
		return nil, nil, errs.NewMsg(errs.CodeNotSupport, "kraken futures has no candle websocket feed")
	}
	keys, refs := make([]string, len(jobs)), make([]string, len(jobs))
	for i, job := range jobs {
		intv, ok := spotIntervals[job[1]]
		if !ok {
			return nil, nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "kraken spot does not support timeframe %s", job[1])
		}
		keys[i], refs[i] = banexg.WsKey(wsChanOHLC, ids[i], intv), job[0]+"@"+job[1]
	}
	return keys, refs, nil
}

func (e *Kraken) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	keys, refs, err := e.ohlcKeys(jobs)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, banexg.MarketSpot, "", "candle", keys, refs, params, "WatchOHLCVs")
}

func (e *Kraken) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	keys, refs, err := e.ohlcKeys(jobs)
	if err != nil {
		return err
	}
	client, err := e.getWsClient(banexg.MarketSpot, "", false)
	if err != nil {
		return err
	}
	return e.Unwatch(client, "candle", keys, refs)
}

// WatchMarkPrices streams futures mark prices from the ticker feed.
func (e *Kraken) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	marketType, _, ids, err := e.wsSymbols(symbols)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		return nil, errs.NewMsg(errs.CodeNotSupport, "spot has no mark price")
	}
	return watch[map[string]float64](e, marketType, "", "markPrice", idKeys(wsChanTicker, ids), []string{"markPrice"}, params, "WatchMarkPrices")
}

func (e *Kraken) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	marketType, _, ids, err := e.wsSymbols(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(marketType, wsChanTicker, "markPrice", ids)
}

// privateWatch subscribes a private channel of the account of params: spotChan on Spot, the futFeeds on Futures
// (empty: not available there).
func privateWatch[T any](e *Kraken, params map[string]interface{}, spotChan string, futFeeds []string, outName, dumpName string) (chan T, map[string]interface{}, string, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, nil, "", err
	}
	var keys []string
	switch {
	case marketType == banexg.MarketSpot && spotChan != "":
		keys = []string{banexg.WsKey(spotChan)}
	case marketType == banexg.MarketLinear && len(futFeeds) > 0:
		for _, feed := range futFeeds {
			keys = append(keys, banexg.WsKey(feed))
		}
	default:
		return nil, nil, "", errs.NewMsg(errs.CodeNotSupport, "kraken %s is not available on %s", dumpName, marketType)
	}
	args[banexg.ParamMarket] = marketType // resolving the type consumed it; FetchBalance needs it
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, nil, "", err
	}
	out, err := watch[T](e, marketType, acc.Name, outName, keys, []string{"account"}, args, dumpName)
	return out, args, acc.Name, err
}

// WatchMyTrades streams fills: Spot from the executions channel; Futures from the fills feed plus the final state
// (canceled, rejected, expired) of open orders from the open_orders feed.
func (e *Kraken) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	out, _, _, err := privateWatch[*banexg.MyTrade](e, params, wsChanExec, []string{wsFeedFills, wsFeedOrders}, "mytrades", "WatchMyTrades")
	return out, err
}

// WatchPositions streams the open positions of the futures account (open_positions feed).
func (e *Kraken) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	out, _, _, err := privateWatch[[]*banexg.Position](e, params, "", []string{wsFeedPositions}, "positions", "WatchPositions")
	return out, err
}

// WatchBalance streams balances: a REST snapshot first, then Spot totals from the balances channel or the
// Futures flexible wallet from the balances feed.
func (e *Kraken) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	out, args, accName, err := privateWatch[*banexg.Balances](e, params, wsChanBalances, []string{wsFeedBalances}, "balance", "WatchBalance")
	if err != nil {
		return nil, err
	}
	if bal, err := e.FetchBalance(args); err == nil && bal != nil {
		e.storeBalance(accName, utils.PopMapVal(args, banexg.ParamMarket, ""), bal)
		select {
		case out <- bal:
		default:
		}
	}
	return out, nil
}

func (e *Kraken) storeBalance(accName, marketType string, bal *banexg.Balances) {
	if acc, err := e.GetAccount(accName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[marketType] = bal
		acc.LockBalance.Unlock()
	}
}

type wsEnvelope struct {
	Channel string          `json:"channel"`
	Type    string          `json:"type"`
	Method  string          `json:"method"`
	Success *bool           `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
	Feed    string          `json:"feed"`
	Event   string          `json:"event"`
	Message string          `json:"message"`
}

func makeHandleWsMsg(e *Kraken) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsEnvelope
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		var err *errs.Error
		if client.MarketType == banexg.MarketLinear {
			err = e.handleFutMsg(client, &msg, item.Text)
		} else {
			err = e.handleSpotMsg(client, &msg)
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("channel", msg.Channel+msg.Feed), zap.String("err", err.Short()))
		}
	}
}

func (e *Kraken) stamp(client *banexg.WsClient, channel string, payload ...string) {
	client.SetSubsKeyStamp(banexg.WsKey(channel, payload...), e.MilliSeconds())
}

/********************************  Spot WS v2  ********************************/

type wsLevel struct {
	Price utils.Num `json:"price"`
	Qty   utils.Num `json:"qty"`
}

type wsBook struct {
	Symbol    string    `json:"symbol"`
	Bids      []wsLevel `json:"bids"`
	Asks      []wsLevel `json:"asks"`
	Checksum  uint32    `json:"checksum"`
	Timestamp string    `json:"timestamp"`
}

type wsTrade struct {
	Symbol    string    `json:"symbol"`
	Side      string    `json:"side"`
	Price     utils.Num `json:"price"`
	Qty       utils.Num `json:"qty"`
	OrdType   string    `json:"ord_type"`
	TradeId   utils.Num `json:"trade_id"`
	Timestamp string    `json:"timestamp"`
}

type wsCandle struct {
	Symbol        string    `json:"symbol"`
	Open          utils.Num `json:"open"`
	High          utils.Num `json:"high"`
	Low           utils.Num `json:"low"`
	Close         utils.Num `json:"close"`
	Vwap          utils.Num `json:"vwap"`
	Trades        int64     `json:"trades"`
	Volume        utils.Num `json:"volume"`
	IntervalBegin string    `json:"interval_begin"`
	Interval      int       `json:"interval"`
}

type wsExec struct {
	OrderId      string    `json:"order_id"`
	ExecId       string    `json:"exec_id"`
	ExecType     string    `json:"exec_type"`
	Symbol       string    `json:"symbol"`
	Side         string    `json:"side"`
	OrderType    string    `json:"order_type"`
	LastQty      utils.Num `json:"last_qty"`
	LastPrice    utils.Num `json:"last_price"`
	LiquidityInd string    `json:"liquidity_ind"`
	Cost         utils.Num `json:"cost"`
	Fees         []struct {
		Asset string    `json:"asset"`
		Qty   utils.Num `json:"qty"`
	} `json:"fees"`
	Timestamp   string    `json:"timestamp"`
	CumQty      utils.Num `json:"cum_qty"`
	AvgPrice    utils.Num `json:"avg_price"`
	OrderStatus string    `json:"order_status"`
	ClOrdId     string    `json:"cl_ord_id"`
	ReduceOnly  bool      `json:"reduce_only"`
}

type wsBalance struct {
	Asset   string    `json:"asset"`
	Balance utils.Num `json:"balance"`
	Wallets []struct {
		Type    string    `json:"type"`
		Id      string    `json:"id"`
		Balance utils.Num `json:"balance"`
	} `json:"wallets"`
}

func (e *Kraken) handleSpotMsg(client *banexg.WsClient, msg *wsEnvelope) *errs.Error {
	if msg.Method != "" { // subscribe/unsubscribe acks and pongs
		if msg.Success != nil && !*msg.Success {
			log.Error("kraken ws request failed", zap.String("method", msg.Method), zap.String("err", msg.Error))
		}
		return nil
	}
	switch msg.Channel {
	case wsChanBook:
		items, err := decodeWsData[wsBook](msg.Data)
		if err != nil {
			return err
		}
		for i := range items {
			e.handleSpotBook(client, msg.Type, &items[i])
		}
	case wsChanTrade:
		items, err := decodeWsData[wsTrade](msg.Data)
		if err != nil {
			return err
		}
		for _, t := range items {
			if m := e.wsMarket(client, t.Symbol); m != nil {
				e.stamp(client, wsChanTrade, t.Symbol)
				banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{ID: strconv.FormatInt(int64(t.TradeId), 10),
					Symbol: m.Symbol, Side: t.Side, Type: t.OrdType, Amount: float64(t.Qty), Price: float64(t.Price),
					Cost: float64(t.Qty * t.Price), Timestamp: utils.ParseTimeMs(t.Timestamp)}, true)
			}
		}
	case wsChanOHLC:
		items, err := decodeWsData[wsCandle](msg.Data)
		if err != nil {
			return err
		}
		for _, c := range items {
			m := e.wsMarket(client, c.Symbol)
			tf := tfOfInterval(c.Interval)
			if m == nil || tf == "" {
				continue
			}
			e.stamp(client, wsChanOHLC, c.Symbol, strconv.Itoa(c.Interval))
			banexg.WriteOutChan(e.Exchange, client.Prefix("candle"), &banexg.PairTFKline{Symbol: m.Symbol, TimeFrame: tf, Kline: banexg.Kline{
				Time: utils.ParseTimeMs(c.IntervalBegin), Open: float64(c.Open), High: float64(c.High), Low: float64(c.Low), Close: float64(c.Close),
				Volume: float64(c.Volume), Quote: float64(c.Volume * c.Vwap), TradeNum: c.Trades}}, true)
		}
	case wsChanExec:
		items, err := decodeWsData[wsExec](msg.Data)
		if err != nil {
			return err
		}
		for i := range items {
			e.handleExecution(client, &items[i])
		}
	case wsChanBalances:
		items, err := decodeWsData[wsBalance](msg.Data)
		if err != nil {
			return err
		}
		e.handleSpotBalances(client, msg.Type, items)
	}
	return nil
}

func decodeWsData[T any](raw json.RawMessage) ([]T, *errs.Error) {
	var items []T
	return items, utils.UnmarshalTo(raw, &items)
}

func tfOfInterval(minutes int) string {
	s := strconv.Itoa(minutes)
	for tf, v := range spotIntervals {
		if v == s {
			return tf
		}
	}
	return ""
}

func (e *Kraken) handleSpotBook(client *banexg.WsClient, typ string, b *wsBook) {
	m := e.wsMarket(client, b.Symbol)
	if m == nil {
		return
	}
	limits, lock := client.LockOdBookLimits()
	depth := limits[b.Symbol]
	lock.Unlock()
	if depth <= 0 {
		depth = defSpotDepth
	}
	e.OdBookLock.Lock()
	book := e.OrderBooks[m.Symbol]
	if typ == "snapshot" || book == nil {
		book = &banexg.OrderBook{Symbol: m.Symbol, Limit: depth,
			Asks: banexg.NewOdBookSide(false, depth, nil), Bids: banexg.NewOdBookSide(true, depth, nil)}
		e.OrderBooks[m.Symbol] = book
	}
	ts := utils.ParseTimeMs(b.Timestamp)
	book.LocalStamp = ts <= 0
	if book.LocalStamp {
		ts = e.MilliSeconds()
	}
	book.Apply(wsLevels(b.Asks), wsLevels(b.Bids), ts, 0)
	e.OdBookLock.Unlock()
	if b.Checksum != 0 && b.Checksum != bookChecksum(book, infoInt(m, "pair_decimals"), infoInt(m, "lot_decimals")) {
		log.Warn("kraken book checksum mismatch, resubscribing", zap.String("symbol", m.Symbol))
		e.resubscribe(client, wsChanBook, b.Symbol)
		return
	}
	e.stamp(client, wsChanBook, b.Symbol)
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), book, true)
}

func wsLevels(levels []wsLevel) [][2]float64 {
	res := make([][2]float64, len(levels))
	for i, l := range levels {
		res[i] = [2]float64{float64(l.Price), float64(l.Qty)}
	}
	return res
}

func infoInt(m *banexg.Market, key string) int {
	v, _ := m.Info.Map()[key].(float64)
	return int(v)
}

// bookChecksum is the Spot WS v2 book CRC32: for the top 10 asks (ascending) then top 10 bids (descending),
// price and quantity formatted with the pair's decimals, decimal point and leading zeros removed, concatenated.
func bookChecksum(book *banexg.OrderBook, priceDec, qtyDec int) uint32 {
	var sb strings.Builder
	side := func(s *banexg.OdBookSide) {
		s.Lock.Lock()
		defer s.Lock.Unlock()
		for i := 0; i < len(s.Price) && i < checksumLevels; i++ {
			sb.WriteString(checksumNum(s.Price[i], priceDec))
			sb.WriteString(checksumNum(s.Size[i], qtyDec))
		}
	}
	side(book.Asks)
	side(book.Bids)
	return crc32.ChecksumIEEE([]byte(sb.String()))
}

func checksumNum(v float64, dec int) string {
	s := strings.TrimLeft(strings.Replace(strconv.FormatFloat(v, 'f', dec, 64), ".", "", 1), "0")
	if s == "" {
		return "0"
	}
	return s
}

func mapExecStatus(s string) string {
	switch s {
	case "filled":
		return banexg.OdStatusFilled
	case "partially_filled":
		return banexg.OdStatusPartFilled
	case "canceled":
		return banexg.OdStatusCanceled
	case "expired":
		return banexg.OdStatusExpired
	}
	return banexg.OdStatusOpen // pending_new, new
}

func (e *Kraken) handleExecution(client *banexg.WsClient, x *wsExec) {
	m := e.wsMarket(client, x.Symbol)
	if m == nil || x.ExecType != "trade" {
		return
	}
	amount, price := float64(x.LastQty), float64(x.LastPrice)
	cost := amount * price
	var fee *banexg.Fee
	if len(x.Fees) > 0 {
		fee = &banexg.Fee{Currency: codeOf(x.Fees[0].Asset), Cost: float64(x.Fees[0].Qty), IsMaker: x.LiquidityInd == "m"}
	}
	e.stamp(client, wsChanExec)
	banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), &banexg.MyTrade{
		Trade: banexg.Trade{ID: x.ExecId, Symbol: m.Symbol, Side: x.Side, Type: x.OrderType, Amount: amount, Price: price, Cost: cost,
			Order: x.OrderId, Timestamp: utils.ParseTimeMs(x.Timestamp), Maker: x.LiquidityInd == "m", Fee: fee},
		Filled:     float64(x.CumQty),
		ClientID:   x.ClOrdId,
		Average:    float64(x.AvgPrice),
		State:      mapExecStatus(x.OrderStatus),
		ReduceOnly: x.ReduceOnly,
	}, true)
}

// handleSpotBalances applies the balances channel: a snapshot replaces the stored balances, updates set the
// reported total of each asset (the channel does not report amounts held by open orders).
func (e *Kraken) handleSpotBalances(client *banexg.WsClient, typ string, items []wsBalance) {
	acc, err := e.GetAccount(client.AccName)
	if err != nil {
		return
	}
	acc.LockBalance.Lock()
	cur := acc.MarBalances[banexg.MarketSpot]
	if cur == nil || typ == "snapshot" {
		cur = &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	}
	res := &banexg.Balances{Assets: make(map[string]*banexg.Asset, len(cur.Assets)), Info: cur.Info}
	for code, a := range cur.Assets {
		cp := *a
		res.Assets[code] = &cp
	}
	for _, it := range items {
		code, total := codeOf(it.Asset), float64(it.Balance)
		if strings.Contains(it.Asset, ".") { // staked / reward sub-balances are summed in REST; the stream reports the plain asset
			continue
		}
		a := res.Assets[code]
		if a == nil {
			a = &banexg.Asset{Code: code}
			res.Assets[code] = a
		}
		a.Used = math.Min(a.Used, total)
		a.Total, a.Free = total, total-a.Used
	}
	res.Init()
	acc.MarBalances[banexg.MarketSpot] = res
	acc.LockBalance.Unlock()
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), res, true)
}

/********************************  Futures WS v1  ********************************/

type wsFutMsg struct {
	Feed      string    `json:"feed"`
	ProductID string    `json:"product_id"`
	Side      string    `json:"side"`
	Seq       int64     `json:"seq"`
	Price     utils.Num `json:"price"`
	Qty       utils.Num `json:"qty"`
	Time      int64     `json:"time"`
	Timestamp int64     `json:"timestamp"`
	Uid       string    `json:"uid"`
	Type      string    `json:"type"`
	MarkPrice utils.Num `json:"markPrice"`
	Bids      []wsLevel `json:"bids"`
	Asks      []wsLevel `json:"asks"`
}

func (e *Kraken) handleFutMsg(client *banexg.WsClient, msg *wsEnvelope, text string) *errs.Error {
	if msg.Event != "" {
		switch msg.Event {
		case "challenge": // the answer of a pending login is consumed by WsAuth.Ack
		case "alert", "error", "subscribed_failed", "unsubscribed_failed":
			log.Error("kraken futures ws error", zap.String("event", msg.Event), zap.String("msg", msg.Message))
		}
		return nil
	}
	if isFutPrivate(client) {
		return e.handleFutPrivate(client, msg, text)
	}
	var f wsFutMsg
	if err := json.Unmarshal([]byte(text), &f); err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	m := e.wsMarket(client, f.ProductID)
	if m == nil {
		return nil
	}
	switch msg.Feed {
	case "book_snapshot", "book":
		e.handleFutBook(client, m, &f)
	case wsChanTrade:
		e.stamp(client, wsChanTrade, m.ID)
		banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{ID: f.Uid, Symbol: m.Symbol, Side: f.Side, Type: f.Type,
			Amount: float64(f.Qty), Price: float64(f.Price), Cost: float64(f.Qty * f.Price), Timestamp: f.Time}, true)
	case wsChanTicker:
		if f.MarkPrice == 0 {
			return nil
		}
		e.MarkPriceLock.Lock()
		if e.MarkPrices[client.MarketType] == nil {
			e.MarkPrices[client.MarketType] = map[string]float64{}
		}
		e.MarkPrices[client.MarketType][m.Symbol] = float64(f.MarkPrice)
		e.MarkPriceLock.Unlock()
		e.stamp(client, wsChanTicker, m.ID)
		banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), map[string]float64{m.Symbol: float64(f.MarkPrice)}, true)
	}
	return nil
}

// handleFutBook keeps the full futures book: a book_snapshot replaces it, book deltas ({side, price, qty, seq})
// must arrive with consecutive seq numbers, otherwise the feed is resubscribed to get a new snapshot.
func (e *Kraken) handleFutBook(client *banexg.WsClient, m *banexg.Market, f *wsFutMsg) {
	limits, lock := client.LockOdBookLimits()
	limit := limits[m.ID]
	lock.Unlock()
	e.OdBookLock.Lock()
	book := e.OrderBooks[m.Symbol]
	e.wsSeqLock.Lock()
	if f.Feed == "book_snapshot" || book == nil {
		if f.Feed != "book_snapshot" { // delta without a snapshot
			e.wsSeqLock.Unlock()
			e.OdBookLock.Unlock()
			e.resubscribe(client, wsChanBook, m.ID)
			return
		}
		book = &banexg.OrderBook{Symbol: m.Symbol, Limit: limit,
			Asks: banexg.NewOdBookSide(false, math.MaxInt32, nil), Bids: banexg.NewOdBookSide(true, math.MaxInt32, nil)}
		e.OrderBooks[m.Symbol] = book
		book.Asks.Update(wsLevels(f.Asks))
		book.Bids.Update(wsLevels(f.Bids))
	} else {
		if f.Seq != e.wsSeq[m.ID]+1 {
			e.wsSeqLock.Unlock()
			e.OdBookLock.Unlock()
			log.Warn("kraken futures book sequence gap, resubscribing", zap.String("symbol", m.Symbol))
			e.resubscribe(client, wsChanBook, m.ID)
			return
		}
		side := book.Bids
		if f.Side == "sell" {
			side = book.Asks
		}
		side.Update([][2]float64{{float64(f.Price), float64(f.Qty)}})
	}
	e.wsSeq[m.ID] = f.Seq
	book.Apply(nil, nil, f.Timestamp, f.Seq)
	e.wsSeqLock.Unlock()
	e.OdBookLock.Unlock()
	e.stamp(client, wsChanBook, m.ID)
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), book, true)
}
