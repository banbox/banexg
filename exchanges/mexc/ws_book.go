package mexc

import (
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

const (
	bookSnapTries = 5
	bookMaxBuffer = 5000 // deltas kept while waiting for the REST snapshot
	bookMaxDepth  = 5000 // levels kept by incrementally maintained books
)

// bookDelta is one incremental depth push covering the versions [from, to]; a level size of 0 removes the level.
type bookDelta struct {
	from, to, ts int64
	asks, bids   [][2]float64
}

// bookState is the local order book of a symbol maintained from incremental pushes. The book becomes valid once a
// REST snapshot is aligned with the buffered pushes: pushes up to the snapshot version are dropped and the next one
// must reach back to snapshot version+1. Afterwards every push must start at most one past the book version.
type bookState struct {
	market   *banexg.Market
	out      string // output channel key
	depth    int
	book     *banexg.OrderBook // nil while out of sync
	buf      []bookDelta
	fetching bool
}

func (e *MEXC) addBook(m *banexg.Market, out string, limit int) {
	depth := bookMaxDepth
	if limit > 0 {
		depth = limit
	}
	e.bookLock.Lock()
	e.books[m.Symbol] = &bookState{market: m, out: out, depth: depth}
	e.bookLock.Unlock()
}

func (e *MEXC) delBooks(markets []*banexg.Market) {
	e.bookLock.Lock()
	for _, m := range markets {
		delete(e.books, m.Symbol)
	}
	e.bookLock.Unlock()
}

// resetBooks drops the sync state of the local books fed by the incremental depth keys of a reconnected connection
// (pushes were missed); books on other connections of the class keep running.
func (e *MEXC) resetBooks(spot bool, connKeys []string) {
	ids := map[string]bool{}
	for _, key := range connKeys {
		if kind, p := banexg.ParseWsKey(key); kind == kindDepth {
			ids[p[0]] = true
		}
	}
	e.bookLock.Lock()
	for _, st := range e.books {
		if st.market.Spot == spot && ids[st.market.ID] {
			st.book, st.buf = nil, nil
		}
	}
	e.bookLock.Unlock()
}

// pushBook stores the book as the cached order book and writes it to the output channel.
func (e *MEXC) pushBook(out string, book *banexg.OrderBook) {
	e.OdBookLock.Lock()
	e.OrderBooks[book.Symbol] = book
	e.OdBookLock.Unlock()
	banexg.WriteOutChan(e.Exchange, out, book, true)
}

// onBookDelta applies an incremental push to the book of the symbol, or buffers it while out of sync.
func (e *MEXC) onBookDelta(symbol string, d bookDelta) {
	e.bookLock.Lock()
	defer e.bookLock.Unlock()
	st := e.books[symbol]
	if st == nil {
		return
	}
	if b := st.book; b != nil {
		if d.to <= b.Nonce {
			return // already contained
		}
		if d.from <= b.Nonce+1 {
			b.Apply(d.asks, d.bids, d.ts, d.to)
			e.pushBook(st.out, b)
			return
		}
		log.Warn("mexc order book gap, resync", zap.String("symbol", symbol), zap.Int64("have", b.Nonce), zap.Int64("from", d.from))
		st.book, st.buf = nil, nil
	}
	if len(st.buf) < bookMaxBuffer {
		st.buf = append(st.buf, d)
	}
	if !st.fetching {
		st.fetching = true
		go e.syncBook(st)
	}
}

// syncBook fetches snapshots until one lines up with the buffered pushes.
func (e *MEXC) syncBook(st *bookState) {
	for try := 1; try <= bookSnapTries; try++ {
		snap, err := e.FetchOrderBook(st.market.Symbol, bookMaxDepth, nil)
		if err != nil {
			log.Warn("mexc order book snapshot fail", zap.String("symbol", st.market.Symbol), zap.String("err", err.Short()))
			time.Sleep(time.Duration(try) * 500 * time.Millisecond)
			continue
		}
		if e.installSnapshot(st, snap) {
			return
		}
	}
	e.bookLock.Lock()
	st.fetching = false
	e.bookLock.Unlock()
}

// installSnapshot aligns the snapshot with the buffered pushes; false means the snapshot is older than the
// first buffered push and must be fetched again.
func (e *MEXC) installSnapshot(st *bookState, snap *banexg.OrderBook) bool {
	e.bookLock.Lock()
	defer e.bookLock.Unlock()
	if e.books[st.market.Symbol] != st { // unwatched meanwhile
		st.fetching = false
		return true
	}
	buf := st.buf
	for len(buf) > 0 && buf[0].to <= snap.Nonce {
		buf = buf[1:]
	}
	if len(buf) > 0 && buf[0].from > snap.Nonce+1 {
		st.buf = buf
		return false
	}
	snap.Asks.Depth, snap.Bids.Depth, snap.Limit = st.depth, st.depth, st.depth
	for _, d := range buf {
		if d.from > snap.Nonce+1 {
			st.buf = nil // pushes are not continuous, start over
			return false
		}
		snap.Asks.Update(d.asks)
		snap.Bids.Update(d.bids)
		snap.Nonce, snap.TimeStamp = d.to, d.ts
	}
	st.book, st.buf, st.fetching = snap, nil, false
	e.pushBook(st.out, snap)
	return true
}

// bookLevels is the depth of the snapshot channels; larger limits use the incrementally maintained book.
var bookLevels = []int{5, 10, 20}

// snapLevel returns the snapshot channel levels covering limit, or 0 when the incremental book is needed.
func snapLevel(limit int) int {
	if limit <= 0 {
		return wsDepthSnapLevel
	}
	for _, l := range bookLevels {
		if l >= limit {
			return l
		}
	}
	return 0
}

// WatchOrderBooks streams order books. Limits up to 20 use the snapshot depth channel (5/10/20 levels per push);
// larger limits maintain a local book from incremental pushes aligned with a REST snapshot.
func (e *MEXC) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	class, markets, err := e.wsMarkets(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient(class, "")
	if err != nil {
		return nil, err
	}
	level := snapLevel(limit)
	keys := make([]string, len(markets))
	for i, m := range markets {
		if level > 0 {
			keys[i] = banexg.WsKey(kindLimit, m.ID, strconv.Itoa(level))
		} else {
			keys[i] = banexg.WsKey(kindDepth, m.ID)
			e.addBook(m, client.Prefix(outBook), limit)
		}
	}
	out, err := watchKeys[*banexg.OrderBook](e, client, outBook, keys, symbols, params, "WatchOrderBooks")
	if err != nil {
		e.delBooks(markets)
	}
	return out, err
}

func (e *MEXC) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	class, markets, err := e.wsMarkets(symbols)
	if err != nil {
		return err
	}
	err = e.unwatchKeys(class, outBook, []string{kindDepth, kindLimit}, symbols, idMatcher(markets))
	e.delBooks(markets)
	return err
}

func (e *MEXC) onSpotDepth(client *banexg.WsClient, f *spotFrame) {
	m := e.MarketByID(f.Symbol, banexg.MarketSpot)
	if m == nil {
		return
	}
	e.stamp(client, kindDepth, f.Symbol)
	from, _ := strconv.ParseInt(f.FromVersion, 10, 64)
	to, _ := strconv.ParseInt(f.ToVersion, 10, 64)
	e.onBookDelta(m.Symbol, bookDelta{from: from, to: to, ts: f.SendTime, asks: pbLevels(f.Asks), bids: pbLevels(f.Bids)})
}

func (e *MEXC) onSpotLimitDepth(client *banexg.WsClient, f *spotFrame) {
	m := e.MarketByID(f.Symbol, banexg.MarketSpot)
	if m == nil {
		return
	}
	level := lastSegment(f.Channel)
	e.stamp(client, kindLimit, f.Symbol, level)
	n, _ := strconv.Atoi(level)
	nonce, _ := strconv.ParseInt(f.ToVersion, 10, 64)
	e.pushBook(client.Prefix(outBook), toBook(m, f.SendTime, nonce, pbLevels(f.Asks), pbLevels(f.Bids), n))
}

func lastSegment(channel string) string {
	for i := len(channel) - 1; i >= 0; i-- {
		if channel[i] == '@' {
			return channel[i+1:]
		}
	}
	return channel
}

type wsFutBook struct {
	Asks    [][]utils.Num `json:"asks"` // [price, contracts, orders]
	Bids    [][]utils.Num `json:"bids"`
	Begin   utils.Num     `json:"begin"`
	End     utils.Num     `json:"end"`
	Version utils.Num     `json:"version"`
	Cts     utils.Num     `json:"cts"`
}

// futLevels converts [price, contracts, orders] rows to price and base amount.
func futLevels(m *banexg.Market, rows [][]utils.Num) [][2]float64 {
	mul := banexg.SizeMul(m)
	res := make([][2]float64, 0, len(rows))
	for _, r := range rows {
		if len(r) >= 2 {
			res = append(res, [2]float64{float64(r[0]), mulFloat(float64(r[1]), mul)})
		}
	}
	return res
}

func (e *MEXC) onFutDepth(client *banexg.WsClient, msg *wsEnvelope) *errs.Error {
	m := e.futMarket(msg.Symbol)
	if m == nil {
		return nil
	}
	b, _, err := utils.DecodeItem[wsFutBook](msg.Data)
	if err != nil {
		return err
	}
	e.stamp(client, kindDepth, msg.Symbol)
	from, to := int64(b.Begin), int64(b.End)
	if to == 0 {
		from, to = int64(b.Version), int64(b.Version)
	}
	e.onBookDelta(m.Symbol, bookDelta{from: from, to: to, ts: int64(b.Cts), asks: futLevels(m, b.Asks), bids: futLevels(m, b.Bids)})
	return nil
}

func (e *MEXC) onFutLimitDepth(client *banexg.WsClient, msg *wsEnvelope) *errs.Error {
	m := e.futMarket(msg.Symbol)
	if m == nil {
		return nil
	}
	b, _, err := utils.DecodeItem[wsFutBook](msg.Data)
	if err != nil {
		return err
	}
	level := len(b.Asks)
	e.stamp(client, kindLimit, msg.Symbol, strconv.Itoa(level))
	e.pushBook(client.Prefix(outBook), toBook(m, int64(b.Cts), int64(b.Version), futLevels(m, b.Asks), futLevels(m, b.Bids), level))
	return nil
}
