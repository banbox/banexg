package binance

import (
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var (
	_ banexg.PositionModeFetcher = (*Binance)(nil)
	_ banexg.PositionModeSetter  = (*Binance)(nil)
)

// positionModeCaps: USD-M and COIN-M accounts trade in hedge mode when every order names LONG or SHORT, and the
// mode cannot change while the account holds a position or an open order (-4068 / -4067).
var positionModeCaps = banexg.PositionModeCaps{Hedge: true, SwitchNeedsFlat: true, SwitchNeedsNoOrders: true}

// positionSideMethod is the position-mode endpoint of the session's contract market (one per market type: the
// USD-M and COIN-M modes are independent); NotSupport for spot.
func (e *Binance) positionSideMethod(args map[string]interface{}, set bool) (string, *errs.Error) {
	marketType, _ := e.GetArgsMarketType(args, "")
	switch marketType {
	case banexg.MarketLinear, banexg.MarketSwap, banexg.MarketFuture:
		if set {
			return MethodFapiPrivatePostPositionSideDual, nil
		}
		return MethodFapiPrivateGetPositionSideDual, nil
	case banexg.MarketInverse:
		if set {
			return MethodDapiPrivatePostPositionSideDual, nil
		}
		return MethodDapiPrivateGetPositionSideDual, nil
	}
	return "", errs.NewMsg(errs.CodeNotSupport, "%s position mode exists for linear and inverse contracts only, not %q", e.Name, marketType)
}

// FetchPositionMode reads the account's position mode of the session's contract market (GET positionSide/dual).
func (e *Binance) FetchPositionMode(params map[string]interface{}) (string, *errs.Error) {
	args := utils.SafeParams(params)
	ctx := banexg.ContextFromParams(args)
	method, err := e.positionSideMethod(args, false)
	if err != nil {
		return "", err
	}
	rsp := e.RequestApiRetry(ctx, method, args, e.GetRetryNum("FetchPositionMode", 1))
	if rsp.Error != nil {
		return "", rsp.Error
	}
	var raw map[string]interface{}
	info, err2 := utils.UnmarshalStringMap(rsp.Content, &raw)
	if err2 != nil {
		return "", errs.New(errs.CodeUnmarshalFail, err2)
	}
	dual, ok := banexg.BoolFromInfo(info.Map(), "dualSidePosition")
	if !ok {
		return "", errs.NewMsg(errs.CodeDataNotFound, "%s positionSide/dual reply has no dualSidePosition", e.Name)
	}
	return banexg.PosModeFromBool(dual), nil
}

// SetPositionMode switches the account between hedge and one-way mode (POST positionSide/dual,
// dualSidePosition). The venue changes it for every symbol of the market at once and refuses while a position
// (-4068) or an open order (-4067) exists: errs.CodePositionModeConflict. Setting the active mode succeeds.
func (e *Binance) SetPositionMode(mode string, params map[string]interface{}) *errs.Error {
	mode, err := banexg.ParsePositionModeArg(mode)
	if err != nil {
		return err
	}
	args := utils.SafeParams(params)
	ctx := banexg.ContextFromParams(args)
	method, err := e.positionSideMethod(args, true)
	if err != nil {
		return err
	}
	args["dualSidePosition"] = strconv.FormatBool(mode == banexg.PosModeHedge)
	// a position-mode change is a write: never resent after an unknown outcome
	rsp := e.RequestApiRetry(ctx, method, args, e.GetRetryNum("SetPositionMode", 0))
	if rsp.Error != nil && rsp.Error.Code != errs.CodeNoChange {
		return rsp.Error
	}
	return nil
}
