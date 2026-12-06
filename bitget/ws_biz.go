package bitget

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"github.com/sasha-s/go-deadlock"
	"go.uber.org/zap"
)

const (
	wsPublic  = "public"
	wsPrivate = "private"
	wsDefault = "default" // instId / coin that selects every instrument of a private channel
)

// wsMsg is the envelope of every Bitget v2 ws message.
type wsMsg struct {
	Event  string                 `json:"event"`
	Code   numStr                 `json:"code"`
	Msg    string                 `json:"msg"`
	Action string                 `json:"action"`
	Arg    map[string]interface{} `json:"arg"`
	Data   []interface{}          `json:"data"`
}

// wsKey identifies a subscription: channel:instType:instId (account channel: coin instead of instId).
func wsKey(channel, instType, id string) string {
	return channel + ":" + instType + ":" + id
}

func wsArgOf(key string) map[string]interface{} {
	parts := strings.SplitN(key, ":", 3)
	if len(parts) < 3 {
		return map[string]interface{}{"channel": key}
	}
	idKey := "instId"
	if parts[0] == WsChanAccount {
		idKey = "coin"
	}
	return map[string]interface{}{"instType": parts[1], "channel": parts[0], idKey: parts[2]}
}

func (e *Bitget) getWsClient(kind, accName string) (*banexg.WsClient, *errs.Error) {
	hostKey := HostWsPublic
	if kind == wsPrivate {
		hostKey = HostWsPrivate
	}
	return e.GetClient(e.GetHost(hostKey), kind, accName)
}

func wsOpRequest(op string, keys []string) map[string]interface{} {
	args := make([]map[string]interface{}, len(keys))
	for i, key := range keys {
		args[i] = wsArgOf(key)
	}
	return map[string]interface{}{"op": op, "args": args}
}

// writeWsKeys subscribes/unsubscribes keys; recovery writes are used while restoring after a reconnect.
func (e *Bitget) writeWsKeys(client *banexg.WsClient, connID int, isSub bool, keys []string, recovery bool, generation uint64) *errs.Error {
	if !isSub {
		return e.unsubWsKeys(client, keys)
	}
	_, conn := client.UpdateSubs(connID, true, keys)
	if conn == nil {
		return errs.NewMsg(errs.CodeRunTime, "get ws conn fail")
	}
	req := wsOpRequest("subscribe", keys)
	if recovery {
		return client.WriteRecoveryFor(conn, generation, req, nil)
	}
	return client.Write(conn, req, nil)
}

// unsubWsKeys unsubscribes on the connections that carry the keys (UpdateSubs does not return them).
func (e *Bitget) unsubWsKeys(client *banexg.WsClient, keys []string) *errs.Error {
	conns, lock := client.LockConns()
	connMap := make(map[int]*banexg.AsyncConn, len(conns))
	for id, conn := range conns {
		connMap[id] = conn
	}
	lock.Unlock()
	byConn := make(map[int][]string)
	for id := range connMap {
		subbed := make(map[string]bool)
		for _, key := range client.GetSubKeys(id) {
			subbed[key] = true
		}
		for _, key := range keys {
			if subbed[key] {
				byConn[id] = append(byConn[id], key)
			}
		}
	}
	client.UpdateSubs(0, false, keys)
	for id, ks := range byConn {
		if err := client.Write(connMap[id], wsOpRequest("unsubscribe", ks), nil); err != nil {
			return err
		}
	}
	return nil
}

// loginRequest builds the login op: sign = base64(hmac_sha256(secret, timestamp + "GET" + "/user/verify")).
func loginRequest(creds *banexg.Credential, timestamp string) (map[string]interface{}, *errs.Error) {
	sign, err := utils.Signature(timestamp+"GET/user/verify", creds.Secret, "hmac", "sha256", "base64")
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"op": "login", "args": []map[string]interface{}{{
		"apiKey": creds.ApiKey, "passphrase": creds.Password, "timestamp": timestamp, "sign": sign,
	}}}, nil
}

func (e *Bitget) writeWsLogin(client *banexg.WsClient, acc *banexg.Account, connID int, recovery bool, generation uint64) *errs.Error {
	_, creds, err := e.GetAccountCreds(acc.Name)
	if err != nil {
		return err
	}
	req, err := loginRequest(creds, strconv.FormatInt(time.Now().Unix(), 10))
	if err != nil {
		return err
	}
	_, conn := client.UpdateSubs(connID, true, []string{})
	if conn == nil {
		return errs.NewMsg(errs.CodeRunTime, "get ws conn fail")
	}
	if recovery {
		return client.WriteRecoveryFor(conn, generation, req, nil)
	}
	return client.Write(conn, req, nil)
}

// wsLogin logs the private client in once and waits for the result; concurrent callers share it.
func (e *Bitget) wsLogin(client *banexg.WsClient, acc *banexg.Account) *errs.Error {
	e.WsAuthLock.Lock()
	if e.WsAuthed[client.Key] {
		e.WsAuthLock.Unlock()
		return nil
	}
	if doneCh, waiting := e.WsAuthDone[client.Key]; waiting {
		e.WsAuthLock.Unlock()
		select {
		case authErr := <-doneCh:
			select { // hand the result to the other waiters
			case doneCh <- authErr:
			default:
			}
			return authErr
		case <-time.After(10 * time.Second):
			return errs.NewMsg(errs.CodeTimeout, "ws login timeout (waiting)")
		}
	}
	doneCh := make(chan *errs.Error, 10)
	e.WsAuthDone[client.Key] = doneCh
	e.WsAuthLock.Unlock()
	clean := func() {
		e.WsAuthLock.Lock()
		delete(e.WsAuthDone, client.Key)
		e.WsAuthLock.Unlock()
	}
	if err := e.writeWsLogin(client, acc, 0, false, 0); err != nil {
		clean()
		return err
	}
	select {
	case authErr := <-doneCh:
		go func() { // keep the channel briefly for other waiters
			time.Sleep(500 * time.Millisecond)
			clean()
		}()
		return authErr
	case <-time.After(10 * time.Second):
		clean()
		return errs.NewMsg(errs.CodeTimeout, "ws login timeout")
	}
}

func (e *Bitget) getAuthClient(params map[string]interface{}) (*banexg.WsClient, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(wsPrivate, acc.Name)
	if err != nil {
		return nil, err
	}
	return client, e.wsLogin(client, acc)
}

func makeHandleWsReCon(e *Bitget) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		if client == nil {
			return nil
		}
		keys := client.GetSubKeys(connID)
		if client.MarketType == wsPrivate {
			generation := client.DeferConnReady(connID)
			e.WsAuthLock.Lock()
			delete(e.WsAuthed, client.Key)
			e.WsPendingRecons[client.Key] = &WsPendingRecon{Client: client, ConnID: connID, Generation: generation, Keys: keys}
			e.WsAuthLock.Unlock()
			acc, err := e.GetAccount(client.AccName)
			if err != nil {
				return err
			}
			// subscriptions are restored by the message handler once the login succeeded
			return e.writeWsLogin(client, acc, connID, true, generation)
		}
		if len(keys) == 0 {
			return nil
		}
		return e.writeWsKeys(client, connID, true, keys, true, 0)
	}
}

func makeHandleWsMsg(e *Bitget) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg wsMsg
		if err := utils.UnmarshalString(item.Text, &msg, utils.JsonNumDefault); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		switch msg.Event {
		case "login":
			e.onWsLogin(client, &msg)
			return
		case "error":
			log.Error("ws event error", zap.String("code", string(msg.Code)), zap.String("msg", msg.Msg))
			e.failWsLogin(client, errs.NewMsg(errs.CodeUnauthorized, "ws error %s: %s", string(msg.Code), msg.Msg))
			return
		case "subscribe", "unsubscribe":
			return
		}
		channel := fmt.Sprint(msg.Arg["channel"])
		switch {
		case strings.HasPrefix(channel, WsChanBooks):
			e.handleWsBooks(client, &msg, channel)
		case channel == WsChanTrade:
			e.handleWsTrades(client, &msg)
		case channel == WsChanTicker:
			e.handleWsTickers(client, &msg)
		case strings.HasPrefix(channel, WsChanCandle):
			e.handleWsCandles(client, &msg, channel)
		case channel == WsChanAccount:
			e.handleWsAccount(client, &msg)
		case channel == WsChanPosition:
			e.handleWsPositions(client, &msg)
		case channel == WsChanOrders:
			e.handleWsOrders(client, &msg)
		default:
			if channel != "" {
				log.Debug("unhandled ws channel", zap.String("channel", channel))
			}
		}
	}
}

// onWsLogin completes a pending login and restores the subscriptions after a reconnect login.
func (e *Bitget) onWsLogin(client *banexg.WsClient, msg *wsMsg) {
	ok := msg.Code == "0" || msg.Code == ""
	e.WsAuthLock.Lock()
	if ok {
		e.WsAuthed[client.Key] = true
	}
	recon := e.WsPendingRecons[client.Key]
	delete(e.WsPendingRecons, client.Key)
	if ch, has := e.WsAuthDone[client.Key]; has {
		if ok {
			ch <- nil
		} else {
			ch <- errs.NewMsg(errs.CodeUnauthorized, "ws login failed: %s", msg.Msg)
		}
	}
	e.WsAuthLock.Unlock()
	if recon == nil {
		return
	}
	if !ok {
		recon.Client.FailConn(recon.ConnID, recon.Generation, true)
	} else if len(recon.Keys) > 0 {
		if err := e.writeWsKeys(recon.Client, recon.ConnID, true, recon.Keys, true, recon.Generation); err != nil {
			log.Error("restore subscriptions failed", zap.Error(err))
			recon.Client.FailConn(recon.ConnID, recon.Generation, false)
			return
		}
		recon.Client.MarkConnReady(recon.ConnID, recon.Generation)
	} else {
		recon.Client.MarkConnReady(recon.ConnID, recon.Generation)
	}
}

// failWsLogin fails a pending login when the server answered with an error event.
func (e *Bitget) failWsLogin(client *banexg.WsClient, err *errs.Error) {
	e.WsAuthLock.Lock()
	recon := e.WsPendingRecons[client.Key]
	ch, waiting := e.WsAuthDone[client.Key]
	if waiting {
		ch <- err
	} else if recon != nil && !e.WsAuthed[client.Key] {
		delete(e.WsPendingRecons, client.Key)
	} else {
		recon = nil
	}
	e.WsAuthLock.Unlock()
	if recon != nil && !waiting {
		recon.Client.FailConn(recon.ConnID, recon.Generation, true)
	}
}

/*
makeCheckWsTimeout starts the keepalive: Bitget closes connections that stay silent for 30s,
so every connection gets a raw "ping" text frame (answered with "pong") periodically.
*/
func makeCheckWsTimeout(e *Bitget) func() {
	pingData := []byte("ping")
	return func() {
		for e.WaitWsCheck(20 * time.Second) {
			for _, client := range e.WSClientSnapshot() {
				conns, lock := client.LockConns()
				for _, conn := range conns {
					if err := client.WriteRaw(conn, pingData); err != nil {
						log.Warn("send ping fail", zap.String("url", client.LogURL), zap.Int("conn", conn.GetID()), zap.Error(err))
					}
				}
				lock.Unlock()
			}
		}
	}
}

// ---------------------------------- public channels ----------------------------------

// symbolKeys resolves symbols to the subscription keys of one channel.
func (e *Bitget) symbolKeys(symbols []string, channelOf func(*banexg.Market) string) ([]string, *errs.Error) {
	keys := make([]string, 0, len(symbols))
	for _, sym := range symbols {
		market, err := e.GetMarket(sym)
		if err != nil {
			return nil, err
		}
		keys = append(keys, wsKey(channelOf(market), instTypeOf(market), market.ID))
	}
	return keys, nil
}

// subscribePublic (un)subscribes public keys and, when watching, returns the client.
func (e *Bitget) subscribePublic(isSub bool, symbols []string, channelOf func(*banexg.Market) string) (*banexg.WsClient, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	keys, err := e.symbolKeys(symbols, channelOf)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(wsPublic, "")
	if err != nil {
		return nil, err
	}
	return client, e.writeWsKeys(client, 0, isSub, keys, false, 0)
}

func constChannel(name string) func(*banexg.Market) string {
	return func(*banexg.Market) string { return name }
}

// bookChannel picks the depth channel: books1/books5/books15 push full snapshots, books is incremental.
func bookChannel(limit int) string {
	for _, n := range []int{1, 5, 15} {
		if limit > 0 && limit <= n {
			return WsChanBooks + strconv.Itoa(n)
		}
	}
	return WsChanBooks
}

func (e *Bitget) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	client, err := e.subscribePublic(true, symbols, constChannel(bookChannel(limit)))
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, sym := range symbols {
		limits[sym] = limit
	}
	lock.Unlock()
	chanKey := client.Prefix("books")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, n) }, params)
	e.AddWsChanRefs(chanKey, symbols...)
	e.DumpWS("WatchOrderBooks", symbols)
	return out, nil
}

func (e *Bitget) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	client, err := e.getWsClient(wsPublic, "")
	if err != nil {
		return err
	}
	limits, lock := client.LockOdBookLimits()
	used := make(map[string]int, len(symbols))
	for _, sym := range symbols {
		used[sym] = limits[sym]
		delete(limits, sym)
	}
	lock.Unlock()
	channelOf := func(m *banexg.Market) string { return bookChannel(used[m.Symbol]) }
	if _, err := e.subscribePublic(false, symbols, channelOf); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix("books"), symbols...)
	return nil
}

func (e *Bitget) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	client, err := e.subscribePublic(true, symbols, constChannel(WsChanTrade))
	if err != nil {
		return nil, err
	}
	chanKey := client.Prefix("trades")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan *banexg.Trade { return make(chan *banexg.Trade, n) }, params)
	e.AddWsChanRefs(chanKey, symbols...)
	e.DumpWS("WatchTrades", symbols)
	return out, nil
}

func (e *Bitget) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	client, err := e.subscribePublic(false, symbols, constChannel(WsChanTrade))
	if err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix("trades"), symbols...)
	return nil
}

// WatchMarkPrices streams the mark price of contracts (the futures ticker channel carries it);
// spot symbols report the last price.
func (e *Bitget) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	client, err := e.subscribePublic(true, symbols, constChannel(WsChanTicker))
	if err != nil {
		return nil, err
	}
	chanKey := client.Prefix("markPrice")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan map[string]float64 { return make(chan map[string]float64, n) }, params)
	e.AddWsChanRefs(chanKey, "markPrice")
	e.DumpWS("WatchMarkPrices", symbols)
	return out, nil
}

func (e *Bitget) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	client, err := e.subscribePublic(false, symbols, constChannel(WsChanTicker))
	if err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix("markPrice"), "markPrice")
	return nil
}

// candleChannel returns the ws channel of a timeframe (the ws channels also serve 3m, unlike REST).
func candleChannel(timeframe string) (string, *errs.Error) {
	tf, ok := timeFrameMap[timeframe]
	if !ok {
		return "", errs.NewMsg(errs.CodeInvalidTimeFrame, "invalid timeframe for bitget ws: %s", timeframe)
	}
	return WsChanCandle + tf, nil
}

func (e *Bitget) watchCandles(isSub bool, jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	if len(jobs) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "jobs required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(jobs))
	refs := make([]string, 0, len(jobs))
	for _, job := range jobs {
		market, err := e.GetMarket(job[0])
		if err != nil {
			return nil, err
		}
		channel, err := candleChannel(job[1])
		if err != nil {
			return nil, err
		}
		keys = append(keys, wsKey(channel, instTypeOf(market), market.ID))
		refs = append(refs, job[0]+"@"+job[1])
	}
	client, err := e.getWsClient(wsPublic, "")
	if err != nil {
		return nil, err
	}
	if err := e.writeWsKeys(client, 0, isSub, keys, false, 0); err != nil {
		return nil, err
	}
	chanKey := client.Prefix("candle")
	if !isSub {
		e.DelWsChanRefs(chanKey, refs...)
		return nil, nil
	}
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan *banexg.PairTFKline { return make(chan *banexg.PairTFKline, n) }, params)
	e.AddWsChanRefs(chanKey, refs...)
	e.DumpWS("WatchOHLCVs", jobs)
	return out, nil
}

func (e *Bitget) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	return e.watchCandles(true, jobs, params)
}

func (e *Bitget) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	_, err := e.watchCandles(false, jobs, nil)
	return err
}

// ---------------------------------- public handlers ----------------------------------

// wsMarket resolves the market of a message arg (instType picks spot vs contract for shared ids).
func (e *Bitget) wsMarket(arg map[string]interface{}, instId string) (*banexg.Market, string) {
	instType := fmt.Sprint(arg["instType"])
	return e.marketOf(instId, marketTypeOfProduct(strings.ToLower(instType))), instType
}

func (m *wsMsg) argInstId() string {
	if id, ok := m.Arg["instId"].(string); ok {
		return id
	}
	return ""
}

// WsBook is the data item of the books channels.
type WsBook struct {
	Asks [][]numStr `json:"asks"`
	Bids [][]numStr `json:"bids"`
	Ts   string     `json:"ts"`
}

func (e *Bitget) handleWsBooks(client *banexg.WsClient, msg *wsMsg, channel string) {
	market, instType := e.wsMarket(msg.Arg, msg.argInstId())
	if market == nil {
		return
	}
	items, err := decodeResult[WsBook](itemMaps(msg.Data))
	if err != nil {
		log.Error("ws books decode fail", zap.Error(err))
		return
	}
	client.SetSubsKeyStamp(wsKey(channel, instType, market.ID), bntp.UTCStamp())
	chanKey := client.Prefix("books")
	for i := range items {
		asks, bids := parseBookSide(items[i].Asks, 0), parseBookSide(items[i].Bids, 0)
		book := e.applyWsBook(client, market.Symbol, channel, msg.Action, asks, bids, parseInt(items[i].Ts))
		if book != nil {
			banexg.WriteOutChan(e.Exchange, chanKey, book, true)
		}
	}
}

// applyWsBook replaces the book on snapshots (and on books1/5/15 which always push snapshots) or
// applies the deltas of the incremental books channel; deltas without a local snapshot are skipped.
func (e *Bitget) applyWsBook(client *banexg.WsClient, symbol, channel, action string, asks, bids [][2]float64, ts int64) *banexg.OrderBook {
	e.OdBookLock.Lock()
	defer e.OdBookLock.Unlock()
	book, ok := e.OrderBooks[symbol]
	if action == "snapshot" || channel != WsChanBooks || !ok {
		if action != "snapshot" && channel == WsChanBooks {
			return nil
		}
		limits, lock := client.LockOdBookLimits()
		depth := limits[symbol]
		lock.Unlock()
		if depth <= 0 {
			depth = max(len(asks), len(bids), 200)
		}
		book = &banexg.OrderBook{
			Symbol: symbol, TimeStamp: ts, Limit: depth, Cache: make([]map[string]string, 0),
			Asks: banexg.NewOdBookSide(false, depth, asks), Bids: banexg.NewOdBookSide(true, depth, bids),
		}
		e.OrderBooks[symbol] = book
		return book
	}
	book.Asks.Update(asks)
	book.Bids.Update(bids)
	book.TimeStamp = ts
	return book
}

// WsTrade is the data item of the trade channel.
type WsTrade struct {
	Ts      string `json:"ts"`
	Price   string `json:"price"`
	Size    string `json:"size"`
	Side    string `json:"side"`
	TradeId string `json:"tradeId"`
}

func (e *Bitget) handleWsTrades(client *banexg.WsClient, msg *wsMsg) {
	market, instType := e.wsMarket(msg.Arg, msg.argInstId())
	if market == nil || msg.Action == "snapshot" { // the snapshot is history, not live trades
		return
	}
	items, raws, err := decodeItems[WsTrade](msg.Data)
	if err != nil {
		log.Error("ws trades decode fail", zap.Error(err))
		return
	}
	client.SetSubsKeyStamp(wsKey(WsChanTrade, instType, market.ID), bntp.UTCStamp())
	chanKey := client.Prefix("trades")
	for i, it := range items {
		price, size := parseFloat(it.Price), parseFloat(it.Size)
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.Trade{
			ID: it.TradeId, Symbol: market.Symbol, Price: price, Amount: size, Cost: price * size,
			Timestamp: parseInt(it.Ts), Side: strings.ToLower(it.Side), Info: raws[i],
		}, true)
	}
}

func (e *Bitget) handleWsTickers(client *banexg.WsClient, msg *wsMsg) {
	items, _, err := decodeItems[Ticker](msg.Data)
	if err != nil || len(items) == 0 {
		return
	}
	result := map[string]float64{}
	e.MarkPriceLock.Lock()
	for _, it := range items {
		id := it.Symbol
		if id == "" {
			id = msg.argInstId()
		}
		market, instType := e.wsMarket(msg.Arg, id)
		if market == nil {
			continue
		}
		price := parseFloat(it.MarkPrice)
		if price == 0 {
			price = parseFloat(it.LastPr)
		}
		if e.MarkPrices[market.Type] == nil {
			e.MarkPrices[market.Type] = map[string]float64{}
		}
		e.MarkPrices[market.Type][market.Symbol] = price
		result[market.Symbol] = price
		client.SetSubsKeyStamp(wsKey(WsChanTicker, instType, market.ID), bntp.UTCStamp())
	}
	e.MarkPriceLock.Unlock()
	if len(result) > 0 {
		banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), result, true)
	}
}

func (e *Bitget) handleWsCandles(client *banexg.WsClient, msg *wsMsg, channel string) {
	market, instType := e.wsMarket(msg.Arg, msg.argInstId())
	if market == nil {
		return
	}
	tf := ""
	for name, gran := range timeFrameMap {
		if WsChanCandle+gran == channel {
			tf = name
		}
	}
	rows := make([][]string, 0, len(msg.Data))
	for _, row := range msg.Data {
		if cells, ok := row.([]interface{}); ok {
			strs := make([]string, len(cells))
			for i, c := range cells {
				strs[i] = fmt.Sprint(c)
			}
			rows = append(rows, strs)
		}
	}
	client.SetSubsKeyStamp(wsKey(channel, instType, market.ID), bntp.UTCStamp())
	chanKey := client.Prefix("candle")
	for _, kline := range parseOHLCV(rows) {
		banexg.WriteOutChan(e.Exchange, chanKey, &banexg.PairTFKline{Symbol: market.Symbol, TimeFrame: tf, Kline: *kline}, true)
	}
}

// ---------------------------------- private channels ----------------------------------

// privateInstTypes resolves the instTypes of private subscriptions: raw param instType, else the market type.
func (e *Bitget) privateInstTypes(args map[string]interface{}) ([]string, *errs.Error) {
	if it := utils.PopMapVal(args, "instType", ""); it != "" {
		return []string{it}, nil
	}
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot || marketType == banexg.MarketMargin {
		return []string{InstTypeSpot}, nil
	}
	pts := e.argProductTypes(args, marketType)
	for i, pt := range pts {
		pts[i] = strings.ToUpper(pt)
	}
	return pts, nil
}

func (e *Bitget) subscribePrivate(params map[string]interface{}, channel string) (*banexg.WsClient, *errs.Error) {
	args := utils.SafeParams(params)
	instTypes, err := e.privateInstTypes(args)
	if err != nil {
		return nil, err
	}
	client, err := e.getAuthClient(args)
	if err != nil {
		return nil, err
	}
	id := utils.PopMapVal(args, banexg.ParamSymbol, wsDefault)
	if id != wsDefault && channel == WsChanOrders {
		market, err := e.GetMarket(id)
		if err != nil {
			return nil, err
		}
		id, instTypes = market.ID, []string{instTypeOf(market)}
	} else {
		id = wsDefault
	}
	keys := make([]string, len(instTypes))
	for i, it := range instTypes {
		keys[i] = wsKey(channel, it, id)
	}
	return client, e.writeWsKeys(client, 0, true, keys, false, 0)
}

func (e *Bitget) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	client, err := e.subscribePrivate(params, WsChanAccount)
	if err != nil {
		return nil, err
	}
	chanKey := client.Prefix("balance")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan *banexg.Balances { return make(chan *banexg.Balances, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(chanKey, "account")
	e.DumpWS("WatchBalance", nil)
	return out, nil
}

func (e *Bitget) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	client, err := e.subscribePrivate(params, WsChanPosition)
	if err != nil {
		return nil, err
	}
	chanKey := client.Prefix("positions")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan []*banexg.Position { return make(chan []*banexg.Position, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(chanKey, "account")
	e.DumpWS("WatchPositions", nil)
	return out, nil
}

func (e *Bitget) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	client, err := e.subscribePrivate(params, WsChanOrders)
	if err != nil {
		return nil, err
	}
	chanKey := client.Prefix("mytrades")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(chanKey, "account")
	e.DumpWS("WatchMyTrades", nil)
	return out, nil
}

func (e *Bitget) handleWsAccount(client *banexg.WsClient, msg *wsMsg) {
	instType := fmt.Sprint(msg.Arg["instType"])
	bal := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for _, item := range itemMaps(msg.Data) {
		if instType == InstTypeSpot {
			arr, err := decodeResult[SpotAsset]([]map[string]interface{}{item})
			if err != nil {
				continue
			}
			code := e.SafeCurrencyCode(arr[0].Coin)
			free, used := parseFloat(arr[0].Available), parseFloat(arr[0].Frozen)+parseFloat(arr[0].Locked)
			bal.Assets[code] = &banexg.Asset{Code: code, Free: free, Used: used, Total: free + used}
			bal.TimeStamp = max(bal.TimeStamp, parseInt(arr[0].UTime))
		} else {
			arr, err := decodeResult[MixAccount]([]map[string]interface{}{item})
			if err != nil {
				continue
			}
			code := e.SafeCurrencyCode(arr[0].MarginCoin)
			free, used := parseFloat(arr[0].Available), parseFloat(arr[0].Locked)
			if used == 0 {
				used = parseFloat(getString(item, "frozen"))
			}
			total := parseFloat(arr[0].Equity)
			if total == 0 {
				total = free + used
			}
			bal.Assets[code] = &banexg.Asset{Code: code, Free: free, Used: used, Total: total, UPol: parseFloat(arr[0].UnrealizedPL)}
		}
	}
	if len(bal.Assets) == 0 {
		return
	}
	bal.Info = map[string]interface{}{"data": msg.Data}
	bal.Init()
	if acc, err := e.GetAccount(client.AccName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[client.MarketType] = bal
		acc.LockBalance.Unlock()
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), bal, true)
	client.SetSubsKeyStamp(wsKey(WsChanAccount, instType, wsDefault), bntp.UTCStamp())
}

func (e *Bitget) handleWsPositions(client *banexg.WsClient, msg *wsMsg) {
	instType := fmt.Sprint(msg.Arg["instType"])
	arr, raws, err := decodeItems[Position](msg.Data)
	if err != nil {
		log.Error("ws positions decode fail", zap.Error(err))
		return
	}
	marketType := marketTypeOfProduct(strings.ToLower(instType))
	positions := make([]*banexg.Position, 0, len(arr))
	for i := range arr {
		if pos := e.parsePosition(&arr[i], raws[i], marketType, true); pos != nil {
			positions = append(positions, pos)
		}
	}
	if len(positions) == 0 {
		return
	}
	if acc, err := e.GetAccount(client.AccName); err == nil {
		acc.LockPos.Lock()
		acc.MarPositions[client.MarketType] = positions
		acc.LockPos.Unlock()
		acc.LockLeverage.Lock()
		for _, pos := range positions {
			if pos.Leverage > 0 {
				acc.Leverages[pos.Symbol] = pos.Leverage
			}
		}
		acc.LockLeverage.Unlock()
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), positions, true)
	client.SetSubsKeyStamp(wsKey(WsChanPosition, instType, wsDefault), bntp.UTCStamp())
}

func (e *Bitget) handleWsOrders(client *banexg.WsClient, msg *wsMsg) {
	instType := fmt.Sprint(msg.Arg["instType"])
	marketType := marketTypeOfProduct(strings.ToLower(instType))
	items, raws, err := decodeItems[Order](msg.Data)
	if err != nil {
		log.Error("ws orders decode fail", zap.Error(err))
		return
	}
	chanKey := client.Prefix("mytrades")
	for i := range items {
		trade := e.parseWsMyTrade(&items[i], raws[i], marketType)
		if trade == nil {
			continue
		}
		client.SetSubsKeyStamp(wsKey(WsChanOrders, instType, wsDefault), bntp.UTCStamp())
		banexg.WriteOutChan(e.Exchange, chanKey, trade, true)
	}
}

const wsFillSeenCap = 4096

// fillSeen is a bounded set of the latest "orderId|tradeId" keys, to count each fill once.
type fillSeen struct {
	lock deadlock.Mutex
	set  map[string]struct{}
	ring []string
	next int
}

// add records key and reports false when it was already present.
func (r *fillSeen) add(key string) bool {
	r.lock.Lock()
	defer r.lock.Unlock()
	if _, ok := r.set[key]; ok {
		return false
	}
	if r.set == nil {
		r.set = make(map[string]struct{}, wsFillSeenCap)
		r.ring = make([]string, wsFillSeenCap)
	}
	delete(r.set, r.ring[r.next])
	r.ring[r.next] = key
	r.next = (r.next + 1) % wsFillSeenCap
	r.set[key] = struct{}{}
	return true
}

// parseWsMyTrade converts an orders channel push: a fill (baseVolume is the latest fill size) or the
// final state of an order that has no fill. Other pushes (acks, partial states) return nil.
func (e *Bitget) parseWsMyTrade(o *Order, info map[string]interface{}, marketType string) *banexg.MyTrade {
	order := e.parseOrder(o, info, marketType, false)
	fillSz := parseFloat(o.BaseVolume)
	if o.TradeId != "" && !e.fillSeen.add(o.OrderId+"|"+o.TradeId) {
		fillSz = 0
	}
	done := banexg.IsOrderDone(order.Status)
	if fillSz == 0 && !done {
		return nil
	}
	price := parseFloat(o.FillPrice)
	if price == 0 {
		price = order.Average
	}
	if price == 0 {
		price = order.Price
	}
	amount := fillSz
	if fillSz == 0 && order.Filled == 0 {
		amount = order.Amount // canceled/rejected without fills: report the order size
	}
	ts := parseInt(o.FillTime)
	if ts == 0 {
		ts = order.LastUpdateTimestamp
	}
	var fee *banexg.Fee
	if cost := math.Abs(parseFloat(o.FillFee)); cost > 0 && fillSz > 0 {
		fee = &banexg.Fee{Currency: o.FillFeeCoin, Cost: cost}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{
			ID: o.TradeId, Symbol: order.Symbol, Side: order.Side, Type: order.Type, Amount: amount, Price: price,
			Cost: price * amount, Order: o.OrderId, Timestamp: ts, Maker: strings.EqualFold(o.TradeScope, "M"),
			Fee: fee, Info: info,
		},
		Filled: order.Filled, ClientID: o.ClientOid, Average: order.Average, State: order.Status,
		PosSide: order.PositionSide, ReduceOnly: order.ReduceOnly, Info: info,
	}
}
