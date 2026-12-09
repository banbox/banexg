package tushare

import (
	"sort"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// barSpec says which interface serves a timeframe.
type barSpec struct {
	method string
	freq   string // stk_mins freq, empty for daily or longer bars
}

func barSpecOf(asset, tf string) (*barSpec, *errs.Error) {
	if method, ok := barApis[asset][tf]; ok {
		return &barSpec{method: method}, nil
	}
	if freq, ok := timeFrames[tf]; ok && asset == banexg.AssetStock {
		return &barSpec{method: MethodStkMins, freq: freq}, nil
	}
	return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "tushare has no %q bars for asset %q", tf, asset)
}

// FetchOHLCV returns bars of stocks (1d, 1w, 1M from daily/weekly/monthly; 1m 5m 15m 30m 1h from stk_mins, which
// needs a separate permission), ETFs and indexes (1d only). Volume is in shares (Tushare reports lots of 100) and
// Quote in CNY (Tushare reports thousands). Prices are raw by default; params[banexg.ParamAdjust] (AdjPre/AdjPost)
// is computed from adj_factor (fund_adj for ETFs) like tushare.pro_bar does: the factor of each bar's trade date,
// with the last returned bar as the forward-adjusted reference. Indexes cannot be adjusted.
// Daily bars are stamped 00:00 Beijing time of the trade date, weekly and monthly bars at the first day of the
// period, intraday bars at their open time (Tushare reports the close time; the 09:30 row of 1m bars, the opening
// auction, is stamped 09:29). Without since and limit the latest 100 bars are returned.
// params["until"] (ms) bounds the end.
func (e *Tushare) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	spec, err := barSpecOf(market.Asset, timeframe)
	if err != nil {
		return nil, err
	}
	adjust, err := banexg.PopAdjust(args)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if adjust != banexg.AdjNone && adjApis[market.Asset] == "" {
		return nil, errs.NewMsg(errs.CodeNotSupport, "tushare has no adjustment factors for %s", market.Asset)
	}
	if since <= 0 && limit <= 0 {
		limit = defLimit
	}
	args["ts_code"] = market.ID
	layout, step, fields, dateKey, tfMS := dayLayout, 24*time.Hour, barFields, "trade_date", int64(0)
	if spec.freq != "" {
		layout, step, fields, dateKey = minLayout, time.Second, minFields, "trade_time"
		args["freq"] = spec.freq
		tfMS = int64(utils.TFToSecs(timeframe)) * 1000
	}
	if since > 0 {
		args["start_date"] = cnTime(since+tfMS, layout) // the interface filters by close time
	}
	if until > 0 {
		args["end_date"] = cnTime(until+tfMS, layout)
	}
	backLimit := 0 // newest `limit` bars: stop paging back once collected
	if since <= 0 {
		backLimit = limit
	}
	rows, err := e.fetchBack("FetchOHLCV", spec.method, args, fields, dateKey, layout, step, backLimit)
	if err != nil {
		return nil, err
	}
	klines := make([]*banexg.Kline, 0, len(rows))
	for _, r := range rows {
		if k := parseKline(r, spec, tfMS); k != nil {
			klines = append(klines, k)
		}
	}
	sort.Slice(klines, func(i, j int) bool { return klines[i].Time < klines[j].Time })
	if adjust != banexg.AdjNone && len(klines) > 0 {
		factors, err := e.fetchAdj("FetchOHLCV", market, cnTime(klines[0].Time, dayLayout), cnTime(klines[len(klines)-1].Time, dayLayout))
		if err != nil {
			return nil, err
		}
		klines = banexg.ApplyAdjust(klines, factors, adjust)
	}
	if timeframe == "1w" || timeframe == "1M" { // stamped with the trade date until now so factors match
		for i, k := range klines {
			c := *k
			c.Time = periodStart(k.Time, timeframe)
			klines[i] = &c
		}
	}
	if since > 0 {
		klines = klines[sort.Search(len(klines), func(i int) bool { return klines[i].Time >= since }):]
	}
	return utils.Clip(klines, since <= 0, limit), nil
}

// parseKline converts one row. Daily or longer bars: vol in lots, amount in thousands of CNY; stk_mins: shares
// and CNY.
func parseKline(r Row, spec *barSpec, tfMS int64) *banexg.Kline {
	k := &banexg.Kline{Open: num(r, "open"), High: num(r, "high"), Low: num(r, "low"), Close: num(r, "close")}
	if spec.freq == "" {
		k.Time = parseCn(dayLayout, str(r, "trade_date"))
		k.Volume, k.Quote = num(r, "vol")*lotSize, num(r, "amount")*1000
	} else {
		k.Time = parseCn(minLayout, str(r, "trade_time")) - tfMS
		k.Volume, k.Quote = num(r, "vol"), num(r, "amount")
	}
	if k.Time <= 0 {
		return nil
	}
	return k
}

// periodStart is the first day of the week (Monday) or month containing a trade date, 00:00 Beijing time.
func periodStart(ms int64, tf string) int64 {
	t := time.UnixMilli(ms).In(cnLoc)
	if tf == "1M" {
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, cnLoc).UnixMilli()
	}
	return time.Date(t.Year(), t.Month(), t.Day()-(int(t.Weekday())+6)%7, 0, 0, 0, 0, cnLoc).UnixMilli()
}
