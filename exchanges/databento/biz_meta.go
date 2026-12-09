package databento

import (
	"strconv"
	"strings"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchDatasetRange returns the time range the dataset (params[banexg.ParamFeed], default the Dataset option) is
// available for, plus the range of each schema. The call is free of charge.
func (e *Databento) FetchDatasetRange(params map[string]interface{}) (*DatasetRange, *errs.Error) {
	args := utils.SafeParams(params)
	dataset := e.dataset(args)
	content, err := e.call("FetchDatasetRange", MethodDatasetRange, args, "dataset", dataset)
	if err != nil {
		return nil, err
	}
	var rsp rangeRsp
	if err = utils.UnmarshalTo([]byte(content), &rsp); err != nil {
		return nil, err
	}
	res := &DatasetRange{Dataset: dataset, Start: parseISO(rsp.Start), End: parseISO(rsp.End), Schemas: map[string][2]int64{}}
	for name, r := range rsp.Schema {
		res.Schemas[name] = [2]int64{parseISO(r["start"]), parseISO(r["end"])}
	}
	if res.End <= 0 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "databento: no range for dataset %s", dataset)
	}
	return res, nil
}

// availRange is the available [start, end) of a schema: its own range, else the dataset range.
func (e *Databento) availRange(schema string, args map[string]interface{}) (start, end int64, err *errs.Error) {
	rng, err := e.FetchDatasetRange(args)
	if err != nil {
		return 0, 0, err
	}
	if r, ok := rng.Schemas[schema]; ok && r[1] > 0 {
		return r[0], r[1], nil
	}
	return rng.Start, rng.End, nil
}

// EstimateCost returns the cost in US dollars of a get_range request (metadata.get_cost, free of charge) so that
// callers can check it before fetching: schema is a Databento schema ("ohlcv-1m", "statistics", "definition") or a
// timeframe ("1m"); the range is [startMS, endMS). Flat rate plans are respected by the server.
func (e *Databento) EstimateCost(symbol, schema string, startMS, endMS int64, params map[string]interface{}) (float64, *errs.Error) {
	args := utils.SafeParams(params)
	dataset := e.dataset(args)
	if name, ok := e.TimeFrames[schema]; ok {
		schema = name
	}
	stype, symbols := e.querySyms(symbol)
	content, err := e.call("EstimateCost", MethodGetCost, args, "dataset", dataset, "schema", schema, "stype_in", stype, "stype_out", "instrument_id",
		"symbols", symbols, "start", ms2ns(startMS), "end", ms2ns(endMS))
	if err != nil {
		return 0, err
	}
	cost, perr := strconv.ParseFloat(strings.TrimSpace(content), 64)
	if perr != nil {
		return 0, errs.NewMsg(errs.CodeInvalidResponse, "databento: bad cost %q", content)
	}
	return cost, nil
}
