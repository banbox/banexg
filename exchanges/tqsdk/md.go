package tqsdk

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	fetchTimeout = 30 * time.Second
	bookLevels   = 5 // exchanges publish at most 5 levels, most only the first
	defBars      = 500
	chanBook     = "#book"
	chanBar      = "#bar"
)

// symbolMarkets resolves standard symbols (or tianqin ids) to markets.
func (e *TqSdk) symbolMarkets(symbols []string) ([]*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	res := make([]*banexg.Market, len(symbols))
	for i, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			if m, err = e.MapMarket(sym, 0); err != nil {
				return nil, err
			}
		}
		res[i] = m
	}
	return res, nil
}

func marketIDs(markets []*banexg.Market) []string {
	res := make([]string, len(markets))
	for i, m := range markets {
		res[i] = tqID(m)
	}
	return res
}

// subscribe adds instruments to the quote subscription (the server keeps the whole list of one request).
func (s *session) subscribe(ids ...string) {
	s.mu.Lock()
	changed := false
	for _, id := range ids {
		if !s.quotes[id] {
			s.quotes[id], changed = true, true
		}
	}
	pack := s.quotePack()
	s.mu.Unlock()
	if changed {
		s.send(pack)
	}
}

// quotePack builds subscribe_quote of all subscribed instruments; s.mu must be held.
func (s *session) quotePack() tree {
	list := make([]string, 0, len(s.quotes))
	for id := range s.quotes {
		list = append(list, id)
	}
	sort.Strings(list)
	return tree{"aid": "subscribe_quote", "ins_list": strings.Join(list, ",")}
}

// mdRequests are the requests replayed after every (re)connect.
func (s *session) mdRequests() []tree {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res []tree
	if len(s.quotes) > 0 {
		res = append(res, s.quotePack())
	}
	ids := make([]string, 0, len(s.charts))
	for id := range s.charts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		res = append(res, s.charts[id])
	}
	return res
}

// quotesOf subscribes the markets and returns copies of their quote snapshots once received.
func (e *TqSdk) quotesOf(markets []*banexg.Market, params map[string]interface{}) ([]tree, *errs.Error) {
	s, err := e.open(urlMd, e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	ids := marketIDs(markets)
	s.subscribe(ids...)
	res := make([]tree, len(ids))
	err = s.waitFor("quotes", fetchTimeout, func() bool {
		done := true
		s.st.read(func(root tree) {
			for i, id := range ids {
				q := at(root, "quotes", id)
				if q == nil || str(q, "datetime") == "" {
					done = false
					return
				}
				res[i] = copyTree(q)
			}
		})
		return done
	})
	return res, err
}

func copyTree(m tree) tree {
	res := make(tree, len(m))
	for k, v := range m {
		res[k] = v
	}
	return res
}

func ms(m tree, key string) int64 {
	if v := num(m, key); !math.IsNaN(v) {
		return int64(v / 1e6)
	}
	return 0
}

// quoteTime parses the quote datetime "2006-01-02 15:04:05.000000" (China time) to unix milliseconds.
func quoteTime(q tree) int64 {
	t, err := time.ParseInLocation("2006-01-02 15:04:05.000000", str(q, "datetime"), cst)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// tickerOf converts a quote. Change and percentage are against the previous close (PreviousClose); the previous
// settlement, the base of the exchange price limits, is PrevSettle.
func tickerOf(m *banexg.Market, q tree) *banexg.Ticker {
	last := numOr(q, "last_price", 0)
	pre, preClose := numOr(q, "pre_settlement", 0), numOr(q, "pre_close", 0)
	t := &banexg.Ticker{
		Symbol: m.Symbol, TimeStamp: quoteTime(q),
		Bid: numOr(q, "bid_price1", 0), BidVolume: numOr(q, "bid_volume1", 0),
		Ask: numOr(q, "ask_price1", 0), AskVolume: numOr(q, "ask_volume1", 0),
		High: numOr(q, "highest", 0), Low: numOr(q, "lowest", 0), Open: numOr(q, "open", 0), Close: last, Last: last,
		Average: numOr(q, "average", 0), BaseVolume: numOr(q, "volume", 0), QuoteVolume: numOr(q, "amount", 0),
		PreviousClose: preClose, OpenInterest: numOr(q, "open_interest", 0),
		Settle: numOr(q, "settlement", 0), PrevSettle: pre,
		UpperLimit: numOr(q, "upper_limit", 0), LowerLimit: numOr(q, "lower_limit", 0),
	}
	if preClose > 0 && last > 0 {
		t.Change = last - preClose
		t.Percentage = t.Change / preClose * 100
	}
	info := map[string]interface{}{}
	for _, k := range []string{"settlement", "pre_settlement", "upper_limit", "lower_limit", "open_interest",
		"pre_open_interest", "price_tick", "volume_multiple", "datetime", "instrument_id"} {
		if v, ok := q[k]; ok {
			info[k] = v
		}
	}
	t.Info = banexg.InfoOf(info)
	return t
}

func (e *TqSdk) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	var markets []*banexg.Market
	var err *errs.Error
	if len(symbols) == 0 {
		if _, err = e.LoadMarkets(false, nil); err != nil {
			return nil, err
		}
		for _, m := range e.GetCurMarkets() {
			markets = append(markets, m)
		}
		sort.Slice(markets, func(i, j int) bool { return markets[i].Symbol < markets[j].Symbol })
	} else if markets, err = e.symbolMarkets(symbols); err != nil {
		return nil, err
	}
	quotes, err := e.quotesOf(markets, params)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, len(markets))
	for i, m := range markets {
		res[i] = tickerOf(m, quotes[i])
	}
	return res, nil
}

func (e *TqSdk) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	list, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

// bookOf builds the book of a quote: up to 5 levels per side, empty levels skipped.
func bookOf(symbol string, q tree, limit int) *banexg.OrderBook {
	if limit <= 0 || limit > bookLevels {
		limit = bookLevels
	}
	side := func(name string, isBuy bool) *banexg.OdBookSide {
		rows := make([][2]float64, 0, limit)
		for i := 1; i <= limit; i++ {
			p, v := num(q, fmt.Sprintf("%s_price%d", name, i)), num(q, fmt.Sprintf("%s_volume%d", name, i))
			if math.IsNaN(p) || math.IsNaN(v) || v <= 0 {
				continue
			}
			rows = append(rows, [2]float64{p, v})
		}
		return banexg.NewOdBookSide(isBuy, len(rows), rows)
	}
	t := quoteTime(q)
	return &banexg.OrderBook{Symbol: symbol, TimeStamp: t, Asks: side("ask", false), Bids: side("bid", true),
		Nonce: t, Limit: limit}
}

// FetchOrderBook returns the best (up to 5) levels of the quote; deeper books are not published.
func (e *TqSdk) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	markets, err := e.symbolMarkets([]string{symbol})
	if err != nil {
		return nil, err
	}
	quotes, err := e.quotesOf(markets, params)
	if err != nil {
		return nil, err
	}
	return bookOf(markets[0].Symbol, quotes[0], limit), nil
}

// ---- klines ----

var chartSeq atomic.Int64

// tfNanos converts a timeframe to the chart duration in nanoseconds: any period up to one day, or whole days.
func tfNanos(tf string) (int64, *errs.Error) {
	secs, err := utils.TFToSecSafe(tf)
	if err != nil || secs <= 0 || secs > 86400 && secs%86400 != 0 {
		return 0, errs.NewMsg(errs.CodeInvalidTimeFrame, "tqsdk supports periods up to 1d and whole days, got %q", tf)
	}
	return int64(secs) * 1e9, nil
}

func chartReady(root tree, id string) bool {
	c := at(root, "charts", id)
	if c == nil {
		return false
	}
	if ready, ok := c["ready"].(bool); ok {
		return ready
	}
	more, ok := c["more_data"].(bool)
	return ok && !more && (numOr(c, "left_id", -1) != -1 || numOr(c, "right_id", -1) != -1)
}

// addChart records and sends a set_chart request.
func (s *session) addChart(req tree) {
	s.mu.Lock()
	s.charts[req["chart_id"].(string)] = req
	s.mu.Unlock()
	s.send(req)
}

// dropChart removes a chart on the server and forgets its series when no other chart or watch uses it.
func (s *session) dropChart(id, tq string, dur int64) {
	s.mu.Lock()
	delete(s.charts, id)
	used := false
	for _, c := range s.charts {
		used = used || c["ins_list"] == tq && c["duration"] == dur
	}
	for _, w := range s.bars {
		used = used || w.tqID == tq && w.dur == strconv.FormatInt(dur, 10)
	}
	s.mu.Unlock()
	s.send(tree{"aid": "set_chart", "chart_id": id, "ins_list": "", "duration": dur, "view_width": 1})
	if !used {
		s.st.write(func(root tree) {
			if series := at(root, "klines", tq); series != nil {
				delete(series, strconv.FormatInt(dur, 10))
			}
			delete(at(root, "charts"), id)
		})
	}
}

// klineOf converts a bar of the klines snapshot; ok is false for empty rows.
func klineOf(b tree) (*banexg.Kline, bool) {
	t := ms(b, "datetime")
	if t <= 0 {
		return nil, false
	}
	return &banexg.Kline{Time: t, Open: numOr(b, "open", 0), High: numOr(b, "high", 0), Low: numOr(b, "low", 0),
		Close: numOr(b, "close", 0), Volume: numOr(b, "volume", 0)}, true
}

// FetchOHLCV reads bars through a temporary chart. Without since it returns the latest limit bars (default 500);
// with since it positions the chart at the first bar at or after since and returns up to limit bars.
// A chart holds at most 10000 bars. The last bar may still be forming. Daily bars are stamped with the
// China-time midnight of their trading day. Volume is in lots; open interest is not returned.
func (e *TqSdk) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	dur, err := tfNanos(timeframe)
	if err != nil {
		return nil, err
	}
	s, err := e.open(urlMd, e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defBars
	}
	limit = min(limit, maxBars)
	tq := tqID(market)
	id := "banexg_f" + strconv.FormatInt(chartSeq.Add(1), 10)
	req := tree{"aid": "set_chart", "chart_id": id, "ins_list": tq, "duration": dur, "view_width": limit}
	if since > 0 {
		req["focus_datetime"], req["focus_position"] = since*1e6, 0
	}
	s.addChart(req)
	defer s.dropChart(id, tq, dur)
	var res []*banexg.Kline
	key := strconv.FormatInt(dur, 10)
	err = s.waitFor("klines", fetchTimeout, func() bool {
		ready := false
		s.st.read(func(root tree) {
			if ready = chartReady(root, id); !ready {
				return
			}
			c := at(root, "charts", id)
			data := at(root, "klines", tq, key, "data")
			left, right := int64(numOr(c, "left_id", -1)), int64(numOr(c, "right_id", -1))
			res = res[:0]
			for i := max(left, 0); i <= right; i++ {
				if b, ok := data[strconv.FormatInt(i, 10)].(map[string]interface{}); ok {
					if k, ok := klineOf(b); ok && k.Time >= since {
						res = append(res, k)
					}
				}
			}
		})
		return ready
	})
	if err != nil {
		return nil, err
	}
	if len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

// ---- watches ----

func (e *TqSdk) mdChan(s *session, kind string) string { return s.key + kind }

// WatchOrderBooks streams the quote levels (up to 5) of the symbols; every push is a full snapshot.
func (e *TqSdk) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	s, err := e.open(urlMd, e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	for _, m := range markets {
		s.books[tqID(m)] = &bookWatch{symbol: m.Symbol, limit: limit}
	}
	s.mu.Unlock()
	s.subscribe(marketIDs(markets)...)
	key := e.mdChan(s, chanBook)
	out := banexg.GetWsOutChan(e.Exchange, key, func(n int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(key, symbols...)
	e.DumpWS("WatchOrderBooks", append([]string{s.acc}, symbols...))
	return out, nil
}

func (e *TqSdk) replayBooks(acc string, symbols []string) *errs.Error {
	_, err := e.WatchOrderBooks(symbols, 0, accArg(acc))
	return err
}

func (e *TqSdk) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return err
	}
	s := e.session(urlMd, e.GetAccName(params))
	s.mu.Lock()
	for _, m := range markets {
		delete(s.books, tqID(m))
	}
	s.mu.Unlock()
	e.DelWsChanRefs(e.mdChan(s, chanBook), symbols...)
	return nil
}

// WatchOHLCVs streams the forming bar and newly closed bars of [symbol, timeframe] jobs.
func (e *TqSdk) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	s, err := e.open(urlMd, e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	refs := make([]string, 0, len(jobs))
	for _, job := range jobs {
		market, err := e.symbolMarkets([]string{job[0]})
		if err != nil {
			return nil, err
		}
		dur, err := tfNanos(job[1])
		if err != nil {
			return nil, err
		}
		tq, id := tqID(market[0]), "banexg_w_"+job[0]+"_"+job[1]
		s.mu.Lock()
		_, has := s.bars[id]
		s.bars[id] = &barWatch{symbol: market[0].Symbol, tf: job[1], dur: strconv.FormatInt(dur, 10), tqID: tq, last: -1}
		s.mu.Unlock()
		if !has {
			s.addChart(tree{"aid": "set_chart", "chart_id": id, "ins_list": tq, "duration": dur, "view_width": 2})
		}
		refs = append(refs, job[0]+"|"+job[1])
	}
	key := e.mdChan(s, chanBar)
	out := banexg.GetWsOutChan(e.Exchange, key, func(n int) chan *banexg.PairTFKline { return make(chan *banexg.PairTFKline, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(key, refs...)
	e.DumpWS("WatchOHLCVs", append([]string{s.acc}, refs...))
	return out, nil
}

func splitJobs(items []string) [][2]string {
	jobs := make([][2]string, 0, len(items))
	for _, it := range items {
		if sym, tf, ok := strings.Cut(it, "|"); ok {
			jobs = append(jobs, [2]string{sym, tf})
		}
	}
	return jobs
}

func (e *TqSdk) replayBars(acc string, items []string) *errs.Error {
	_, err := e.WatchOHLCVs(splitJobs(items), accArg(acc))
	return err
}

func (e *TqSdk) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	s := e.session(urlMd, e.GetAccName(params))
	refs := make([]string, 0, len(jobs))
	for _, job := range jobs {
		id := "banexg_w_" + job[0] + "_" + job[1]
		s.mu.Lock()
		w := s.bars[id]
		delete(s.bars, id)
		s.mu.Unlock()
		if w != nil {
			dur, _ := strconv.ParseInt(w.dur, 10, 64)
			s.dropChart(id, w.tqID, dur)
		}
		refs = append(refs, job[0]+"|"+job[1])
	}
	e.DelWsChanRefs(e.mdChan(s, chanBar), refs...)
	return nil
}

// mdUpdate turns the changes of a frame into pushes for the watched order books and bars.
func (s *session) mdUpdate(patches []tree) {
	quotes := map[string]bool{}
	series := map[[2]string]bool{}
	for _, p := range patches {
		for id := range at(p, "quotes") {
			quotes[id] = true
		}
		for id, durs := range at(p, "klines") {
			dm, _ := durs.(map[string]interface{})
			for dur, v := range dm {
				if sm, ok := v.(map[string]interface{}); ok && sm["data"] != nil {
					series[[2]string{id, dur}] = true
				}
			}
		}
	}
	e := s.e
	s.mu.Lock()
	var books []*bookWatch
	var bookIDs []string
	for id, w := range s.books {
		if quotes[id] {
			books, bookIDs = append(books, w), append(bookIDs, id)
		}
	}
	var bars []*barWatch
	for _, w := range s.bars {
		if series[[2]string{w.tqID, w.dur}] {
			bars = append(bars, w)
		}
	}
	s.mu.Unlock()
	for i, w := range books {
		var book *banexg.OrderBook
		s.st.read(func(root tree) {
			if q := at(root, "quotes", bookIDs[i]); q != nil {
				book = bookOf(w.symbol, q, w.limit)
			}
		})
		if book != nil {
			banexg.WriteOutChan(e.Exchange, s.key+chanBook, book, true)
		}
	}
	for _, w := range bars {
		for _, k := range s.newBars(w) {
			banexg.WriteOutChan(e.Exchange, s.key+chanBar, k, true)
		}
	}
}

// newBars returns the bars of a watch to push: the latest bar first, then every bar from the last pushed one on
// (the forming bar changes in place, a finished one is followed by the next).
func (s *session) newBars(w *barWatch) []*banexg.PairTFKline {
	type row struct {
		id int64
		k  *banexg.Kline
	}
	var rows []row
	s.st.read(func(root tree) {
		for key, v := range at(root, "klines", w.tqID, w.dur, "data") {
			id, err := strconv.ParseInt(key, 10, 64)
			b, ok := v.(map[string]interface{})
			if err != nil || !ok {
				continue
			}
			if k, ok := klineOf(b); ok {
				rows = append(rows, row{id, k})
			}
		}
	})
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })
	s.mu.Lock()
	defer s.mu.Unlock()
	var res []*banexg.PairTFKline
	for i, r := range rows {
		if w.last < 0 && i < len(rows)-1 || r.id < w.last {
			continue
		}
		res = append(res, &banexg.PairTFKline{Kline: *r.k, Symbol: w.symbol, TimeFrame: w.tf})
		w.last = r.id
	}
	return res
}
