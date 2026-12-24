package binance

import (
	"context"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var _ banexg.ServerClockFetcher = (*Binance)(nil)

const minServerTimeMS = 1_577_836_800_000 // 2020-01-01: anything smaller is not a time in ms

// FetchServerTime reads the venue clock of the market type (params: ParamMarket, ParamContext) from the
// public time endpoint of its API family.
func (e *Binance) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	args := utils.SafeParams(params)
	ctx := context.Background()
	if raw, ok := args[banexg.ParamContext].(context.Context); ok && raw != nil {
		ctx = raw
	}
	delete(args, banexg.ParamContext)
	marketType, _ := e.GetArgsMarketType(args, "")
	method := MethodPublicGetTime
	switch marketType {
	case banexg.MarketLinear, banexg.MarketSwap, banexg.MarketFuture:
		method = MethodFapiPublicGetTime
	case banexg.MarketInverse:
		method = MethodDapiPublicGetTime
	case banexg.MarketOption:
		method = MethodEapiPublicGetTime
	}
	tryNum := utils.PopMapVal(args, banexg.ParamRetry, 1)
	rsp := e.RequestApiRetry(ctx, method, map[string]interface{}{}, tryNum)
	if rsp.Error != nil {
		return 0, rsp.Error
	}
	var body struct {
		ServerTime int64 `json:"serverTime"`
	}
	if err := utils.UnmarshalString(rsp.Content, &body, utils.JsonNumDefault); err != nil {
		return 0, errs.New(errs.CodeUnmarshalFail, err)
	}
	if body.ServerTime < minServerTimeMS {
		return 0, errs.NewMsg(errs.CodeUnmarshalFail, "%s time endpoint returned no usable serverTime", e.ID)
	}
	return body.ServerTime, nil
}
