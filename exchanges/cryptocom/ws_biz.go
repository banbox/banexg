package cryptocom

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

// bookDepthKept is the depth of locally maintained books: the server removes levels that leave the subscribed
// depth with explicit zero size deltas, the requested limit is reported in OrderBook.Limit.
const bookDepthKept = 1000

// Subscription keys are WsKey(kind, payload...); channelOf turns them into Crypto.com channel names.
const (
	keyBook    = "book"       // id, depth
	keyTrade   = "trade"      // id
	keyCandle  = "candle"     // id, period
	keyMark    = "mark"       // id
	keyMyTrade = "user.trade" // [id]
	keyBalance = "user.balance"
)

func channelOf(key string) string {
	kind, p := banexg.ParseWsKey(key)
	switch kind {
	case keyBook:
		return wsChanBook + "." + p[0] + "." + p[1]
	case keyTrade:
		return wsChanTrade + "." + p[0]
	case keyCandle:
		return wsChanCandle + "." + p[1] + "." + p[0]
	case keyMark:
		return wsChanMark + "." + p[0]
	}
	return strings.Join(append([]string{kind}, p...), ".")
}

func isPrivateKey(key string) bool { return strings.HasPrefix(key, "user.") }

func bookDepth(limit int) int {
	if limit > 0 && limit <= 10 {
		return 10
	}
	return 50
}

func (e *Cryptocom) getWsClient(host, accName string) (*banexg.WsClient, *errs.Error) {
	return e.GetClient(e.GetHost(host), "", accName)
}

// settle waits one second after a connection was opened: the websocket rate limit is pro-rated on the fraction of
// the calendar second of the connect, so earlier requests may fail with TOO_MANY_REQUESTS.
func (e *Cryptocom) settle(client *banexg.WsClient, recovery bool) {
	if _, seen := e.wsSeen.LoadOrStore(client, struct{}{}); !seen || recovery {
		time.Sleep(time.Second)
	}
}

// rpc builds a request with a fresh id.
func (e *Cryptocom) rpc(method string, params map[string]interface{}) (int64, map[string]interface{}) {
	id := e.nextID()
	return id, map[string]interface{}{"id": id, "method": method, "nonce": e.VenueMilliSeconds(), "params": params}
}

// authRequest builds the public/auth request of the account of the client.
func (e *Cryptocom) authRequest(accName string) (int64, map[string]interface{}, *errs.Error) {
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return 0, nil, err
	}
	id, nonce := e.nextID(), e.VenueMilliSeconds()
	sig, err := sign(creds.Secret, wsMethodAuth, id, creds.ApiKey, nil, nonce)
	if err != nil {
		return 0, nil, err
	}
	return id, map[string]interface{}{"id": id, "method": wsMethodAuth, "api_key": creds.ApiKey, "sig": sig, "nonce": nonce}, nil
}

// subscribeMsgs builds the subscribe/unsubscribe requests of keys, batched. Order book channels carry their own
// subscription type (incremental updates every 100ms), so they are sent in separate requests.
func (e *Cryptocom) subscribeMsgs(method string, keys []string) []map[string]interface{} {
	var books, others []string
	for _, k := range keys {
		if kind, _ := banexg.ParseWsKey(k); kind == keyBook {
			books = append(books, channelOf(k))
		} else {
			others = append(others, channelOf(k))
		}
	}
	var msgs []map[string]interface{}
	build := func(chans []string, extra map[string]interface{}) {
		for i := 0; i < len(chans); i += wsSubBatch {
			params := map[string]interface{}{"channels": chans[i:min(i+wsSubBatch, len(chans))]}
			if method == wsMethodSub {
				for k, v := range extra {
					params[k] = v
				}
			}
			_, req := e.rpc(method, params)
			msgs = append(msgs, req)
		}
	}
	build(others, nil)
	build(books, map[string]interface{}{"book_subscription_type": "SNAPSHOT_AND_UPDATE", "book_update_frequency": wsBookFreqMs})
	return msgs
}

func (e *Cryptocom) writeSubs(client *banexg.WsClient, connID int, keys []string, recovery bool) *errs.Error {
	conn, err := client.AddSubs(connID, keys)
	if err != nil {
		return err
	}
	e.settle(client, recovery)
	write := func(req map[string]interface{}, info *banexg.WsJobInfo) *errs.Error {
		if recovery {
			return client.WriteRecoveryFor(conn, 0, req, info)
		}
		return client.Write(conn, req, info)
	}
	var pub, priv []string
	for _, k := range keys {
		if isPrivateKey(k) {
			priv = append(priv, k)
		} else {
			pub = append(pub, k)
		}
	}
	for _, req := range e.subscribeMsgs(wsMethodSub, pub) {
		if err := write(req, nil); err != nil {
			return err
		}
	}
	if len(priv) == 0 {
		return nil
	}
	// private channels need an authenticated session: subscribe once the auth response arrived
	id, auth, err := e.authRequest(client.AccName)
	if err != nil {
		return err
	}
	onAuth := func(c *banexg.WsClient, msg map[string]string, _ *banexg.WsJobInfo) {
		if msg["code"] != "0" {
			log.Error("cryptocom ws auth fail", zap.String("acc", c.AccName), zap.String("code", msg["code"]), zap.String("msg", msg["message"]))
			return
		}
		for _, req := range e.subscribeMsgs(wsMethodSub, priv) {
			if err := c.Write(conn, req, nil); err != nil {
				log.Error("cryptocom ws subscribe fail", zap.String("err", err.Short()))
			}
		}
	}
	return write(auth, &banexg.WsJobInfo{ID: strconv.FormatInt(id, 10), Name: "auth", Method: onAuth})
}

func (e *Cryptocom) writeUnsubs(client *banexg.WsClient, byConn map[int][]string) *errs.Error {
	return banexg.WriteUnsubs(client, byConn, func(keys []string) ([]map[string]interface{}, *errs.Error) {
		return e.subscribeMsgs(wsMethodUnsub, keys), nil
	})
}

// watch subscribes keys and returns the shared output channel.
func watch[T any](e *Cryptocom, host, accName, outName string, keys, refs []string, params map[string]interface{}, dumpName string) (chan T, *errs.Error) {
	client, err := e.getWsClient(host, accName)
	if err != nil {
		return nil, err
	}
	if err = e.writeSubs(client, 0, keys, false); err != nil {
		return nil, err
	}
	return banexg.WatchChan[T](e.Exchange, client, outName, dumpName, refs, params), nil
}

// unwatch unsubscribes the keys of a kind whose first payload item is one of ids.
func (e *Cryptocom) unwatch(kind, outName string, ids []string) *errs.Error {
	client, err := e.getWsClient(HostWsMarket, "")
	if err != nil {
		return err
	}
	if err = e.writeUnsubs(client, banexg.MatchSubIds(client, kind, ids)); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix(outName), ids...)
	return nil
}

func marketKeys(kind string, markets []*banexg.Market, payload ...string) (keys, ids []string) {
	keys, ids = make([]string, len(markets)), make([]string, len(markets))
	for i, m := range markets {
		keys[i], ids[i] = banexg.WsKey(kind, append([]string{m.ID}, payload...)...), m.ID
	}
	return keys, ids
}

func (e *Cryptocom) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(HostWsMarket, "")
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, m := range markets {
		limits[m.ID] = limit
	}
	lock.Unlock()
	keys, _ := marketKeys(keyBook, markets, strconv.Itoa(bookDepth(limit)))
	return watch[*banexg.OrderBook](e, HostWsMarket, "", "book", keys, symbols, params, "WatchOrderBooks")
}

func (e *Cryptocom) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	_, ids := marketKeys(keyBook, markets)
	return e.unwatch(keyBook, "book", ids)
}

func (e *Cryptocom) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	keys, _ := marketKeys(keyTrade, markets)
	return watch[*banexg.Trade](e, HostWsMarket, "", "trades", keys, symbols, params, "WatchTrades")
}

func (e *Cryptocom) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	_, ids := marketKeys(keyTrade, markets)
	return e.unwatch(keyTrade, "trades", ids)
}

// candleKeys builds candle keys [id, period] and the output refs "symbol@timeframe".
func (e *Cryptocom) candleKeys(jobs [][2]string) (keys, refs []string, err *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		symbols[i] = job[0]
	}
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, nil, err
	}
	for i, job := range jobs {
		period, ok := timeFrameMap[job[1]]
		if !ok {
			return nil, nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "cryptocom does not support timeframe %q", job[1])
		}
		keys = append(keys, banexg.WsKey(keyCandle, markets[i].ID, period))
		refs = append(refs, job[0]+"@"+job[1])
	}
	return keys, refs, nil
}

func (e *Cryptocom) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, HostWsMarket, "", "candle", keys, refs, params, "WatchOHLCVs")
}

func (e *Cryptocom) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return err
	}
	client, err := e.getWsClient(HostWsMarket, "")
	if err != nil {
		return err
	}
	set := banexg.BuildSymbolSet(keys)
	byConn := banexg.MatchSubKeys(client, keyCandle, func(p []string) bool {
		_, ok := set[banexg.WsKey(keyCandle, p...)]
		return ok
	})
	if err = e.writeUnsubs(client, byConn); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix("candle"), refs...)
	return nil
}

// WatchMarkPrices streams mark prices (mark.* channels) of perpetuals and futures.
func (e *Cryptocom) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	for _, m := range markets {
		if m.Spot {
			return nil, errs.NewMsg(errs.CodeNotSupport, "spot has no mark price")
		}
	}
	keys, _ := marketKeys(keyMark, markets)
	return watch[map[string]float64](e, HostWsMarket, "", "markPrice", keys, []string{"markPrice"}, params, "WatchMarkPrices")
}

func (e *Cryptocom) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	_, ids := marketKeys(keyMark, markets)
	return e.unwatch(keyMark, "markPrice", ids)
}

func (e *Cryptocom) accName(params map[string]interface{}) (string, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return "", err
	}
	return acc.Name, nil
}

// WatchMyTrades streams the account fills (user.trade), all instruments or params symbol.
func (e *Cryptocom) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	key := banexg.WsKey(keyMyTrade)
	if symbol := utils.PopMapVal(args, banexg.ParamSymbol, ""); symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		key = banexg.WsKey(keyMyTrade, m.ID)
	}
	accName, err := e.accName(args)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.MyTrade](e, HostWsUser, accName, "mytrades", []string{key}, []string{"account"}, args, "WatchMyTrades")
}

// WatchBalance streams user.balance updates; the current balance is pushed first.
func (e *Cryptocom) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	accName, err := e.accName(args)
	if err != nil {
		return nil, err
	}
	bal, err := e.FetchBalance(args)
	if err != nil {
		return nil, err
	}
	out, err := watch[*banexg.Balances](e, HostWsUser, accName, "balance", []string{banexg.WsKey(keyBalance)}, []string{"account"}, args, "WatchBalance")
	if err != nil {
		return nil, err
	}
	select {
	case out <- bal:
	default:
	}
	return out, nil
}

func makeHandleWsReCon(e *Cryptocom) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		keys := client.GetSubKeys(connID)
		if len(keys) == 0 {
			return nil
		}
		return e.writeSubs(client, connID, keys, true)
	}
}

// wsMsg is any websocket frame: a response, a push or a heartbeat request.
type wsMsg struct {
	ID      utils.Str `json:"id"`
	Method  string    `json:"method"`
	Code    utils.Num `json:"code"`
	Message string    `json:"message"`
	Result  struct {
		Instrument string          `json:"instrument_name"`
		Channel    string          `json:"channel"`
		Interval   string          `json:"interval"`
		Depth      utils.Num       `json:"depth"`
		Data       json.RawMessage `json:"data"`
	} `json:"result"`
}

func makeHandleWsMsg(e *Cryptocom) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsMsg
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		if msg.Method == wsMethodBeat {
			e.answerHeartbeat(client, msg.ID)
			return
		}
		if msg.Code != 0 {
			log.Error("cryptocom ws error", zap.String("method", msg.Method), zap.Int("code", int(msg.Code)), zap.String("msg", msg.Message))
			return
		}
		data := msg.Result.Data
		if len(data) == 0 {
			return // acknowledgements of subscribe/unsubscribe/auth
		}
		live := msg.ID == "-1" // other ids carry the initial snapshot of a subscription
		var err *errs.Error
		switch ch := msg.Result.Channel; {
		case ch == wsChanBook || ch == wsChanBook+".update":
			err = e.handleWsBook(client, &msg, ch == wsChanBook)
		case ch == wsChanTrade && live:
			err = e.handleWsTrades(client, &msg)
		case ch == wsChanCandle && live:
			err = e.handleWsCandle(client, &msg)
		case ch == wsChanMark:
			err = e.handleWsMark(client, &msg)
		case ch == wsChanMyTrade && live:
			err = e.handleWsMyTrades(client, data)
		case ch == wsChanBalance:
			err = e.handleWsBalance(client, data)
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("channel", msg.Result.Channel), zap.String("err", err.Short()))
		}
	}
}

// answerHeartbeat replies to the server heartbeat (every 30s, answer within 5s), which keeps the connection open.
func (e *Cryptocom) answerHeartbeat(client *banexg.WsClient, id utils.Str) {
	req := map[string]interface{}{"id": json.RawMessage(id), "method": wsMethodBeatOk}
	conns, lock := client.LockConns()
	defer lock.Unlock()
	for _, conn := range conns {
		if err := client.Write(conn, req, nil); err != nil {
			log.Warn("cryptocom heartbeat reply fail", zap.String("err", err.Short()))
		}
	}
}

// wsBookDelta is an incremental book push: the changed levels (size 0 removes a level), its sequence u and the
// previous sequence pu.
type wsBookDelta struct {
	Update struct {
		Asks [][]utils.Num `json:"asks"`
		Bids [][]utils.Num `json:"bids"`
	} `json:"update"`
	Time utils.Num `json:"t"`
	Seq  utils.Num `json:"u"`
	Prev utils.Num `json:"pu"`
}

// applyBook advances the local book. A snapshot replaces it; a delta must continue the stored sequence
// (pu == last u), otherwise ok is false and the book must be resubscribed.
func (e *Cryptocom) applyBook(market *banexg.Market, snap *BookRsp, delta *wsBookDelta, limit, depth int) (book *banexg.OrderBook, ok bool) {
	e.OdBookLock.Lock()
	defer e.OdBookLock.Unlock()
	if snap != nil {
		book = newBook(market, int64(snap.Time), int64(snap.Seq), bookLevels(snap.Asks), bookLevels(snap.Bids), limit, depth)
		book.Asks.Depth, book.Bids.Depth = bookDepthKept, bookDepthKept
		e.OrderBooks[market.Symbol] = book
		return book, true
	}
	book = e.OrderBooks[market.Symbol]
	if book == nil || book.Nonce != int64(delta.Prev) {
		delete(e.OrderBooks, market.Symbol)
		return nil, false
	}
	book.Apply(bookLevels(delta.Update.Asks), bookLevels(delta.Update.Bids), int64(delta.Time), int64(delta.Seq))
	book.Limit = limit
	return book, true
}

func (e *Cryptocom) handleWsBook(client *banexg.WsClient, msg *wsMsg, isSnap bool) *errs.Error {
	market := e.MarketByID(msg.Result.Instrument, "")
	if market == nil {
		return nil
	}
	var rows []json.RawMessage
	if err := utils.UnmarshalTo(msg.Result.Data, &rows); err != nil || len(rows) == 0 {
		return err
	}
	limits, lock := client.LockOdBookLimits()
	limit := limits[market.ID]
	lock.Unlock()
	depth := int(msg.Result.Depth)
	var book *banexg.OrderBook
	ok := true
	for _, raw := range rows {
		if isSnap {
			snap, _, err := utils.DecodeItem[BookRsp](raw)
			if err != nil {
				return err
			}
			book, ok = e.applyBook(market, snap, nil, limit, depth)
		} else {
			delta, _, err := utils.DecodeItem[wsBookDelta](raw)
			if err != nil {
				return err
			}
			book, ok = e.applyBook(market, nil, delta, limit, depth)
		}
		if !ok {
			log.Warn("cryptocom order book gap, resubscribing", zap.String("symbol", market.Symbol))
			go e.resyncBook(client, market.ID)
			return nil
		}
	}
	client.SetSubsKeyStamp(banexg.WsKey(keyBook, market.ID, strconv.Itoa(depth)), bntp.UTCStamp())
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), book, true)
	return nil
}

// resyncBook unsubscribes and subscribes the book channel again: the server then sends a fresh snapshot.
func (e *Cryptocom) resyncBook(client *banexg.WsClient, id string) {
	byConn := banexg.MatchSubKeys(client, keyBook, func(p []string) bool { return p[0] == id })
	if err := e.writeUnsubs(client, byConn); err != nil {
		log.Error("cryptocom book resync unsubscribe fail", zap.String("err", err.Short()))
		return
	}
	for connID, keys := range byConn {
		if err := e.writeSubs(client, connID, keys, false); err != nil {
			log.Error("cryptocom book resync subscribe fail", zap.String("err", err.Short()))
		}
	}
}

func (e *Cryptocom) handleWsTrades(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	items, infos, err := utils.DecodeList[TradeRsp](msg.Result.Data)
	if err != nil {
		return err
	}
	chanKey := client.Prefix("trades")
	for i, t := range items {
		market := e.MarketByID(t.Instrument, "")
		if market == nil {
			continue
		}
		client.SetSubsKeyStamp(banexg.WsKey(keyTrade, t.Instrument), bntp.UTCStamp())
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.Trade{
			ID: string(t.ID), Symbol: market.Symbol, Side: strings.ToLower(t.Side), Amount: float64(t.Quantity),
			Price: float64(t.Price), Cost: float64(t.Quantity * t.Price), Timestamp: int64(t.Time), Info: infos[i],
		}, true)
	}
	return nil
}

func (e *Cryptocom) handleWsCandle(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	market := e.MarketByID(msg.Result.Instrument, "")
	if market == nil {
		return nil
	}
	items, _, err := utils.DecodeList[CandleRsp](msg.Result.Data)
	if err != nil {
		return err
	}
	tf := msg.Result.Interval
	for k, v := range timeFrameMap {
		if v == tf {
			tf = k
		}
	}
	client.SetSubsKeyStamp(banexg.WsKey(keyCandle, market.ID, msg.Result.Interval), bntp.UTCStamp())
	for _, c := range items {
		banexg.WriteOutChan(e.Exchange, client.Prefix("candle"), &banexg.PairTFKline{
			Kline: *newKline(c), Symbol: market.Symbol, TimeFrame: tf}, true)
	}
	return nil
}

func (e *Cryptocom) handleWsMark(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	market := e.MarketByID(msg.Result.Instrument, "")
	if market == nil {
		return nil
	}
	items, _, err := utils.DecodeList[ValueRsp](msg.Result.Data)
	if err != nil || len(items) == 0 {
		return err
	}
	mark := float64(items[len(items)-1].Value)
	if mark <= 0 {
		return nil
	}
	e.MarkPriceLock.Lock()
	if e.MarkPrices[market.Type] == nil {
		e.MarkPrices[market.Type] = map[string]float64{}
	}
	e.MarkPrices[market.Type][market.Symbol] = mark
	e.MarkPriceLock.Unlock()
	client.SetSubsKeyStamp(banexg.WsKey(keyMark, market.ID), bntp.UTCStamp())
	banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), map[string]float64{market.Symbol: mark}, true)
	return nil
}

func (e *Cryptocom) handleWsMyTrades(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, infos, err := utils.DecodeList[MyTradeRsp](raw)
	if err != nil {
		return err
	}
	chanKey := client.Prefix("mytrades")
	for i, t := range items {
		banexg.WriteOutChan(e.Exchange, chanKey, e.parseMyTrade(t, infos[i]), true)
	}
	return nil
}

func (e *Cryptocom) handleWsBalance(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, infos, err := utils.DecodeList[BalanceRsp](raw)
	if err != nil {
		return err
	}
	for i, b := range items {
		banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), parseBalance(b, infos[i]), true)
	}
	return nil
}
