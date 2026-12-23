package deribit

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
	// bookDepthKept is the depth of locally maintained books: incremental updates are only exact on a book
	// that is not trimmed, so the requested limit is reported in OrderBook.Limit instead.
	bookDepthKept = 1000
	subBatch      = 50
)

// Subscription keys are WsKey(kind, payload...); channelOf turns them into Deribit channel names.
const (
	keyBook     = "book"
	keyTrades   = "trades"
	keyChart    = "chart"
	keyTicker   = "ticker"
	keyMyTrades = WsChanUserTrade
	keyBalance  = WsChanPortfolio
)

func channelOf(key string) string {
	kind, p := banexg.ParseWsKey(key)
	switch kind {
	case keyBook, keyTrades, keyTicker:
		return kind + "." + p[0] + "." + wsIntv
	case keyChart:
		return WsChanChart + "." + p[0] + "." + p[1]
	case keyMyTrades:
		return kind + "." + strings.Join(p, ".") + ".raw"
	}
	return kind + "." + strings.Join(p, ".")
}

func isPrivateKey(key string) bool { return strings.HasPrefix(key, "user.") }

func (e *Deribit) getWsClient(accName string) (*banexg.WsClient, *errs.Error) {
	return e.GetClient(e.GetHost(HostWs), "", accName)
}

// rpc builds a JSON-RPC request with a fresh id.
func (e *Deribit) rpc(method string, params map[string]interface{}) (int64, map[string]interface{}) {
	id := e.reqID.Add(1)
	return id, map[string]interface{}{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
}

// authRequest builds a public/auth client_signature request for the account of the client.
func (e *Deribit) authRequest(accName string) (int64, map[string]interface{}, *errs.Error) {
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return 0, nil, err
	}
	ts, nonce := e.VenueMilliSeconds(), utils.UUID(8)
	sig, err := signWs(creds.Secret, ts, nonce, "")
	if err != nil {
		return 0, nil, err
	}
	id, req := e.rpc(wsMethodAuth, map[string]interface{}{"grant_type": "client_signature", "client_id": creds.ApiKey,
		"timestamp": ts, "nonce": nonce, "data": "", "signature": sig})
	return id, req, nil
}

// subscribeMsgs builds the subscribe/unsubscribe requests of keys, batched.
func (e *Deribit) subscribeMsgs(method string, keys []string) []map[string]interface{} {
	var msgs []map[string]interface{}
	for i := 0; i < len(keys); i += subBatch {
		chans := make([]string, 0, subBatch)
		for _, k := range keys[i:min(i+subBatch, len(keys))] {
			chans = append(chans, channelOf(k))
		}
		_, req := e.rpc(method, map[string]interface{}{"channels": chans})
		msgs = append(msgs, req)
	}
	return msgs
}

func (e *Deribit) writeSubs(client *banexg.WsClient, connID int, keys []string, recovery bool) *errs.Error {
	conn, err := client.AddSubs(connID, keys)
	if err != nil {
		return err
	}
	write := func(req map[string]interface{}, info *banexg.WsJobInfo) *errs.Error {
		if recovery {
			return client.WriteRecoveryFor(conn, 0, req, info)
		}
		return client.Write(conn, req, info)
	}
	_, beat := e.rpc(wsMethodBeat, map[string]interface{}{"interval": wsBeatSecs})
	if err := write(beat, nil); err != nil {
		return err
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
	// private channels need an authenticated connection: subscribe once the auth response arrived
	id, auth, err := e.authRequest(client.AccName)
	if err != nil {
		return err
	}
	onAuth := func(c *banexg.WsClient, msg map[string]string, _ *banexg.WsJobInfo) {
		if msg["error"] != "" {
			log.Error("deribit ws auth fail", zap.String("acc", c.AccName), zap.String("err", msg["error"]))
			return
		}
		for _, req := range e.subscribeMsgs(wsMethodSub, priv) {
			if err := c.Write(conn, req, nil); err != nil {
				log.Error("deribit ws subscribe fail", zap.String("err", err.Short()))
			}
		}
	}
	return write(auth, &banexg.WsJobInfo{ID: strconv.FormatInt(id, 10), Name: "auth", Method: onAuth})
}

func (e *Deribit) writeUnsubs(client *banexg.WsClient, byConn map[int][]string) *errs.Error {
	return banexg.WriteUnsubs(client, byConn, func(keys []string) ([]map[string]interface{}, *errs.Error) {
		return e.subscribeMsgs(wsMethodUnsub, keys), nil
	})
}

// watch subscribes keys and returns the shared output channel.
func watch[T any](e *Deribit, accName, outName string, keys, refs []string, params map[string]interface{}, dumpName string) (chan T, *errs.Error) {
	client, err := e.getWsClient(accName)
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

// unwatch unsubscribes the keys of a kind whose first payload item is one of ids.
func (e *Deribit) unwatch(kind, outName string, ids []string) *errs.Error {
	client, err := e.getWsClient("")
	if err != nil {
		return err
	}
	set := banexg.BuildSymbolSet(ids)
	byConn := banexg.MatchSubKeys(client, kind, func(p []string) bool {
		_, ok := set[p[0]]
		return ok
	})
	if err = e.writeUnsubs(client, byConn); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix(outName), ids...)
	return nil
}

func marketKeys(kind string, markets []*banexg.Market) ([]string, []string) {
	keys, ids := make([]string, len(markets)), make([]string, len(markets))
	for i, m := range markets {
		keys[i], ids[i] = banexg.WsKey(kind, m.ID), m.ID
	}
	return keys, ids
}

func (e *Deribit) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient("")
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, m := range markets {
		limits[m.ID] = limit
	}
	lock.Unlock()
	keys, _ := marketKeys(keyBook, markets)
	return watch[*banexg.OrderBook](e, "", "book", keys, symbols, params, "WatchOrderBooks")
}

func (e *Deribit) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	_, ids := marketKeys(keyBook, markets)
	return e.unwatch(keyBook, "book", ids)
}

func (e *Deribit) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	keys, _ := marketKeys(keyTrades, markets)
	return watch[*banexg.Trade](e, "", "trades", keys, symbols, params, "WatchTrades")
}

func (e *Deribit) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	_, ids := marketKeys(keyTrades, markets)
	return e.unwatch(keyTrades, "trades", ids)
}

// candleKeys builds chart keys [id, resolution] and the output refs "symbol@timeframe".
func (e *Deribit) candleKeys(jobs [][2]string) (keys, refs []string, err *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		symbols[i] = job[0]
	}
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, nil, err
	}
	for i, job := range jobs {
		res, ok := timeFrameMap[job[1]]
		if !ok {
			return nil, nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "deribit does not support timeframe %q", job[1])
		}
		keys = append(keys, banexg.WsKey(keyChart, markets[i].ID, res))
		refs = append(refs, job[0]+"@"+job[1])
	}
	return keys, refs, nil
}

func (e *Deribit) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, "", "candle", keys, refs, params, "WatchOHLCVs")
}

func (e *Deribit) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	keys, refs, err := e.candleKeys(jobs)
	if err != nil {
		return err
	}
	client, err := e.getWsClient("")
	if err != nil {
		return err
	}
	set := banexg.BuildSymbolSet(keys)
	byConn := banexg.MatchSubKeys(client, keyChart, func(p []string) bool {
		_, ok := set[banexg.WsKey(keyChart, p...)]
		return ok
	})
	if err = e.writeUnsubs(client, byConn); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix("candle"), refs...)
	return nil
}

// WatchMarkPrices streams mark prices from the ticker.* channels (derivatives).
func (e *Deribit) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	for _, m := range markets {
		if m.Spot {
			return nil, errs.NewMsg(errs.CodeNotSupport, "spot has no mark price")
		}
	}
	keys, _ := marketKeys(keyTicker, markets)
	return watch[map[string]float64](e, "", "markPrice", keys, []string{"markPrice"}, params, "WatchMarkPrices")
}

func (e *Deribit) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	_, ids := marketKeys(keyTicker, markets)
	return e.unwatch(keyTicker, "markPrice", ids)
}

func (e *Deribit) accName(params map[string]interface{}) (string, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return "", err
	}
	return acc.Name, nil
}

// WatchMyTrades streams the account fills (user.trades), all instruments or params symbol.
func (e *Deribit) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	key := banexg.WsKey(keyMyTrades, "any", "any")
	if symbol := utils.PopMapVal(args, banexg.ParamSymbol, ""); symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		key = banexg.WsKey(keyMyTrades, m.ID)
	}
	accName, err := e.accName(args)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.MyTrade](e, accName, "mytrades", []string{key}, []string{"account"}, args, "WatchMyTrades")
}

// WatchBalance streams user.portfolio updates; each push carries the assets of one currency. All currencies
// of the account summaries are subscribed unless params currency is given.
func (e *Deribit) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	accName, err := e.accName(args)
	if err != nil {
		return nil, err
	}
	cur := strings.ToUpper(utils.PopMapVal(args, banexg.ParamCurrency, ""))
	bal, err := e.FetchBalance(args)
	if err != nil {
		return nil, err
	}
	var keys []string
	summaries, _ := bal.Info.Map()["summaries"].([]interface{})
	for _, it := range summaries {
		row, _ := it.(map[string]interface{})
		if code, _ := row["currency"].(string); code != "" && (cur == "" || code == cur) {
			keys = append(keys, banexg.WsKey(keyBalance, code))
		}
	}
	if len(keys) == 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "no account currency to watch")
	}
	out, err := watch[*banexg.Balances](e, accName, "balance", keys, []string{"account"}, args, "WatchBalance")
	if err != nil {
		return nil, err
	}
	select {
	case out <- bal:
	default:
	}
	return out, nil
}

func makeHandleWsReCon(e *Deribit) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		keys := client.GetSubKeys(connID)
		if len(keys) == 0 {
			return nil
		}
		return e.writeSubs(client, connID, keys, true)
	}
}

// makeCheckWsTimeout renews the authentication of private connections before their token expires.
func makeCheckWsTimeout(e *Deribit) func() {
	return func() {
		last := map[string]time.Time{}
		for e.WaitWsCheck(10 * time.Second) {
			for _, client := range e.WSClientSnapshot() {
				if client.AccName == "" || time.Since(last[client.Key]) < wsReauthSecs*time.Second {
					continue
				}
				last[client.Key] = time.Now()
				_, req, err := e.authRequest(client.AccName)
				if err != nil {
					log.Warn("deribit ws reauth fail", zap.String("err", err.Short()))
					continue
				}
				conns, lock := client.LockConns()
				for _, conn := range conns {
					if err = client.Write(conn, req, nil); err != nil {
						log.Warn("deribit ws reauth write fail", zap.String("url", client.LogURL), zap.String("err", err.Short()))
					}
				}
				lock.Unlock()
			}
		}
	}
}

func makeHandleWsMsg(e *Deribit) banexg.FuncOnWsMsg {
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
			log.Error("ws error", zap.Int("code", msg.Error.Code), zap.String("msg", msg.Error.Message), zap.String("reason", msg.Error.Data.Reason))
			return
		}
		switch msg.Method {
		case "heartbeat":
			if msg.Params.Type == "test_request" {
				e.answerHeartbeat(client)
			}
			return
		case "subscription":
		default:
			return // responses of subscribe/unsubscribe/auth/test
		}
		ch, data := msg.Params.Channel, msg.Params.Data
		var err *errs.Error
		switch {
		case strings.HasPrefix(ch, WsChanBook+"."):
			err = e.handleWsBook(client, data)
		case strings.HasPrefix(ch, WsChanTrades+"."):
			err = e.handleWsTrades(client, data)
		case strings.HasPrefix(ch, WsChanChart+"."):
			err = e.handleWsChart(client, ch, data)
		case strings.HasPrefix(ch, WsChanTicker+"."):
			err = e.handleWsTicker(client, data)
		case strings.HasPrefix(ch, WsChanUserTrade+"."):
			err = e.handleWsMyTrades(client, data)
		case strings.HasPrefix(ch, WsChanPortfolio+"."):
			err = e.handleWsPortfolio(client, data)
		default:
			log.Debug("unhandled ws channel", zap.String("channel", ch))
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("channel", ch), zap.String("err", err.Short()))
		}
	}
}

// answerHeartbeat replies to the server's test_request, which keeps the connection from being closed.
func (e *Deribit) answerHeartbeat(client *banexg.WsClient) {
	_, req := e.rpc(wsMethodTest, map[string]interface{}{})
	conns, lock := client.LockConns()
	defer lock.Unlock()
	for _, conn := range conns {
		if err := client.Write(conn, req, nil); err != nil {
			log.Warn("deribit heartbeat reply fail", zap.String("err", err.Short()))
		}
	}
}

type wsBook struct {
	Type         string          `json:"type"`
	Timestamp    utils.Num       `json:"timestamp"`
	Instrument   string          `json:"instrument_name"`
	ChangeID     int64           `json:"change_id"`
	PrevChangeID int64           `json:"prev_change_id"`
	Bids         [][]interface{} `json:"bids"`
	Asks         [][]interface{} `json:"asks"`
}

// bookDeltas converts ["new"|"change"|"delete", price, amount] rows (snapshots use [price, amount]) to
// [price, size] deltas where size 0 removes the level.
func bookDeltas(rows [][]interface{}) [][2]float64 {
	res := make([][2]float64, 0, len(rows))
	for _, r := range rows {
		if len(r) < 2 {
			continue
		}
		var price, size float64
		if action, ok := r[0].(string); ok && len(r) >= 3 {
			price, _ = r[1].(float64)
			if action != "delete" {
				size, _ = r[2].(float64)
			}
		} else {
			price, _ = r[0].(float64)
			size, _ = r[1].(float64)
		}
		res = append(res, [2]float64{price, size})
	}
	return res
}

// applyBook advances the local book of a book.* push. A snapshot replaces the book; a change must continue
// the stored change_id (prev_change_id), otherwise ok is false and the book must be resubscribed.
func (e *Deribit) applyBook(market *banexg.Market, b *wsBook, limit int) (book *banexg.OrderBook, ok bool) {
	e.OdBookLock.Lock()
	defer e.OdBookLock.Unlock()
	if b.Type == "snapshot" {
		book = newBook(market, int64(b.Timestamp), b.ChangeID, bookDeltas(b.Asks), bookDeltas(b.Bids), limit)
		book.Asks.Depth, book.Bids.Depth = bookDepthKept, bookDepthKept
		e.OrderBooks[market.Symbol] = book
		return book, true
	}
	book = e.OrderBooks[market.Symbol]
	if book == nil || book.Nonce != b.PrevChangeID {
		delete(e.OrderBooks, market.Symbol)
		return nil, false
	}
	book.Apply(bookDeltas(b.Asks), bookDeltas(b.Bids), int64(b.Timestamp), b.ChangeID)
	book.Limit = limit
	return book, true
}

func (e *Deribit) handleWsBook(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var b wsBook
	if err := utils.UnmarshalTo(raw, &b); err != nil {
		return err
	}
	market := e.MarketByID(b.Instrument, "")
	if market == nil {
		return nil
	}
	limits, lock := client.LockOdBookLimits()
	limit := limits[b.Instrument]
	lock.Unlock()
	book, ok := e.applyBook(market, &b, limit)
	if !ok {
		log.Warn("deribit order book gap, resubscribing", zap.String("symbol", market.Symbol), zap.Int64("prev", b.PrevChangeID))
		go e.resyncBook(client, b.Instrument)
		return nil
	}
	client.SetSubsKeyStamp(banexg.WsKey(keyBook, b.Instrument), bntp.UTCStamp())
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), book, true)
	return nil
}

// resyncBook unsubscribes and subscribes the book channel again: the server then sends a fresh snapshot.
func (e *Deribit) resyncBook(client *banexg.WsClient, id string) {
	byConn := banexg.MatchSubKeys(client, keyBook, func(p []string) bool { return p[0] == id })
	if err := e.writeUnsubs(client, byConn); err != nil {
		log.Error("deribit book resync unsubscribe fail", zap.String("err", err.Short()))
		return
	}
	for connID, keys := range byConn {
		if err := e.writeSubs(client, connID, keys, false); err != nil {
			log.Error("deribit book resync subscribe fail", zap.String("err", err.Short()))
		}
	}
}

func (e *Deribit) handleWsTrades(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, infos, err := utils.DecodeList[TradeRsp](raw)
	if err != nil {
		return err
	}
	chanKey := client.Prefix("trades")
	for i, t := range items {
		client.SetSubsKeyStamp(banexg.WsKey(keyTrades, t.InstrumentName), bntp.UTCStamp())
		banexg.WriteOutChan(e.Exchange, chanKey, e.parseTrade(t, infos[i]), true)
	}
	return nil
}

func (e *Deribit) handleWsChart(client *banexg.WsClient, channel string, raw json.RawMessage) *errs.Error {
	parts := strings.Split(channel, ".") // chart.trades.<instrument>.<resolution>
	if len(parts) < 4 {
		return nil
	}
	id, res := parts[2], parts[3]
	market := e.MarketByID(id, "")
	if market == nil {
		return nil
	}
	var c struct {
		Tick   int64     `json:"tick"`
		Open   utils.Num `json:"open"`
		High   utils.Num `json:"high"`
		Low    utils.Num `json:"low"`
		Close  utils.Num `json:"close"`
		Volume utils.Num `json:"volume"`
		Cost   utils.Num `json:"cost"`
	}
	if err := utils.UnmarshalTo(raw, &c); err != nil {
		return err
	}
	tf := res
	for k, v := range timeFrameMap {
		if v == res {
			tf = k
		}
	}
	client.SetSubsKeyStamp(banexg.WsKey(keyChart, id, res), bntp.UTCStamp())
	banexg.WriteOutChan(e.Exchange, client.Prefix("candle"), &banexg.PairTFKline{
		Kline: banexg.Kline{Time: c.Tick, Open: float64(c.Open), High: float64(c.High), Low: float64(c.Low),
			Close: float64(c.Close), Volume: float64(c.Volume), Quote: float64(c.Cost)},
		Symbol: market.Symbol, TimeFrame: tf}, true)
	return nil
}

func (e *Deribit) handleWsTicker(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var t TickerRsp
	if err := utils.UnmarshalTo(raw, &t); err != nil {
		return err
	}
	market := e.MarketByID(t.InstrumentName, "")
	if market == nil || t.MarkPrice == 0 {
		return nil
	}
	e.MarkPriceLock.Lock()
	if e.MarkPrices[market.Type] == nil {
		e.MarkPrices[market.Type] = map[string]float64{}
	}
	e.MarkPrices[market.Type][market.Symbol] = float64(t.MarkPrice)
	e.MarkPriceLock.Unlock()
	client.SetSubsKeyStamp(banexg.WsKey(keyTicker, t.InstrumentName), bntp.UTCStamp())
	banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), map[string]float64{market.Symbol: float64(t.MarkPrice)}, true)
	return nil
}

func (e *Deribit) handleWsMyTrades(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	items, infos, err := utils.DecodeList[TradeRsp](raw)
	if err != nil {
		return err
	}
	chanKey := client.Prefix("mytrades")
	for i, t := range items {
		banexg.WriteOutChan(e.Exchange, chanKey, e.parseMyTrade(t, infos[i]), true)
	}
	return nil
}

func (e *Deribit) handleWsPortfolio(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	s, info, err := utils.DecodeItem[Summary](raw)
	if err != nil {
		return err
	}
	a := parseSummary(s)
	bal := &banexg.Balances{Assets: map[string]*banexg.Asset{a.Code: a}, Info: info}
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), bal.Init(), true)
	return nil
}
