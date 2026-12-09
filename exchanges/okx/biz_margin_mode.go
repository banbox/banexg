package okx

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// SetMarginMode selects the trade mode (tdMode cross/isolated) used for later orders and
// leverage settings of a swap/futures symbol. OKX has no account-level API for it: the mode
// is sent per order, so it is remembered in memory and used as the default when
// banexg.ParamMarginMode is not passed explicitly to CreateOrder/SetLeverage.
func (e *OKX) SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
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
	if !market.Contract || (!market.Swap && !market.Future) {
		return nil, banexg.ErrMarginModeUnsupported(e.Name, "swap/futures contracts only")
	}
	e.marginModeLock.Lock()
	if e.marginModes == nil {
		e.marginModes = make(map[string]string)
	}
	e.marginModes[e.marginModeKey(args, market.Symbol)] = mode
	e.marginModeLock.Unlock()
	return map[string]interface{}{"instId": market.ID, "mgnMode": mode}, nil
}

func (e *OKX) marginModeKey(args map[string]interface{}, symbol string) string {
	return e.GetAccName(args) + "|" + symbol
}

// defaultMarginMode returns the mode remembered by SetMarginMode for the symbol, or cross.
func (e *OKX) defaultMarginMode(args map[string]interface{}, symbol string) string {
	e.marginModeLock.Lock()
	defer e.marginModeLock.Unlock()
	if mode, ok := e.marginModes[e.marginModeKey(args, symbol)]; ok {
		return mode
	}
	return banexg.MarginCross
}
