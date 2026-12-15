package okx

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// positionModeCaps: long_short_mode needs posSide on every order; the switch is refused while positions or orders
// exist (59000).
var positionModeCaps = banexg.PositionModeCaps{Hedge: true, SwitchNeedsFlat: true, SwitchNeedsNoOrders: true}

// okx names the modes net_mode and long_short_mode.
const (
	posModeNet       = "net_mode"
	posModeLongShort = "long_short_mode"
)

// FetchPositionMode reads posMode of the account configuration.
func (e *OKX) FetchPositionMode(params map[string]interface{}) (string, *errs.Error) {
	args := utils.SafeParams(params)
	rsp := requestRetry[[]accConfig](e, MethodAccountGetConfig, args, e.GetRetryNum("FetchPositionMode", 1))
	if rsp.Error != nil {
		return "", rsp.Error
	}
	if len(rsp.Result) == 0 {
		return "", errs.NewMsg(errs.CodeInvalidResponse, "account config returned no data")
	}
	mode := banexg.NormalizePosMode(rsp.Result[0].PosMode)
	if mode == "" {
		return "", errs.NewMsg(errs.CodeDataNotFound, "okx account config reports no position mode (%q)", rsp.Result[0].PosMode)
	}
	return mode, nil
}

// SetPositionMode switches posMode (POST account/set-position-mode); the venue refuses while positions or open
// orders exist (errs.CodePositionModeConflict).
func (e *OKX) SetPositionMode(mode string, params map[string]interface{}) *errs.Error {
	mode, err := banexg.ParsePositionModeArg(mode)
	if err != nil {
		return err
	}
	args := utils.SafeParams(params)
	args["posMode"] = posModeNet
	if mode == banexg.PosModeHedge {
		args["posMode"] = posModeLongShort
	}
	res := requestRetry[[]map[string]interface{}](e, MethodAccountSetPositionMode, args, e.GetRetryNum("SetPositionMode", 0))
	return res.Error
}
