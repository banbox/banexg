package bybit

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// SetMarginMode switches the unified account margin mode (v5/account/set-margin-mode):
// cross -> REGULAR_MARGIN, isolated -> ISOLATED_MARGIN. Bybit applies it to the whole account,
// so symbol only selects the contract market and must be a linear/inverse contract.
// Already being in the requested mode counts as success.
func (e *Bybit) SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for SetMarginMode")
	}
	mode, err := banexg.NormalizeMarginMode(mode)
	if err != nil {
		return nil, err
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	category, err := bybitCategoryFromMarket(market)
	if err != nil {
		return nil, err
	}
	if category != banexg.MarketLinear && category != banexg.MarketInverse {
		return nil, banexg.ErrMarginModeUnsupported(e.Name, "linear/inverse contracts only")
	}
	if mode == banexg.MarginIsolated {
		args["setMarginMode"] = "ISOLATED_MARGIN"
	} else {
		args["setMarginMode"] = "REGULAR_MARGIN"
	}
	tryNum := e.GetRetryNum("SetMarginMode", 1)
	res := requestRetry[map[string]interface{}](e, MethodPrivatePostV5AccountSetMarginMode, args, tryNum)
	if res.Error != nil {
		if res.Error.Code == errs.CodeNoChange {
			return map[string]interface{}{}, nil
		}
		return nil, res.Error
	}
	return res.Result, nil
}
