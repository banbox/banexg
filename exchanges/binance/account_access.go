package binance

import (
	"context"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Binance) FetchAccountAccess(params map[string]interface{}) (*banexg.AccountAccess, *errs.Error) {
	params = utils.SafeParams(params)
	ctx := banexg.ContextFromParams(params)
	args := utils.SafeParams(params)
	res := &banexg.AccountAccess{}
	if bal, ok := args[banexg.ParamBalance].(*banexg.Balances); ok && bal != nil {
		banexg.FillAccountAccessFromInfo(res, bal.Info)
	}
	// Remove internal params that should not be sent to API
	delete(args, banexg.ParamBalance)
	if e.Hosts.TestNet || e.Apis[MethodSapiGetAccountApiRestrictions] == nil {
		// no sapi (test environments, aster): use what the balance payload told
		e.fillPosMode(ctx, args, res)
		return res, nil
	}
	rsp := e.RequestApiRetry(ctx, MethodSapiGetAccountApiRestrictions, args, e.GetRetryNum("FetchAccountAccess", 1))
	err := rsp.Error
	if err != nil {
		if res.HasAny() {
			return res, nil
		}
		return res, err
	}
	var raw map[string]interface{}
	info, err2 := utils.UnmarshalStringMap(rsp.Content, &raw)
	if err2 != nil {
		if res.HasAny() {
			return res, nil
		}
		return res, errs.New(errs.CodeUnmarshalFail, err2)
	}
	if res.Info == nil {
		res.Info = info
	}
	if val, ok := banexg.BoolFromInfo(info.Map(), "ipRestrict", "ipRestriction"); ok {
		res.IPKnown = true
		res.IPAny = !val
	}
	if banexg.IsContract(e.MarketType) {
		if val, ok := banexg.BoolFromInfo(info.Map(), "enableFutures"); ok {
			res.TradeKnown = true
			res.TradeAllowed = val
		}
	}
	if !res.TradeKnown {
		if val, ok := banexg.BoolFromInfo(info.Map(), "enableSpotAndMarginTrading", "enableTrading", "canTrade", "tradeEnabled"); ok {
			res.TradeKnown = true
			res.TradeAllowed = val
		}
	}
	if val, ok := banexg.BoolFromInfo(info.Map(), "enableWithdrawals", "canWithdraw", "withdrawEnable", "withdrawEnabled"); ok {
		res.WithdrawKnown = true
		res.WithdrawAllowed = val
	}
	e.fillPosMode(ctx, args, res)
	return res, nil
}

func (e *Binance) fillPosMode(ctx context.Context, args map[string]interface{}, res *banexg.AccountAccess) {
	if banexg.IsContract(e.MarketType) && res.PosMode == "" {
		method := ""
		switch e.MarketType {
		case banexg.MarketLinear, banexg.MarketSwap, banexg.MarketFuture:
			method = MethodFapiPrivateGetPositionSideDual
		case banexg.MarketInverse:
			method = MethodDapiPrivateGetPositionSideDual
		}
		if method != "" {
			rsp := e.RequestApiRetry(ctx, method, args, e.GetRetryNum("FetchAccountAccess", 1))
			if rsp.Error == nil {
				var raw map[string]interface{}
				info, err := utils.UnmarshalStringMap(rsp.Content, &raw)
				if err == nil {
					if val, ok := banexg.BoolFromInfo(info.Map(), "dualSidePosition"); ok {
						res.PosMode = banexg.PosModeFromBool(val)
					}
				}
			}
		}
	}
}
