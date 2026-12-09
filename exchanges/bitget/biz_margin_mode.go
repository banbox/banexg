package bitget

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.MarginModeSetter = (*Bitget)(nil)

// SetMarginMode switches the margin mode (cross/isolated) of a contract on the exchange and remembers it
// as the default of later orders; banexg.ParamMarginMode on CreateOrder still overrides per order.
// Bitget refuses the switch while the symbol has positions or open orders.
func (e *Bitget) SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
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
	if !market.Contract {
		return nil, banexg.ErrMarginModeUnsupported(e.Name, "contracts only")
	}
	e.setContractArgs(args, market)
	args["marginMode"] = bitgetMarginMode(mode)
	res, err := request[map[string]interface{}](e, MethodMixPostSetMarginMod, args)
	if err != nil {
		return nil, err
	}
	e.marginModeLock.Lock()
	if e.marginModes == nil {
		e.marginModes = make(map[string]string)
	}
	e.marginModes[e.marginModeKey(args, market.Symbol)] = mode
	e.marginModeLock.Unlock()
	return res, nil
}

func (e *Bitget) marginModeKey(args map[string]interface{}, symbol string) string {
	return e.GetAccName(args) + "|" + symbol
}

// defaultMarginMode returns the mode remembered by SetMarginMode for the symbol, or cross.
func (e *Bitget) defaultMarginMode(args map[string]interface{}, symbol string) string {
	e.marginModeLock.Lock()
	defer e.marginModeLock.Unlock()
	if mode, ok := e.marginModes[e.marginModeKey(args, symbol)]; ok {
		return mode
	}
	return banexg.MarginCross
}
