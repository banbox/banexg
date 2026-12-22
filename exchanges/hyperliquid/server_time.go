package hyperliquid

import (
	"context"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var _ banexg.ServerClockFetcher = (*Hyperliquid)(nil)

// FetchServerTime reads the venue clock, which the info endpoint reports with the exchange status.
func (e *Hyperliquid) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	args := utils.SafeParams(params)
	ctx := context.Background()
	if raw, ok := args[banexg.ParamContext].(context.Context); ok && raw != nil {
		ctx = raw
	}
	tryNum := utils.PopMapVal(args, banexg.ParamRetry, 1)
	res := e.RequestApiRetryAdv(ctx, MethodInfo, map[string]interface{}{"type": "exchangeStatus"}, tryNum, false, false)
	if res.Error != nil {
		return 0, res.Error
	}
	var status struct {
		Time int64 `json:"time"`
	}
	if err := decode(res.Content, &status); err != nil {
		return 0, err
	}
	if status.Time <= 0 {
		return 0, errs.NewMsg(errs.CodeUnmarshalFail, "exchangeStatus returned no time: %s", res.Content)
	}
	return status.Time, nil
}
