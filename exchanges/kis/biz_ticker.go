package kis

import (
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	dayPageMax   = 100 // rows per daily chart call
	minPageMax   = 120 // rows per minute chart call
	defBarsLimit = 100
	maxEmptyDays = 10 // consecutive days without minute bars before the lookback stops
	bookDepth    = 10
	dayMS        = 24 * 3600 * 1000
	openMS       = 9 * 3600 * 1000 // the regular session opens at 09:00; intraday buckets start there
)

var tfPattern = regexp.MustCompile(`^(\d+)([mhdwM])$`)

func (e *Kis) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	return tickers[0], nil
}

// FetchTickers builds tickers from the current price API, one call per symbol (KIS has no list-all endpoint).
// The price API carries no best bid and ask: use FetchOrderBook for them.
func (e *Kis) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "kis FetchTickers needs symbols")
	}
	args := utils.SafeParams(params)
	_, v, err := e.exchangeOf(args)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Ticker, len(symbols))
	for i, sym := range symbols {
		m, err := e.marketOf(sym)
		if err != nil {
			return nil, err
		}
		rsp, _, err := e.call("FetchTickers", MethodPrice, trPrice, banexg.AccParams(args,
			"FID_COND_MRKT_DIV_CODE", v.div, "FID_INPUT_ISCD", m.ID))
		if err != nil {
			return nil, err
		}
		o, info, err := utils.DecodeItem[priceOut](rsp.Output)
		if err != nil {
			return nil, err
		}
		res[i] = e.parsePrice(m.Symbol, o, info)
	}
	return res, nil
}

func (e *Kis) parsePrice(symbol string, o *priceOut, info *banexg.Info) *banexg.Ticker {
	last, prev := float64(o.Last), float64(o.BasePx)
	t := &banexg.Ticker{
		Symbol: symbol, TimeStamp: e.MilliSeconds(), Info: info,
		High: float64(o.High), Low: float64(o.Low), Open: float64(o.Open), Close: last, Last: last,
		BaseVolume: float64(o.Volume), QuoteVolume: float64(o.Amount), Vwap: float64(o.Vwap),
		UpperLimit: float64(o.Upper), LowerLimit: float64(o.Lower), PreviousClose: prev,
		Change: signedChange(float64(o.Change), o.Sign), Percentage: signedChange(float64(o.Pct), o.Sign),
	}
	if o.TempStop == "Y" {
		t.Status = banexg.StatusSuspended
	}
	if prev > 0 { // the reference price of the day is exact where the change fields are rounded
		t.Change = last - prev
		t.Percentage = t.Change / prev * 100
	}
	return t
}

// FetchOrderBook returns the 10 level book of the stock.
func (e *Kis) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	_, v, err := e.exchangeOf(args)
	if err != nil {
		return nil, err
	}
	rsp, _, err := e.call("FetchOrderBook", MethodAskingPrice, trAskingPrice, banexg.AccParams(args,
		"FID_COND_MRKT_DIV_CODE", v.div, "FID_INPUT_ISCD", market.ID))
	if err != nil {
		return nil, err
	}
	var row map[string]utils.Str
	if err = utils.UnmarshalTo(rsp.Output1, &row); err != nil {
		return nil, err
	}
	depth := bookDepth
	if limit > 0 {
		depth = min(limit, bookDepth)
	}
	get := func(name string, i int) float64 { return utils.StrToFloat(string(row[name+strconv.Itoa(i)])) }
	var asks, bids [][2]float64
	for i := 1; i <= depth; i++ {
		if p := get("askp", i); p > 0 {
			asks = append(asks, [2]float64{p, get("askp_rsqn", i)})
		}
		if p := get("bidp", i); p > 0 {
			bids = append(bids, [2]float64{p, get("bidp_rsqn", i)})
		}
	}
	ts := seoulMS(seoulDate(e.MilliSeconds()), string(row["aspr_acpt_hour"]))
	if ts == 0 {
		ts = e.MilliSeconds()
	}
	return newBook(market.Symbol, ts, depth, asks, bids), nil
}

func newBook(symbol string, ts int64, limit int, asks, bids [][2]float64) *banexg.OrderBook {
	return banexg.NewOrderBook(symbol, ts, 0, asks, bids, 0, limit)
}

// FetchOHLCV returns bars of a stock, ascending. 1d comes from the daily chart, 1w and 1M are built from daily bars,
// minute and hour timeframes (any multiple of 1m) are built from the 1m chart, which KIS keeps for about a year.
// Prices are raw by default; params[banexg.ParamAdjust] = AdjPre asks KIS for its adjusted prices (splits, rights and
// bonus issues, latest price unchanged) on daily based timeframes; AdjPost is not supported. params["until"] (ms) bounds
// the end; without since and limit the latest 100 bars are returned.
func (e *Kis) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	_, v, err := e.exchangeOf(args)
	if err != nil {
		return nil, err
	}
	sub := tfPattern.FindStringSubmatch(timeframe)
	if sub == nil {
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "kis does not support timeframe %q", timeframe)
	}
	n, _ := strconv.Atoi(sub[1])
	adjust := utils.PopMapVal(args, banexg.ParamAdjust, banexg.AdjNone)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if until <= 0 {
		until = e.MilliSeconds()
	}
	if since <= 0 && limit <= 0 {
		limit = defBarsLimit
	}
	var bars []*banexg.Kline
	switch {
	case n < 1 || n > 1 && sub[2] != "m" && sub[2] != "h":
		return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "kis does not support timeframe %q", timeframe)
	case sub[2] == "m" || sub[2] == "h":
		if adjust != banexg.AdjNone {
			return nil, errs.NewMsg(errs.CodeNotSupport, "kis minute bars are raw only")
		}
		step := int64(n) * 60000
		if sub[2] == "h" {
			step *= 60
		}
		bars, err = e.fetchMinutes(market, v, args, since, until, limit, step)
	default:
		var orgAdj string
		if orgAdj, err = daySetting(adjust); err != nil {
			return nil, err
		}
		per := map[string]int{"d": 1, "w": 6, "M": 23}[sub[2]]
		var days []*banexg.Kline
		if days, err = e.fetchDays(market, v, args, orgAdj, since, until, limit*per); err == nil {
			bars = aggregate(days, map[string]func(int64) int64{"d": dayStart, "w": weekStart, "M": monthStart}[sub[2]])
		}
	}
	if err != nil {
		return nil, err
	}
	return trimBars(bars, since, limit), nil
}

// daySetting maps the adjust param to FID_ORG_ADJ_PRC (0 adjusted price, 1 original price).
func daySetting(adjust string) (string, *errs.Error) {
	switch adjust {
	case banexg.AdjNone:
		return "1", nil
	case banexg.AdjPre:
		return "0", nil
	case banexg.AdjPost:
		return "", errs.NewMsg(errs.CodeNotSupport, "kis cannot serve backward adjusted (post) prices")
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "invalid adjust %q", adjust)
}

// trimBars keeps the bars from since on, and the first limit of them, or the last limit when since is not set.
func trimBars(bars []*banexg.Kline, since int64, limit int) []*banexg.Kline {
	i := sort.Search(len(bars), func(i int) bool { return bars[i].Time >= since })
	bars = bars[i:]
	if limit > 0 && len(bars) > limit {
		if since > 0 {
			return bars[:limit]
		}
		return bars[len(bars)-limit:]
	}
	return bars
}

// dayStart, weekStart and monthStart return the Seoul midnight that opens the day, ISO week (Monday) and month of t.
func dayStart(t int64) int64 { return (t+9*3600000)/dayMS*dayMS - 9*3600000 }
func weekStart(t int64) int64 {
	d := dayStart(t)
	back := (int(time.UnixMilli(d).In(seoul).Weekday()) + 6) % 7
	return d - int64(back)*dayMS
}
func monthStart(t int64) int64 {
	y, m, _ := time.UnixMilli(t).In(seoul).Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, seoul).UnixMilli()
}

// aggregate merges ascending bars into the buckets named by start.
func aggregate(bars []*banexg.Kline, start func(int64) int64) []*banexg.Kline {
	var res []*banexg.Kline
	for _, b := range bars {
		t := start(b.Time)
		if n := len(res); n > 0 && res[n-1].Time == t {
			c := res[n-1]
			c.High, c.Low, c.Close = max(c.High, b.High), min(c.Low, b.Low), b.Close
			c.Volume, c.Quote = c.Volume+b.Volume, c.Quote+b.Quote
			continue
		}
		c := *b
		c.Time = t
		res = append(res, &c)
	}
	return res
}

// fetchDays pages the daily chart backwards from until. It stops at since, or once need bars are collected.
func (e *Kis) fetchDays(m *banexg.Market, v venue, args map[string]interface{}, orgAdj string, since, until int64, need int) ([]*banexg.Kline, *errs.Error) {
	from := "00000101"
	if since > 0 {
		from = seoulDate(since)
	}
	end := seoulDate(until)
	var res []*banexg.Kline
	for {
		rsp, _, err := e.call("FetchOHLCV", MethodDailyChart, trDailyChart, banexg.AccParams(args,
			"FID_COND_MRKT_DIV_CODE", v.div, "FID_INPUT_ISCD", m.ID, "FID_INPUT_DATE_1", from,
			"FID_INPUT_DATE_2", end, "FID_PERIOD_DIV_CODE", "D", "FID_ORG_ADJ_PRC", orgAdj))
		if err != nil {
			return nil, err
		}
		rows, _, err := utils.DecodeList[dayBar](rsp.Output2)
		if err != nil {
			return nil, err
		}
		oldest := ""
		for _, r := range rows { // newest first; empty rows (non trading days) carry no date
			if r.Date == "" {
				continue
			}
			res = append(res, &banexg.Kline{Time: seoulMS(r.Date, ""), Open: float64(r.Open), High: float64(r.High),
				Low: float64(r.Low), Close: float64(r.Close), Volume: float64(r.Volume), Quote: float64(r.Amount)})
			oldest = r.Date
		}
		if oldest == "" || oldest <= from || len(rows) < dayPageMax || need > 0 && len(res) >= need {
			break
		}
		prev := time.UnixMilli(seoulMS(oldest, "")).In(seoul).AddDate(0, 0, -1)
		end = prev.Format("20060102")
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	return res, nil
}

// fetchMinutes builds bars of step milliseconds from the 1m chart, going back day by day from until.
func (e *Kis) fetchMinutes(m *banexg.Market, v venue, args map[string]interface{}, since, until int64, limit int, step int64) ([]*banexg.Kline, *errs.Error) {
	var mins []*banexg.Kline
	day, hour, empty := seoulDate(until), time.UnixMilli(until).In(seoul).Format("150405"), 0
	need := 0
	if since <= 0 {
		need = limit * int(step/60000) // minutes of the newest limit bars, may span partial buckets
	}
	for empty < maxEmptyDays && (since <= 0 || day >= seoulDate(since)) && (need <= 0 || len(mins) < need+int(step/60000)) {
		rsp, _, err := e.call("FetchOHLCV", MethodMinuteChart, trMinuteChart, banexg.AccParams(args,
			"FID_COND_MRKT_DIV_CODE", v.div, "FID_INPUT_ISCD", m.ID, "FID_INPUT_HOUR_1", hour,
			"FID_INPUT_DATE_1", day, "FID_PW_DATA_INCU_YN", "N", "FID_FAKE_TICK_INCU_YN", ""))
		if err != nil {
			return nil, err
		}
		rows, _, err := utils.DecodeList[minBar](rsp.Output2)
		if err != nil {
			return nil, err
		}
		oldest := ""
		for _, r := range rows { // newest first
			if r.Date != day || r.Hour == "" {
				continue
			}
			mins = append(mins, &banexg.Kline{Time: seoulMS(r.Date, r.Hour), Open: float64(r.Open), High: float64(r.High),
				Low: float64(r.Low), Close: float64(r.Close), Volume: float64(r.Volume), Quote: float64(r.Amount)})
			oldest = r.Hour
		}
		if oldest != "" && len(rows) >= minPageMax && oldest > "000100" {
			t := time.UnixMilli(seoulMS(day, oldest)).In(seoul).Add(-time.Minute)
			hour = t.Format("150405")
			continue
		}
		if oldest == "" {
			empty++
		} else {
			empty = 0
		}
		prev := time.UnixMilli(seoulMS(day, "")).In(seoul).AddDate(0, 0, -1)
		day, hour = prev.Format("20060102"), "235959"
	}
	sort.Slice(mins, func(i, j int) bool { return mins[i].Time < mins[j].Time })
	mins = dedupe(mins)
	return aggregate(mins, minuteBucket(step)), nil
}

// minuteBucket returns the start of the step millisecond bucket of t; buckets of a day start at the 09:00 open.
func minuteBucket(step int64) func(int64) int64 {
	return func(t int64) int64 {
		d := dayStart(t)
		off := t - d - openMS
		return d + openMS + off - ((off%step)+step)%step
	}
}

// dedupe drops repeated bars of the same time from ascending bars (page borders can overlap).
func dedupe(bars []*banexg.Kline) []*banexg.Kline {
	res := bars[:0]
	for i, b := range bars {
		if i == 0 || b.Time != bars[i-1].Time {
			res = append(res, b)
		}
	}
	return res
}
