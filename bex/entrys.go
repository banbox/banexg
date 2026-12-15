package bex

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/exchanges/alpaca"
	"github.com/banbox/banexg/exchanges/aster"
	"github.com/banbox/banexg/exchanges/backpack"
	"github.com/banbox/banexg/exchanges/binance"
	"github.com/banbox/banexg/exchanges/bingx"
	"github.com/banbox/banexg/exchanges/bitget"
	"github.com/banbox/banexg/exchanges/bybit"
	"github.com/banbox/banexg/exchanges/china"
	"github.com/banbox/banexg/exchanges/coinbase"
	"github.com/banbox/banexg/exchanges/cryptocom"
	"github.com/banbox/banexg/exchanges/ctrader"
	"github.com/banbox/banexg/exchanges/databento"
	"github.com/banbox/banexg/exchanges/deribit"
	"github.com/banbox/banexg/exchanges/dydx"
	"github.com/banbox/banexg/exchanges/edgex"
	"github.com/banbox/banexg/exchanges/eodhd"
	"github.com/banbox/banexg/exchanges/extended"
	"github.com/banbox/banexg/exchanges/gate"
	"github.com/banbox/banexg/exchanges/grvt"
	"github.com/banbox/banexg/exchanges/htx"
	"github.com/banbox/banexg/exchanges/hyperliquid"
	"github.com/banbox/banexg/exchanges/ig"
	"github.com/banbox/banexg/exchanges/kis"
	"github.com/banbox/banexg/exchanges/kraken"
	"github.com/banbox/banexg/exchanges/kucoin"
	"github.com/banbox/banexg/exchanges/lighter"
	"github.com/banbox/banexg/exchanges/longbridge"
	"github.com/banbox/banexg/exchanges/massive"
	"github.com/banbox/banexg/exchanges/mexc"
	"github.com/banbox/banexg/exchanges/oanda"
	"github.com/banbox/banexg/exchanges/okx"
	"github.com/banbox/banexg/exchanges/pacifica"
	"github.com/banbox/banexg/exchanges/paradex"
	"github.com/banbox/banexg/exchanges/saxo"
	"github.com/banbox/banexg/exchanges/tiger"
	"github.com/banbox/banexg/exchanges/tqsdk"
	"github.com/banbox/banexg/exchanges/tradovate"
	"github.com/banbox/banexg/exchanges/tushare"
	"github.com/banbox/banexg/exchanges/ustreasury"
	"github.com/banbox/banexg/exchanges/webull"
	"github.com/banbox/banexg/exchanges/zerodha"
	"github.com/banbox/banexg/utils"
)

func init() {
	newExgs = map[string]*Entry{
		"alpaca":      reg(alpaca.New, banexg.AssetStock, banexg.AssetETF),
		"aster":       reg(aster.New, banexg.AssetCrypto),
		"backpack":    reg(backpack.New, banexg.AssetCrypto),
		"binance":     reg(binance.New, banexg.AssetCrypto),
		"bingx":       reg(bingx.New, banexg.AssetCrypto),
		"bitget":      reg(bitget.New, banexg.AssetCrypto),
		"bybit":       reg(bybit.New, banexg.AssetCrypto),
		"cryptocom":   reg(cryptocom.New, banexg.AssetCrypto),
		"ctrader":     reg(ctrader.New, banexg.AssetForex, banexg.AssetCFD),
		"databento":   reg(databento.New, banexg.AssetFuture),
		"deribit":     reg(deribit.New, banexg.AssetCrypto),
		"dydx":        reg(dydx.New, banexg.AssetCrypto),
		"edgex":       reg(edgex.New, banexg.AssetCrypto),
		"eodhd":       reg(eodhd.New, banexg.AssetStock, banexg.AssetETF, banexg.AssetIndex),
		"extended":    reg(extended.New, banexg.AssetCrypto),
		"gate":        reg(gate.New, banexg.AssetCrypto),
		"grvt":        reg(grvt.New, banexg.AssetCrypto),
		"htx":         reg(htx.New, banexg.AssetCrypto),
		"hyperliquid": reg(hyperliquid.New, banexg.AssetCrypto),
		"china":       reg(china.New, banexg.AssetFuture),
		"coinbase":    reg(coinbase.New, banexg.AssetCrypto),
		"ig":          reg(ig.New, banexg.AssetForex, banexg.AssetCFD),
		"kis":         reg(kis.New, banexg.AssetStock, banexg.AssetETF),
		"kraken":      reg(kraken.New, banexg.AssetCrypto),
		"kucoin":      reg(kucoin.New, banexg.AssetCrypto),
		"lighter":     reg(lighter.New, banexg.AssetCrypto),
		"longbridge":  reg(longbridge.New, banexg.AssetStock, banexg.AssetETF),
		"massive":     reg(massive.New, banexg.AssetStock, banexg.AssetETF),
		"mexc":        reg(mexc.New, banexg.AssetCrypto),
		"oanda":       reg(oanda.New, banexg.AssetForex, banexg.AssetCFD),
		"okx":         reg(okx.New, banexg.AssetCrypto),
		"pacifica":    reg(pacifica.New, banexg.AssetCrypto),
		"paradex":     reg(paradex.New, banexg.AssetCrypto),
		"saxo":        reg(saxo.New, banexg.AssetStock, banexg.AssetETF, banexg.AssetForex),
		"tiger":       reg(tiger.New, banexg.AssetStock, banexg.AssetETF),
		"tqsdk":       reg(tqsdk.New, banexg.AssetFuture),
		"tradovate":   reg(tradovate.New, banexg.AssetFuture),
		"tushare":     reg(tushare.New, banexg.AssetStock, banexg.AssetETF, banexg.AssetIndex),
		"ustreasury":  reg(ustreasury.New, banexg.AssetBond),
		"webull":      reg(webull.New, banexg.AssetStock, banexg.AssetETF),
		"zerodha":     reg(zerodha.New, banexg.AssetStock, banexg.AssetETF, banexg.AssetFuture),
	}
	for name, e := range newExgs {
		e.Name = name
	}
}

// Describe reports what a venue offers without credentials: asset classes, capabilities, required credential fields
// and its own options and params.
func Describe(name string) (*banexg.Description, *errs.Error) {
	v, err := New(name, map[string]interface{}{})
	if err != nil {
		return nil, err
	}
	defer v.Close()
	res := banexg.Describe(v)
	res.Assets = newExgs[name].Assets
	if t, terr := New(name, map[string]interface{}{banexg.OptEnv: "test"}); terr == nil {
		res.TestEnv = true
		if x, ok := t.(interface{ GetExg() *banexg.Exchange }); ok {
			res.TestKind = x.GetExg().Hosts.TestEnvKind()
		}
		t.Close()
	}
	res.Verification, res.VerificationScope = VerificationOf(name)
	return res, nil
}

// New creates a venue by name. Assert the capabilities you need (see banexg.As / NewAs).
func New(name string, options map[string]interface{}) (banexg.Venue, *errs.Error) {
	e, ok := newExgs[name]
	if !ok {
		return nil, errs.NewMsg(errs.CodeBadExgName, "invalid exg name: %s", name)
	}
	return e.New(utils.SafeParams(options))
}
