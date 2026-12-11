package longbridge

import (
	"sort"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"google.golang.org/protobuf/encoding/protowire"
)

var (
	_ banexg.CalendarProvider = (*Longbridge)(nil)
	_ banexg.MyTradesFetcher  = (*Longbridge)(nil)
)

// quotes fetches snapshot quotes (cmd 11) of standard symbols, in order, 500 per request.
func (e *Longbridge) quotes(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	acc := e.GetAccName(params)
	if err := e.ensureMarkets(acc, symbols...); err != nil {
		return nil, err
	}
	var res []*banexg.Ticker
	for i := 0; i < len(symbols); i += 500 {
		batch := symbols[i:min(i+500, len(symbols))]
		lbs := make([]string, len(batch))
		for j, s := range batch {
			lbs[j] = toLB(s)
		}
		body, err := e.quoteCall(acc, qcmdQuote, pbEnc{}.strs(1, lbs...))
		if err != nil {
			return nil, err
		}
		for _, m := range pbDecode(body).msgs(1) {
			res = append(res, parseQuote(m))
		}
	}
	return res, nil
}

// tradeStatus maps the TradeStatus of a quote (1 halted, 3 fuse, 7 split stock halts, 10 suspend trade) to
// Ticker.Status; the other values (normal, delisted, prepare list, ...) do not mean a suspension.
var tradeStatus = map[int64]string{1: banexg.StatusSuspended, 3: banexg.StatusSuspended, 7: banexg.StatusSuspended, 10: banexg.StatusSuspended}

func parseQuote(m pbMsg) *banexg.Ticker {
	last, prev := m.num(2), m.num(3)
	t := &banexg.Ticker{
		Symbol: toStd(m.str(1)), TimeStamp: m.int(7) * 1000, Last: last, Close: last, Open: m.num(4), High: m.num(5), Low: m.num(6),
		PreviousClose: prev, BaseVolume: float64(m.int(8)), QuoteVolume: m.num(9),
	}
	status := m.int(10)
	t.Status = tradeStatus[status]
	info := map[string]interface{}{"symbol": m.str(1), "trade_status": status}
	t.Info = banexg.InfoOf(info)
	if prev > 0 {
		t.Change = last - prev
		t.Percentage = t.Change / prev * 100
	}
	for k, n := range map[string]int{"pre_market_quote": 11, "post_market_quote": 12, "over_night_quote": 13} {
		if s := m.msg(protowire.Number(n)); s != nil {
			info[k] = map[string]interface{}{"last_done": s.num(1), "timestamp": s.int(2), "volume": s.int(3), "turnover": s.num(4)}
		}
	}
	return t
}

func (e *Longbridge) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	list, err := e.quotes([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no quote for %s", symbol)
	}
	return list[0], nil
}

func (e *Longbridge) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "longbridge FetchTickers requires symbols")
	}
	return e.quotes(symbols, params)
}

func (e *Longbridge) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	market, err := e.loadMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	body, err := e.quoteCall(e.GetAccName(params), qcmdDepth, pbEnc{}.str(1, market.ID))
	if err != nil {
		return nil, err
	}
	m := pbDecode(body)
	return parseDepth(market.Symbol, m.msgs(2), m.msgs(3), limit, e.MilliSeconds()), nil
}

func parseDepth(symbol string, asks, bids []pbMsg, limit int, ts int64) *banexg.OrderBook {
	side := func(items []pbMsg) [][2]float64 {
		sort.SliceStable(items, func(i, j int) bool { return items[i].int(1) < items[j].int(1) })
		res := make([][2]float64, 0, len(items))
		for _, d := range items {
			res = append(res, [2]float64{d.num(2), float64(d.int(3))})
		}
		if limit > 0 && len(res) > limit {
			res = res[:limit]
		}
		return res
	}
	a, b := side(asks), side(bids)
	return banexg.NewOrderBook(symbol, ts, 0, a, b, 0, limit)
}

func (e *Longbridge) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	market, err := e.loadMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	native, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	period := int64(atoi(native))
	args := utils.SafeParams(params)
	adj, err := adjustType(utils.PopMapVal(args, banexg.ParamAdjust, banexg.AdjNone))
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	acc := e.GetAccName(args)
	n := min(limit, 1000)
	if n <= 0 {
		n = 100
		if since > 0 || until > 0 {
			n = 1000
		}
	}
	var res []*banexg.Kline
	switch {
	case since <= 0 && until <= 0:
		body, err := e.quoteCall(acc, qcmdCandle, pbEnc{}.str(1, market.ID).int(2, period).int(3, int64(n)).int(4, adj))
		if err != nil {
			return nil, err
		}
		res = parseCandles(pbDecode(body))
	case since > 0:
		loc, cur := marketLoc(marketOf(market.ID)), since
		for page := 0; page < 50; page++ {
			bars, err := e.histCandles(acc, market.ID, period, adj, dirForward, cur, n, loc)
			if err != nil {
				return nil, err
			}
			res = append(res, bars...)
			if len(bars) < n || limit > 0 && len(dedupKlines(res)) >= limit || until > 0 && bars[len(bars)-1].Time >= until {
				break
			}
			cur = bars[len(bars)-1].Time + 1
		}
	default:
		res, err = e.histCandles(acc, market.ID, period, adj, dirBackward, until, n, marketLoc(marketOf(market.ID)))
		if err != nil {
			return nil, err
		}
	}
	res = dedupKlines(res)
	out := res[:0]
	for _, k := range res {
		if (since <= 0 || k.Time >= since) && (until <= 0 || k.Time <= until) {
			out = append(out, k)
		}
	}
	if limit > 0 && len(out) > limit {
		if since > 0 {
			out = out[:limit]
		} else {
			out = out[len(out)-limit:]
		}
	}
	return out, nil
}

// adjustType maps ParamAdjust to Longbridge adjust_type: only none and forward adjustment exist.
func adjustType(mode string) (int64, *errs.Error) {
	switch mode {
	case banexg.AdjNone:
		return adjustNone, nil
	case banexg.AdjPre:
		return adjustForward, nil
	}
	return 0, errs.NewMsg(errs.CodeNotSupport, "longbridge candlesticks support adjust none/pre only, got %q", mode)
}

// histCandles queries history candlesticks by offset (cmd 27) from the local time of ms.
func (e *Longbridge) histCandles(acc, id string, period, adj int64, dir int64, ms int64, count int, loc *time.Location) ([]*banexg.Kline, *errs.Error) {
	t := time.UnixMilli(ms).In(loc)
	off := pbEnc{}.int(1, dir).str(2, t.Format("20060102")).int(4, int64(count))
	if period < 1000 {
		off = off.str(3, t.Format("1504"))
	}
	req := pbEnc{}.str(1, id).int(2, period).int(3, adj).int(4, queryByOffset).msg(5, off)
	body, err := e.quoteCall(acc, qcmdHistCandle, req)
	if err != nil {
		return nil, err
	}
	return parseCandles(pbDecode(body)), nil
}

// parseCandles reads a SecurityCandlestickResponse; US overnight bars are dropped.
func parseCandles(m pbMsg) []*banexg.Kline {
	var res []*banexg.Kline
	for _, c := range m.msgs(2) {
		if c.int(8) == 3 {
			continue
		}
		res = append(res, &banexg.Kline{Time: c.int(7) * 1000, Open: c.num(2), High: c.num(4), Low: c.num(3),
			Close: c.num(1), Volume: float64(c.int(5)), Quote: c.num(6)})
	}
	return res
}

func dedupKlines(ks []*banexg.Kline) []*banexg.Kline {
	sort.SliceStable(ks, func(i, j int) bool { return ks[i].Time < ks[j].Time })
	res := ks[:0]
	for _, k := range ks {
		if n := len(res); n == 0 || res[n-1].Time != k.Time {
			res = append(res, k)
		}
	}
	return res
}

// --- calendar ---

// calMarket resolves a symbol, MIC or market code to Longbridge's market (HK/US/CN/SG).
func calMarket(market string) (string, *errs.Error) {
	mkt := market
	if marketOf(market) != "" {
		mkt = marketOf(market)
	}
	switch mkt {
	case "XHKG", "HK":
		return "HK", nil
	case "XNAS", "XNYS", "XASE", "ARCX", "US":
		return "US", nil
	case "XSHG", "XSHE", "SH", "SZ", "CN":
		return "CN", nil
	case "XSES", "SG":
		return "SG", nil
	}
	return "", errs.NewMsg(errs.CodeUnsupportMarket, "longbridge calendar does not know market %q", market)
}

// calPastDays is how far back Longbridge serves trading days: "the most recent year" (quote API, trading days).
const calPastDays = 365

// calSpan is the range of dates the trading-day query knows at now: one year back, no documented limit ahead.
func calSpan(now int64, loc *time.Location) banexg.CalendarSpan {
	return banexg.CalendarSpan{From: time.UnixMilli(now).In(loc).AddDate(0, 0, -calPastDays).Format(time.DateOnly)}
}

// FetchCalendarSpan reports the dates FetchCalendar knows: the most recent year of past days. Longbridge documents
// no limit for upcoming days, so the end is open; days it has not published yet are simply absent.
func (e *Longbridge) FetchCalendarSpan(market string, params map[string]interface{}) (*banexg.CalendarSpan, *errs.Error) {
	mkt, err := calMarket(market)
	if err != nil {
		return nil, err
	}
	span := calSpan(e.MilliSeconds(), marketLoc(mkt))
	return &span, nil
}

// calRange is the first and last local date (midnights in loc) of a request, both included: startMS <= 0 is today,
// endMS <= 0 is 30 days after the start, and dates before the served year are cut off. ok is false when nothing is left.
func calRange(startMS, endMS, now int64, loc *time.Location) (from, to time.Time, ok bool) {
	date := func(ms int64) time.Time {
		y, m, d := time.UnixMilli(ms).In(loc).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, loc)
	}
	if startMS <= 0 {
		startMS = now
	}
	from = date(startMS)
	if endMS <= 0 {
		to = from.AddDate(0, 0, 30)
	} else {
		to = date(endMS)
	}
	if first := date(now).AddDate(0, 0, -calPastDays); from.Before(first) {
		from = first
	}
	return from, to, !from.After(to)
}

// calendarDays builds the trading days of the dates (yyyymmdd) Longbridge listed from the daily session template of
// the market: pre-market, regular and after-hours sessions. The overnight session of the template (20:00-04:00 US)
// is not listed: the source does not say on which nights it opens. On half days only the HK afternoon session is
// removed; the early close of other markets is not in the source, their sessions stay the full template.
func calendarDays(mkt string, loc *time.Location, tpl []pbMsg, dates []string, half map[string]bool) ([]*banexg.TradingDay, *errs.Error) {
	const layout = "20060102"
	var res []*banexg.TradingDay
	for _, d := range dates {
		day, err_ := time.ParseInLocation(layout, d, loc)
		if err_ != nil {
			continue
		}
		td := &banexg.TradingDay{Date: day.Format(time.DateOnly), HalfDay: half[d]}
		for _, s := range tpl {
			kind := sessionKind(s.int(3))
			if kind == banexg.SessionNight || td.HalfDay && mkt == "HK" && s.int(1) >= 1200 {
				continue
			}
			td.Sessions = append(td.Sessions, &banexg.TradingSession{Kind: kind, Start: hhmmAt(day, s.int(1)), End: hhmmAt(day, s.int(2))})
		}
		res = append(res, td)
	}
	return banexg.NormCalendar(res, loc)
}

// FetchCalendar returns the trading days of a market (a symbol, a MIC or HK/US/CN/SG) with their sessions (cmd 9
// trading days, cmd 8 daily sessions), see calendarDays. Both bounds are inclusive dates of the market's zone.
// Longbridge serves the most recent year of past days and the upcoming days it has published: earlier dates are
// left out (FetchCalendarSpan).
func (e *Longbridge) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	mkt, err := calMarket(market)
	if err != nil {
		return nil, err
	}
	acc := e.GetAccName(params)
	periods, err := e.tradePeriods(acc)
	if err != nil {
		return nil, err
	}
	loc := marketLoc(mkt)
	cur, end, ok := calRange(startMS, endMS, e.MilliSeconds(), loc)
	if !ok {
		return nil, nil
	}
	const layout = "20060102"
	var dates []string
	half := map[string]bool{}
	for !cur.After(end) {
		chunkEnd := cur.AddDate(0, 0, 27)
		if chunkEnd.After(end) {
			chunkEnd = end
		}
		body, err := e.quoteCall(acc, qcmdTradeDay, pbEnc{}.str(1, mkt).str(2, cur.Format(layout)).str(3, chunkEnd.Format(layout)))
		if err != nil {
			return nil, err
		}
		m := pbDecode(body)
		for _, d := range m.strs(2) { // half days are a list of their own, not repeated among the trading days
			half[d] = true
			dates = append(dates, d)
		}
		dates = append(dates, m.strs(1)...)
		cur = chunkEnd.AddDate(0, 0, 1)
	}
	return calendarDays(mkt, loc, periods[mkt], dates, half)
}

// tradePeriods returns the daily session template of every market (cmd 8), fetched once per account.
func (e *Longbridge) tradePeriods(acc string) (map[string][]pbMsg, *errs.Error) {
	e.tplLock.Lock()
	defer e.tplLock.Unlock()
	if res, ok := e.periods[acc]; ok {
		return res, nil
	}
	body, err := e.quoteCall(acc, qcmdTradePeriod, nil)
	if err != nil {
		return nil, err
	}
	res := map[string][]pbMsg{}
	for _, p := range pbDecode(body).msgs(1) {
		res[p.str(1)] = p.msgs(2)
	}
	if e.periods == nil {
		e.periods = map[string]map[string][]pbMsg{}
	}
	e.periods[acc] = res
	return res, nil
}

// addExtSessions appends the pre-market and after-hours sessions of the daily template to the regular sessions
// set by SetMic. The overnight session is not added: its weekdays are not part of the template. A failed template
// request leaves the markets with the regular sessions.
func (e *Longbridge) addExtSessions(acc string, markets []*banexg.Market) {
	periods, err := e.tradePeriods(acc)
	if err != nil {
		return
	}
	for _, m := range markets {
		mkt, err := calMarket(m.ID)
		if err != nil {
			continue
		}
		for _, s := range periods[mkt] {
			if kind := sessionKind(s.int(3)); kind == banexg.SessionPre || kind == banexg.SessionPost {
				m.Sessions = append(m.Sessions, banexg.SessionSpec{Kind: kind, Start: hhmmMin(s.int(1)), End: hhmmMin(s.int(2))})
			}
		}
	}
}

func hhmmMin(hhmm int64) int { return int(hhmm/100*60 + hhmm%100) }

func sessionKind(n int64) string {
	switch n {
	case 1:
		return banexg.SessionPre
	case 2:
		return banexg.SessionPost
	case 3:
		return banexg.SessionNight
	}
	return banexg.SessionRegular
}

// hhmmAt returns unix ms of the local clock time hhmm (e.g. 930) on the given day.
func hhmmAt(day time.Time, hhmm int64) int64 {
	y, mo, d := day.Date()
	return time.Date(y, mo, d, int(hhmm/100), int(hhmm%100), 0, 0, day.Location()).UnixMilli()
}
