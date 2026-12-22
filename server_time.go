package banexg

import (
	"context"
	"strconv"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// RequestServerTime implements ServerClockFetcher for an adapter whose public time endpoint is registered as
// method. path walks the JSON reply to the timestamp (a key, or an index into an array); it may be a number or
// a string, in milliseconds or seconds. Whole seconds are taken at their middle. params: ParamContext,
// ParamRetry.
func (e *Exchange) RequestServerTime(method string, params map[string]interface{}, path ...string) (int64, *errs.Error) {
	args := utils.SafeParams(params)
	ctx := context.Background()
	if raw, ok := args[ParamContext].(context.Context); ok && raw != nil {
		ctx = raw
	}
	tryNum := utils.PopMapVal(args, ParamRetry, 1)
	rsp := e.RequestApiRetry(ctx, method, map[string]interface{}{}, tryNum)
	if rsp.Error != nil {
		return 0, rsp.Error
	}
	return parseServerTime(rsp.Content, path)
}

func parseServerTime(content string, path []string) (int64, *errs.Error) {
	var node interface{}
	if err := utils.UnmarshalString(content, &node, utils.JsonNumStr); err != nil {
		return 0, errs.New(errs.CodeUnmarshalFail, err)
	}
	for _, key := range path {
		switch v := node.(type) {
		case map[string]interface{}:
			node = v[key]
		case []interface{}:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) {
				return 0, errs.NewMsg(errs.CodeUnmarshalFail, "time reply has no %q: %s", key, content)
			}
			node = v[i]
		default:
			node = nil
		}
	}
	var text string
	switch v := node.(type) {
	case string:
		text = v
	case interface{ String() string }:
		text = v.String()
	case float64:
		text = strconv.FormatFloat(v, 'f', -1, 64)
	}
	stamp, err := strconv.ParseFloat(text, 64)
	if err != nil || stamp <= 0 {
		return 0, errs.NewMsg(errs.CodeUnmarshalFail, "time reply has no timestamp: %s", content)
	}
	if stamp < 1e11 {
		if stamp == float64(int64(stamp)) {
			stamp += 0.5
		}
		stamp *= 1000
	}
	return int64(stamp), nil
}
