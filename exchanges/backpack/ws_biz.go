package backpack

import (
	"encoding/json"
	"slices"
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

const (
	defBookLimit = 100
	// maxSubsPerMsg stays far below the documented 1000 streams per request.
	maxSubsPerMsg = 200
	maxBookBuffer = 5000
)

type wsEnvelope struct {
	Stream string          `json:"stream"`
	Data   json.RawMessage `json:"data"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// streamOf turns a subscription key (channel plus payload) into the Backpack stream name.
func streamOf(key string) string {
	channel, payload := banexg.ParseWsKey(key)
	if len(payload) == 0 {
		return channel
	}
	return channel + "." + strings.Join(payload, ".")
}

func (e *Backpack) getWsClient(accName string) (*banexg.WsClient, *errs.Error) {
	return e.GetClient(e.GetHost(HostWs), "", accName)
}

// wsRequest builds a SUBSCRIBE/UNSUBSCRIBE message; private streams carry the signature (key, signature,
// timestamp, window) on subscribe and only the key on unsubscribe.
func (e *Backpack) wsRequest(client *banexg.WsClient, keys []string, method string) (map[string]interface{}, *errs.Error) {
	streams := make([]string, len(keys))
	private := false
	for i, key := range keys {
		streams[i] = streamOf(key)
		private = private || strings.HasPrefix(streams[i], "account.")
	}
	req := map[string]interface{}{"method": method, "params": streams}
	if private {
		sig, err := e.subscribeAuth(client.AccName)
		if err != nil {
			return nil, err
		}
		if method != "SUBSCRIBE" {
			sig = sig[:1]
		}
		req["signature"] = sig
	}
	return req, nil
}

// subMsgs batches the keys into SUBSCRIBE/UNSUBSCRIBE messages.
func (e *Backpack) subMsgs(client *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
	var reqs []interface{}
	for start := 0; start < len(keys); start += maxSubsPerMsg {
		req, err := e.wsRequest(client, keys[start:min(start+maxSubsPerMsg, len(keys))], strings.ToUpper(method))
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, req)
	}
	return reqs, nil
}

// watch subscribes keys and returns the shared output channel named outName.
func watch[T any](e *Backpack, accName, outName string, keys, refs []string, params map[string]interface{}, dumpName string) (chan T, *errs.Error) {
	client, err := e.getWsClient(accName)
	if err != nil {
		return nil, err
	}
	return banexg.Watch[T](e.Exchange, client, outName, dumpName, keys, refs, params)
}

// unwatch unsubscribes the keys of channel whose payload satisfies pred and drops the output refs.
func (e *Backpack) unwatch(accName, channel, outName string, refs []string, pred func(payload []string) bool) *errs.Error {
	client, err := e.getWsClient(accName)
	if err != nil {
		return err
	}
	return e.Unwatch(client, outName, banexg.FlatKeys(banexg.MatchSubKeys(client, channel, pred)), refs)
}

func marketKeys(channel string, markets []*banexg.Market) []string {
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = banexg.WsKey(channel, m.ID)
	}
	return keys
}

func idSet(markets []*banexg.Market) map[string]bool {
	set := make(map[string]bool, len(markets))
	for _, m := range markets {
		set[m.ID] = true
	}
	return set
}

// wsBook is the order book state of one symbol while streaming.
type bookState struct {
	lock     sync.Mutex
	market   *banexg.Market
	limit    int
	book     *banexg.OrderBook
	synced   bool // book is consistent with the stream
	fetching bool // a snapshot request is running
	lastU    int64
	buf      []*wsDepth // events received while waiting for a snapshot
}

type wsDepth struct {
	Symbol string     `json:"s"`
	FirstU int64      `json:"U"`
	LastU  int64      `json:"u"`
	Time   int64      `json:"T"` // engine time in microseconds
	Asks   [][]string `json:"a"`
	Bids   [][]string `json:"b"`
}

// WatchOrderBooks streams incremental depth. A REST snapshot is aligned with the stream by update id; the
// book is rebuilt from a new snapshot whenever the update ids are not contiguous. limit is the rows kept per side.
func (e *Backpack) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defBookLimit
	}
	e.booksLock.Lock()
	for _, m := range markets {
		st := e.books[m.ID]
		if st == nil {
			st = &bookState{market: m}
			e.books[m.ID] = st
		}
		st.lock.Lock()
		st.limit = limit
		st.lock.Unlock()
	}
	e.booksLock.Unlock()
	return watch[*banexg.OrderBook](e, "", "book", marketKeys(WsDepth, markets), symbols, params, "WatchOrderBooks")
}

func (e *Backpack) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	ids := idSet(markets)
	e.booksLock.Lock()
	for id := range ids {
		delete(e.books, id)
	}
	e.booksLock.Unlock()
	return e.unwatch("", WsDepth, "book", symbols, func(p []string) bool { return ids[p[0]] })
}

func (e *Backpack) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, "", "trades", marketKeys(WsTrade, markets), symbols, params, "WatchTrades")
}

func (e *Backpack) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	ids := idSet(markets)
	return e.unwatch("", WsTrade, "trades", symbols, func(p []string) bool { return ids[p[0]] })
}

// candleKeys builds kline keys; the payload is [interval, id].
func (e *Backpack) candleKeys(jobs [][2]string) ([]string, []string, map[string]bool, *errs.Error) {
	symbols := make([]string, len(jobs))
	for i, job := range jobs {
		symbols[i] = job[0]
	}
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, nil, nil, err
	}
	keys, refs, set := make([]string, len(jobs)), make([]string, len(jobs)), map[string]bool{}
	for i, job := range jobs {
		tf, err := e.TimeFrame(job[1])
		if err != nil {
			return nil, nil, nil, err
		}
		keys[i] = banexg.WsKey(WsKline, tf, markets[i].ID)
		refs[i] = job[0] + "@" + job[1]
		set[keys[i]] = true
	}
	return keys, refs, set, nil
}

func (e *Backpack) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	keys, refs, _, err := e.candleKeys(jobs)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, "", "candle", keys, refs, params, "WatchOHLCVs")
}

func (e *Backpack) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	_, refs, set, err := e.candleKeys(jobs)
	if err != nil {
		return err
	}
	return e.unwatch("", WsKline, "candle", refs, func(p []string) bool { return set[banexg.WsKey(WsKline, p...)] })
}

// WatchMarkPrices streams perpetual mark prices (one map per update).
func (e *Backpack) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	for _, m := range markets {
		if m.Spot {
			return nil, errs.NewMsg(errs.CodeNotSupport, "spot market %s has no mark price", m.Symbol)
		}
	}
	return watch[map[string]float64](e, "", "markPrice", marketKeys(WsMarkPrice, markets), []string{"markPrice"}, params, "WatchMarkPrices")
}

func (e *Backpack) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return err
	}
	ids := idSet(markets)
	return e.unwatch("", WsMarkPrice, "markPrice", []string{"markPrice"}, func(p []string) bool { return ids[p[0]] })
}

// privateArgs resolves the account of a private watch call.
func (e *Backpack) privateArgs(params map[string]interface{}) (map[string]interface{}, string, *errs.Error) {
	args := utils.SafeParams(params)
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, "", err
	}
	return args, acc.Name, nil
}

// WatchMyTrades streams fills (orderFill) and terminal order states (cancelled, expired, trigger failed) of
// params[symbol] or every market. Terminal events carry the order amount and price with State set.
func (e *Backpack) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args, accName, err := e.privateArgs(params)
	if err != nil {
		return nil, err
	}
	key := banexg.WsKey(WsOrder)
	if symbol := utils.PopMapVal(args, banexg.ParamSymbol, ""); symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		key = banexg.WsKey(WsOrder, m.ID)
	}
	return watch[*banexg.MyTrade](e, accName, "mytrades", []string{key}, []string{"account"}, args, "WatchMyTrades")
}

// WatchBalance streams the account balances: each push is the merged balance set after one asset changed.
// The REST balances are loaded first (and sent as the first message) so that pushes have a base to merge into.
func (e *Backpack) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	args, accName, err := e.privateArgs(params)
	if err != nil {
		return nil, err
	}
	bal, err := e.FetchBalance(banexg.AccParams(args, banexg.ParamAccount, accName))
	if err != nil {
		return nil, err
	}
	e.storeBalance(accName, bal)
	out, err := watch[*banexg.Balances](e, accName, "balance", []string{banexg.WsKey(WsBalance)}, []string{"account"}, args, "WatchBalance")
	if err != nil {
		return nil, err
	}
	select {
	case out <- bal:
	default:
	}
	return out, nil
}

func (e *Backpack) storeBalance(accName string, bal *banexg.Balances) {
	if acc, err := e.GetAccount(accName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[banexg.MarketSpot], acc.MarBalances[banexg.MarketLinear] = bal, bal
		acc.LockBalance.Unlock()
	}
}

// WatchPositions streams perpetual positions; a closed position has Contracts 0. The open positions are pushed on subscribe.
func (e *Backpack) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	args, accName, err := e.privateArgs(params)
	if err != nil {
		return nil, err
	}
	return watch[[]*banexg.Position](e, accName, "positions", []string{banexg.WsKey(WsPosition)}, []string{"account"}, args, "WatchPositions")
}

func makeHandleWsReCon(e *Backpack) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		keys := client.GetSubKeys(connID)
		if len(keys) == 0 {
			return nil
		}
		// events were missed while disconnected: rebuild every order book from a new snapshot
		e.booksLock.Lock()
		for _, st := range e.books {
			st.lock.Lock()
			st.synced, st.buf = false, nil
			st.lock.Unlock()
		}
		e.booksLock.Unlock()
		return client.Subscribe(connID, keys, true)
	}
}

func makeHandleWsMsg(e *Backpack) banexg.FuncOnWsMsg {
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
			log.Error("ws error", zap.Int("code", msg.Error.Code), zap.String("msg", msg.Error.Message))
			return
		}
		if msg.Stream == "" {
			return // subscribe/unsubscribe acknowledgement
		}
		var err *errs.Error
		switch s := msg.Stream; {
		case strings.HasPrefix(s, WsDepth+"."):
			err = e.handleWsDepth(client, msg.Data)
		case strings.HasPrefix(s, WsTrade+"."):
			err = e.handleWsTrade(client, msg.Data)
		case strings.HasPrefix(s, WsKline+"."):
			err = e.handleWsKline(client, s, msg.Data)
		case strings.HasPrefix(s, WsMarkPrice+"."):
			err = e.handleWsMarkPrice(client, msg.Data)
		case strings.HasPrefix(s, WsOrder):
			err = e.handleWsOrder(client, msg.Data)
		case strings.HasPrefix(s, WsBalance):
			err = e.handleWsBalance(client, msg.Data)
		case strings.HasPrefix(s, WsPosition):
			err = e.handleWsPosition(client, msg.Data)
		default:
			log.Debug("unhandled ws stream", zap.String("stream", s))
		}
		if err != nil {
			log.Error("handle ws msg fail", zap.String("stream", msg.Stream), zap.String("err", err.Short()))
		}
	}
}

func stamp(client *banexg.WsClient, key string) {
	client.SetSubsKeyStamp(key, bntp.UTCStamp())
}

func (e *Backpack) bookOf(id string) *bookState {
	e.booksLock.Lock()
	defer e.booksLock.Unlock()
	return e.books[id]
}

// applyDepth applies one event to the synced book of st (st.lock held) and publishes it.
func (e *Backpack) applyDepth(client *banexg.WsClient, st *bookState, ev *wsDepth) {
	st.book.Asks.Update(parseLevels(ev.Asks))
	st.book.Bids.Update(parseLevels(ev.Bids))
	st.book.TimeStamp, st.book.Nonce, st.lastU = ev.Time/1000, ev.LastU, ev.LastU
	e.publishBook(client, st)
}

// publishBook sends a copy of the book to the consumers, so that they never read the state being updated.
func (e *Backpack) publishBook(client *banexg.WsClient, st *bookState) {
	book := cloneBook(st.book)
	e.OdBookLock.Lock()
	e.OrderBooks[book.Symbol] = book
	e.OdBookLock.Unlock()
	stamp(client, banexg.WsKey(WsDepth, st.market.ID))
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), book, true)
}

func cloneBook(b *banexg.OrderBook) *banexg.OrderBook {
	side := func(s *banexg.OdBookSide) *banexg.OdBookSide {
		s.Lock.Lock()
		defer s.Lock.Unlock()
		return &banexg.OdBookSide{IsBuy: s.IsBuy, Depth: s.Depth, Price: slices.Clone(s.Price), Size: slices.Clone(s.Size)}
	}
	return &banexg.OrderBook{Symbol: b.Symbol, TimeStamp: b.TimeStamp, Asks: side(b.Asks), Bids: side(b.Bids), Nonce: b.Nonce,
		Limit: b.Limit}
}

// handleWsDepth applies contiguous events (U == previous u + 1) to the book. Events that arrive before the
// snapshot, or after a gap, are buffered while a new snapshot is requested.
func (e *Backpack) handleWsDepth(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	ev := &wsDepth{}
	if err := utils.UnmarshalTo(raw, ev); err != nil {
		return err
	}
	st := e.bookOf(ev.Symbol)
	if st == nil {
		return nil
	}
	st.lock.Lock()
	if st.synced {
		switch {
		case ev.LastU <= st.lastU: // already part of the book
			st.lock.Unlock()
			return nil
		case ev.FirstU <= st.lastU+1:
			e.applyDepth(client, st, ev)
			st.lock.Unlock()
			return nil
		}
		log.Warn("backpack depth gap, resync", zap.String("symbol", ev.Symbol), zap.Int64("last", st.lastU), zap.Int64("U", ev.FirstU))
		st.synced, st.buf = false, nil
	}
	if st.buf = append(st.buf, ev); len(st.buf) > maxBookBuffer {
		st.buf = st.buf[len(st.buf)-maxBookBuffer/2:]
	}
	start := !st.fetching
	st.fetching = true
	st.lock.Unlock()
	if start {
		go e.syncBook(client, st)
	}
	return nil
}

// syncBook fetches a snapshot and joins it with the buffered events: events up to the snapshot's lastUpdateId
// are dropped and the first one kept must cover lastUpdateId+1. The attempt is repeated when it does not.
func (e *Backpack) syncBook(client *banexg.WsClient, st *bookState) {
	defer func() {
		st.lock.Lock()
		st.fetching = false
		st.lock.Unlock()
	}()
	for attempt := 0; attempt < 8; attempt++ {
		st.lock.Lock()
		limit := st.limit
		st.lock.Unlock()
		book, err := e.fetchBook(st.market, depthLevel(limit), limit)
		if err != nil {
			log.Warn("backpack depth snapshot fail", zap.String("symbol", st.market.ID), zap.String("err", err.Short()))
			time.Sleep(time.Second)
			continue
		}
		st.lock.Lock()
		var kept []*wsDepth
		for _, ev := range st.buf {
			if ev.LastU > book.Nonce {
				kept = append(kept, ev)
			}
		}
		st.buf = kept
		ok := true
		for i, ev := range kept {
			if i == 0 && ev.FirstU > book.Nonce+1 || i > 0 && ev.FirstU > kept[i-1].LastU+1 {
				ok = false // the snapshot is older than the stream, or events are missing
				break
			}
		}
		if ok {
			st.book, st.lastU, st.synced, st.buf = book, book.Nonce, true, nil
			for _, ev := range kept {
				st.book.Asks.Update(parseLevels(ev.Asks))
				st.book.Bids.Update(parseLevels(ev.Bids))
				st.book.TimeStamp, st.book.Nonce, st.lastU = ev.Time/1000, ev.LastU, ev.LastU
			}
			e.publishBook(client, st)
			st.lock.Unlock()
			return
		}
		st.lock.Unlock()
		time.Sleep(200 * time.Millisecond)
	}
	log.Warn("backpack depth sync failed, retry on next event", zap.String("symbol", st.market.ID))
}

type wsTrade struct {
	Symbol  string    `json:"s"`
	Id      utils.Str `json:"t"`
	Price   utils.Num `json:"p"`
	Qty     utils.Num `json:"q"`
	Time    int64     `json:"T"` // microseconds
	BuyerMk bool      `json:"m"`
}

func (e *Backpack) handleWsTrade(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var t wsTrade
	if err := utils.UnmarshalTo(raw, &t); err != nil {
		return err
	}
	side := banexg.OdSideBuy
	if t.BuyerMk { // the buyer rests, so the taker sold
		side = banexg.OdSideSell
	}
	stamp(client, banexg.WsKey(WsTrade, t.Symbol))
	banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{
		ID: string(t.Id), Symbol: e.symbolOf(t.Symbol), Side: side, Amount: float64(t.Qty), Price: float64(t.Price),
		Cost: float64(t.Qty * t.Price), Timestamp: t.Time / 1000,
	}, true)
	return nil
}

// tfOfInterval maps a Backpack kline interval back to the banexg timeframe.
func tfOfInterval(interval string) string {
	for tf, iv := range timeFrameMap {
		if iv == interval {
			return tf
		}
	}
	return interval
}

// handleWsKline publishes candle updates (at most every 2s per candle, the last one when it closes);
// candles without trades have null prices and are skipped. The interval is part of the stream name.
func (e *Backpack) handleWsKline(client *banexg.WsClient, stream string, raw json.RawMessage) *errs.Error {
	f, err := utils.DecodeFields(raw)
	if err != nil {
		return err
	}
	interval, _, _ := strings.Cut(strings.TrimPrefix(stream, WsKline+"."), ".")
	if f.Num("c") == 0 {
		return nil
	}
	symbol := f.Str("s")
	stamp(client, banexg.WsKey(WsKline, interval, symbol))
	banexg.WriteOutChan(e.Exchange, client.Prefix("candle"), &banexg.PairTFKline{
		Kline: banexg.Kline{Time: parseTime(f.Str("t")), Open: f.Num("o"), High: f.Num("h"), Low: f.Num("l"), Close: f.Num("c"),
			Volume: f.Num("v"), TradeNum: int64(f.Num("n"))},
		Symbol: e.symbolOf(symbol), TimeFrame: tfOfInterval(interval),
	}, true)
	return nil
}

type wsMarkPrice struct {
	Symbol string    `json:"s"`
	Price  utils.Num `json:"p"`
}

func (e *Backpack) handleWsMarkPrice(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var p wsMarkPrice
	if err := utils.UnmarshalTo(raw, &p); err != nil {
		return err
	}
	symbol := e.symbolOf(p.Symbol)
	e.MarkPriceLock.Lock()
	if e.MarkPrices[banexg.MarketLinear] == nil {
		e.MarkPrices[banexg.MarketLinear] = map[string]float64{}
	}
	e.MarkPrices[banexg.MarketLinear][symbol] = float64(p.Price)
	e.MarkPriceLock.Unlock()
	stamp(client, banexg.WsKey(WsMarkPrice, p.Symbol))
	banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), map[string]float64{symbol: float64(p.Price)}, true)
	return nil
}
