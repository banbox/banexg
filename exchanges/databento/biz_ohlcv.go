package databento

import (
	"sort"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchOHLCV returns bars in ascending order. Timeframes: 1s, 1m, 1h, 1d (Databento's ohlcv-* schemas; other
// multiples are not built). symbol is a raw symbol (ESZ6), a standard symbol (ES2612) or a continuous symbol
// (ES.c.0, ES.v.0, ES.n.0: unadjusted, the instrument changes at each roll). Bars are stamped at the bar start
// (ts_event); there are no empty bars, a period without trades is missing. ohlcv-1d is based on UTC dates and on the
// electronic session only. Prices are unadjusted; Volume is in contracts, Quote is 0.
// With since the bars from since on are returned (limit caps their number); without since the latest `limit`
// bars (default 100) ending at params[banexg.ParamUntil] (inclusive, default the end of the available data).
// The range is clipped to the schema's available range (metadata.get_dataset_range); every request is billed
// per byte, see EstimateCost. The latest-N form starts with a window of 1.5x the bars needed and triples it
// while too few bars come back, so it can bill more than the bars returned.
func (e *Databento) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	schema, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	args := utils.SafeParams(params)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	dataset := e.dataset(args)
	stype, symbols := e.querySyms(symbol)
	dataStart, end, err := e.availRange(schema, banexg.AccParams(args, banexg.ParamFeed, dataset))
	if err != nil {
		return nil, err
	}
	if until > 0 && until+1 < end {
		end = until + 1
	}
	fetch := func(start int64, n int) ([]*ohlcvRec, *errs.Error) {
		return fetchRows[ohlcvRec](e, "FetchOHLCV", dataset, schema, stype, symbols, start, end, n, args)
	}
	var recs []*ohlcvRec
	if since > 0 {
		start := max(since, dataStart)
		if start >= end {
			return nil, nil
		}
		recs, err = fetch(start, limit)
	} else {
		if limit <= 0 {
			limit = defLimit
		}
		recs, err = backfill(dataStart, end, int64(utils.TFToSecs(timeframe))*1000*int64(limit)*3/2, limit, func(start int64) ([]*ohlcvRec, *errs.Error) {
			return fetch(start, 0)
		})
	}
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Kline, 0, len(recs))
	for _, r := range recs {
		o, ok1 := px(r.Open)
		h, ok2 := px(r.High)
		l, ok3 := px(r.Low)
		c, ok4 := px(r.Close)
		if ms := tsMS(r.Hd.TsEvent); ms > 0 && ok1 && ok2 && ok3 && ok4 {
			res = append(res, &banexg.Kline{Time: ms, Open: o, High: h, Low: l, Close: c, Volume: float64(i64(r.Volume))})
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	if since <= 0 && len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}
