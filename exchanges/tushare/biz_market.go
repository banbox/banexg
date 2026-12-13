package tushare

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// loaders fetch the market rows of one asset class: a list of (interface, params) calls and the row parser.
var loaders = map[string]struct {
	method, fields string
	params         []map[string]interface{}
	parse          func(Row) *banexg.Market
}{
	banexg.AssetStock: {MethodStockBasic, stockFields, []map[string]interface{}{
		{"list_status": "L"}, {"list_status": "D"}, {"list_status": "P"}}, parseStock},
	banexg.AssetETF: {MethodFundBasic, fundFields, []map[string]interface{}{
		{"market": "E", "status": "L"}, {"market": "E", "status": "D"}}, parseFund},
	banexg.AssetIndex: {MethodIndexBasic, indexFields, []map[string]interface{}{
		{"market": "SSE"}, {"market": "SZSE"}, {"market": "CSI"}}, parseIndex},
}

var defAssets = []string{banexg.AssetStock, banexg.AssetETF, banexg.AssetIndex}

func makeFetchMarkets(e *Tushare) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		assets := utils.GetMapVal(e.Options, banexg.OptAssets, defAssets)
		for _, asset := range assets {
			ld, ok := loaders[asset]
			if !ok {
				return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid asset %q in option %s", asset, banexg.OptAssets)
			}
			for _, args := range ld.params {
				rows, err := e.query("FetchMarkets", ld.method, args, ld.fields)
				if err != nil {
					return nil, err
				}
				for _, r := range rows {
					if m := ld.parse(r); m != nil && result[m.Symbol] == nil {
						m.Info = banexg.InfoOf(r)
						result[m.Symbol] = m
					}
				}
			}
			if asset == banexg.AssetStock {
				e.markSuspended(result)
			}
		}
		return result, nil
	}
}

// newMarket fills the fields shared by all China markets. ts_code is both ID and symbol (600519.SH). Amounts are
// shares (Precision.Amount 1); lot is the multiple buy orders are placed in (StockSpec.LotSize) and minAmount the
// smallest buy order (Limits.Amount.Min).
func newMarket(r Row, asset string, lot, minAmount, priceTick float64) *banexg.Market {
	code := str(r, "ts_code")
	base, suffix, _ := strings.Cut(code, ".")
	if code == "" {
		return nil
	}
	cur := strings.ToUpper(str(r, "curr_type")) // stock_basic: the trading currency (B shares are USD or HKD)
	if cur == "" {
		cur = currency
	}
	m := &banexg.Market{
		ID: code, Symbol: code, Base: base, Quote: cur, Settle: cur,
		BaseID: base, QuoteID: cur, SettleID: cur,
		Type: banexg.MarketSpot, Asset: asset, Spot: true,
		Created: parseCn(dayLayout, str(r, "list_date")),
		Precision: &banexg.Precision{
			Amount: 1, ModeAmount: banexg.PrecModeTickSize,
			Price: priceTick, ModePrice: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: minAmount},
			Market: banexg.LimitRange{},
		},
	}
	m.SetName(banexg.LangZh, str(r, "name"))   // stock_basic/fund_basic/index_basic name: the Chinese short name
	m.SetName(banexg.LangEn, str(r, "enname")) // stock_basic only
	banexg.SetMic(m, "XSHG")                   // zone and sessions of every A-share exchange; index vendors (CSI, SI) have no MIC
	m.ExgReal = micBySuffix[suffix]
	if asset != banexg.AssetIndex {
		// LotSize is the step of buy orders, a rule value and not a listing field: 100 on the main boards, ChiNext and
		// for funds, 1 share on STAR and BSE, whose minimum order (200 / 100) is Limits.Amount.Min.
		m.Stock = &banexg.StockSpec{LotSize: lot}
		if asset == banexg.AssetStock {
			m.Stock.Board = boards[str(r, "market")]
			if m.Stock.Board == "" {
				m.Stock.Board = banexg.CNBoardOf(m.ExgReal, base)
			}
		}
		banexg.ApplyExchangeRules(m)
	}
	return m
}

// boards maps the `market` column of stock_basic to the listing board; CDRs trade under the main board rules.
var boards = map[string]string{"主板": banexg.BoardMain, "CDR": banexg.BoardMain, "创业板": banexg.BoardChiNext,
	"科创板": banexg.BoardSTAR, "北交所": banexg.BoardBSE}

// parseStock builds an A-share market. Orders are in shares (Precision.Amount 1): main board, ChiNext and CDR buy in
// lots of 100 (StockSpec.LotSize, Rules.MinBuyQty/BuyQtyStep); STAR Market (688xxx) needs at least 200 shares and BSE
// at least 100, both in steps of 1 share above the minimum (LotSize 1, Limits.Amount.Min, Rules.MinBuyQty).
func parseStock(r Row) *banexg.Market {
	step, minAmt := lotSize, lotSize
	switch str(r, "market") {
	case "科创板":
		step, minAmt = 1, starMinShares
	case "北交所":
		step, minAmt = 1, lotSize
	}
	m := newMarket(r, banexg.AssetStock, step, minAmt, stockTick)
	if m != nil {
		m.Active = str(r, "list_status") == "L"
		m.Status = stockStatus(str(r, "name"), str(r, "list_status"))
	}
	return m
}

// stockStatus derives Market.Status from the list status (P: listing paused) and the name: "ST"/"*ST" prefixes mark
// risk warnings, a "退" suffix the delisting period. Suspension of the day comes from suspend_d (markSuspended).
func stockStatus(name, listStatus string) string {
	name = strings.TrimPrefix(strings.ToUpper(name), "S*") // "S*ST": ST stock not yet reformed of share structure
	switch {
	case listStatus == "P":
		return banexg.StatusSuspended
	case strings.HasSuffix(name, "退"):
		return banexg.StatusDelisting
	case strings.HasPrefix(name, "*ST"), strings.HasPrefix(name, "ST"):
		return banexg.StatusRisk
	}
	return ""
}

// markSuspended flags the stocks suspended today (suspend_d). It is best effort: the interface needs its own
// permission, and a catalog without suspension flags is still usable.
func (e *Tushare) markSuspended(result banexg.MarketMap) {
	rows, err := e.query("FetchMarkets", MethodSuspend, map[string]interface{}{
		"trade_date": cnTime(e.MilliSeconds(), dayLayout), "suspend_type": "S"}, suspendFields)
	if err != nil {
		log.Warn("tushare: suspend_d failed, suspended stocks are not flagged", zap.String("err", err.Short()))
		return
	}
	for _, r := range rows {
		if m := result[str(r, "ts_code")]; m != nil {
			m.Status, m.Active = banexg.StatusSuspended, false
		}
	}
}

// parseFund builds an exchange-traded fund (ETF and LOF share the fund_basic listing) in lots of 100 with 0.001 ticks.
func parseFund(r Row) *banexg.Market {
	m := newMarket(r, banexg.AssetETF, lotSize, lotSize, etfTick)
	if m != nil {
		m.Active = str(r, "status") == "L"
	}
	return m
}

// parseIndex builds an index. Indexes are not tradable: amounts and ticks stay zero.
func parseIndex(r Row) *banexg.Market {
	m := newMarket(r, banexg.AssetIndex, 0, 0, 0)
	if m != nil {
		m.Active = str(r, "exp_date") == ""
	}
	return m
}
