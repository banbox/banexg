package eodhd

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchOHLCV returns bars in ascending order. Timeframes: 1d, 1w, 1M from /eod (stamped 00:00 local time of the
// exchange of the first day of the period: the day, the Monday, the 1st), and 1m, 5m, 15m, 30m, 1h from /intraday (stamped
// at the bar start; US 1m bars include pre-market and after-hours, history starts 2004 for US 1m and 2020-10 for
// the rest; each request costs 5 API calls). Without since the latest `limit` bars are returned (default 100);
// params["until"] (ms) bounds the end. Volume is in shares; Quote is not reported and stays 0.
// Prices are raw. params[banexg.ParamAdjust] (AdjPre/AdjPost) of 1d/1w/1M bars comes from EODHD's own
// adjusted_close (splits and dividends) as the ratio adjusted_close/close of each bar; intraday bars use the
// factors of FetchAdjFactors. The reference is the range itself: AdjPre keeps the latest returned bar, AdjPost
// the earliest. EODHD builds weekly and monthly bars only from the days inside the requested range, so the
// range starts at the first day of the period and a bar of an explicit mid-period until is partial.
func (e *EODHD) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args := utils.SafeParams(params)
	adjust, err := banexg.PopAdjust(args)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if since <= 0 && limit <= 0 {
		limit = defLimit
	}
	id, loc := idOf(symbol), locOf(symbol)
	native, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	var klines []*banexg.Kline
	if days, ok := intradayDays[timeframe]; !ok {
		bars, err := e.eodRange(id, native, timeframe, loc, since, until, limit, args)
		if err != nil {
			return nil, err
		}
		klines = eodKlines(trimBars(bars, timeframe, loc, since, until), timeframe, loc, adjust)
	} else {
		if klines, err = e.intradayRange(id, native, days, since, until, limit, args); err != nil {
			return nil, err
		}
		if adjust != banexg.AdjNone && len(klines) > 0 {
			factors, err := e.FetchAdjFactors(symbol, 0, 0, args)
			if err != nil {
				return nil, err
			}
			klines = banexg.ApplyAdjust(klines, rebaseFactors(factors, klines[0].Time), adjust)
		}
	}
	if since > 0 {
		klines = klines[sort.Search(len(klines), func(i int) bool { return klines[i].Time >= since }):]
	}
	if until > 0 {
		klines = klines[:sort.Search(len(klines), func(i int) bool { return klines[i].Time > until })]
	}
	return utils.Clip(klines, since <= 0, limit), nil
}

// eodFetch queries /eod; empty from or to leave that side open.
func (e *EODHD) eodFetch(caller, id, period, from, to string, args map[string]interface{}) ([]*eodBar, *errs.Error) {
	q := []interface{}{"period", period, "order", "a"}
	if from != "" {
		q = append(q, "from", from)
	}
	if to != "" {
		q = append(q, "to", to)
	}
	content, err := e.get(caller, MethodEOD, id, args, q...)
	if err != nil {
		return nil, err
	}
	bars, _, err := utils.DecodeList[eodBar](json.RawMessage(content))
	return bars, err
}

// eodRange returns the bars covering since..until, or the latest `limit` bars ending at until when since is 0:
// the request starts at an estimate of the days needed and widens fourfold until enough bars come back.
func (e *EODHD) eodRange(id, period, tf string, loc *time.Location, since, until int64, limit int, args map[string]interface{}) ([]*eodBar, *errs.Error) {
	to := ""
	if until > 0 {
		to = banexg.DateStr(until, loc)
	}
	if since > 0 {
		return e.eodFetch("FetchOHLCV", id, period, banexg.DateStr(periodStart(since, tf, loc), loc), to, args)
	}
	end := until
	if end <= 0 {
		end = e.MilliSeconds()
	}
	days := map[string]int{"1d": limit*3/2 + 10, "1w": limit*7 + 14, "1M": limit*31 + 31}[tf]
	for {
		from := firstDate
		if start := end - int64(days)*dayMS; start > banexg.DateMS(firstDate, utc) {
			from = banexg.DateStr(periodStart(start, tf, loc), loc)
		}
		bars, err := e.eodFetch("FetchOHLCV", id, period, from, to, args)
		if err != nil || len(bars) >= limit || from == firstDate {
			return bars, err
		}
		days *= 4
	}
}

// trimBars keeps the bars stamped within [since, until] so that the adjustment reference is the returned range.
func trimBars(bars []*eodBar, tf string, loc *time.Location, since, until int64) []*eodBar {
	res := make([]*eodBar, 0, len(bars))
	for _, b := range bars {
		ms := periodStart(banexg.DateMS(b.Date, loc), tf, loc)
		if ms > 0 && ms >= since && (until <= 0 || ms <= until) {
			res = append(res, b)
		}
	}
	return res
}

// eodKlines converts bars, applying the adjustment ratios adjusted_close/close relative to the first (AdjPost) or
// last (AdjPre) bar.
func eodKlines(bars []*eodBar, tf string, loc *time.Location, adjust string) []*banexg.Kline {
	ratio := func(b *eodBar) float64 {
		if b.Close <= 0 || b.AdjustedClose <= 0 {
			return 1
		}
		return float64(b.AdjustedClose / b.Close)
	}
	base := 1.0
	switch {
	case adjust == banexg.AdjPre && len(bars) > 0:
		base = ratio(bars[len(bars)-1])
	case adjust == banexg.AdjPost && len(bars) > 0:
		base = ratio(bars[0])
	}
	res := make([]*banexg.Kline, 0, len(bars))
	for _, b := range bars {
		ms := banexg.DateMS(b.Date, loc)
		if ms <= 0 {
			continue
		}
		r := 1.0
		if adjust != banexg.AdjNone {
			r = ratio(b) / base
		}
		res = append(res, &banexg.Kline{Time: periodStart(ms, tf, loc), Open: float64(b.Open) * r, High: float64(b.High) * r,
			Low: float64(b.Low) * r, Close: float64(b.Close) * r, Volume: float64(b.Volume)})
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	return res
}

// rebaseFactors makes cumulative factors relative to the bar at firstBar: the factor in effect there becomes 1 and
// only later factors remain, as ApplyAdjust expects for a range.
func rebaseFactors(factors []*banexg.AdjFactor, firstBar int64) []*banexg.AdjFactor {
	f0 := 1.0
	var res []*banexg.AdjFactor
	for _, f := range factors {
		if f.Time <= firstBar {
			f0 = f.Factor
		}
	}
	for _, f := range factors {
		if f.Time > firstBar {
			res = append(res, &banexg.AdjFactor{Time: f.Time, Factor: f.Factor / f0})
		}
	}
	return res
}

func (e *EODHD) intradayFetch(id, interval string, from, to int64, args map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	content, err := e.get("FetchOHLCV", MethodIntraday, id, args, "interval", interval, "from", from, "to", to)
	if err != nil {
		return nil, err
	}
	var bars []intraBar
	if err = utils.UnmarshalTo([]byte(content), &bars); err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, len(bars))
	for i, b := range bars {
		res[i] = &banexg.Kline{Time: b.Timestamp * 1000, Open: float64(b.Open), High: float64(b.High), Low: float64(b.Low),
			Close: float64(b.Close), Volume: float64(b.Volume)}
	}
	return res, nil
}

// intradayRange pages through windows of the documented maximum range: forward from since, or backward from
// until (default now) until `limit` bars are found, the data starts, or empty windows follow data.
func (e *EODHD) intradayRange(id, interval string, days int, since, until int64, limit int, args map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	win := int64(days) * 86400
	to := until / 1000
	if until <= 0 {
		to = e.MilliSeconds() / 1000
	}
	var res []*banexg.Kline
	if since > 0 {
		for from := since / 1000; from <= to && (limit <= 0 || len(res) < limit); from += win + 1 {
			part, err := e.intradayFetch(id, interval, from, min(from+win, to), args)
			if err != nil {
				return nil, err
			}
			res = append(res, part...)
		}
		return res, nil
	}
	empty := 0
	for end := to; end >= intradayFrom && len(res) < limit; end -= win + 1 {
		from := max(end-win, intradayFrom)
		part, err := e.intradayFetch(id, interval, from, end, args)
		if err != nil {
			return nil, err
		}
		if len(part) == 0 {
			if empty++; len(res) > 0 || empty >= maxEmptyWins {
				break
			}
		}
		res = append(part, res...)
	}
	return res, nil
}
