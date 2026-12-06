package bex

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/binance"
	"github.com/banbox/banexg/bitget"
	"github.com/banbox/banexg/bybit"
	"github.com/banbox/banexg/china"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/gate"
	"github.com/banbox/banexg/hyperliquid"
	"github.com/banbox/banexg/okx"
	"github.com/banbox/banexg/utils"
)

func init() {
	newExgs = map[string]FuncNewExchange{
		"binance":     binance.NewExchange,
		"bitget":      bitget.NewExchange,
		"bybit":       WrapNew(bybit.New),
		"gate":        gate.NewExchange,
		"hyperliquid": hyperliquid.NewExchange,
		"china":       china.NewExchange,
		"okx":         okx.NewExchange,
	}
}

func New(name string, options map[string]interface{}) (banexg.BanExchange, *errs.Error) {
	fn, ok := newExgs[name]
	if !ok {
		return nil, errs.NewMsg(errs.CodeBadExgName, "invalid exg name: %s", name)
	}
	return fn(utils.SafeParams(options))
}
