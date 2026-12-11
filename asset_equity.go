package banexg

import (
	"math"
	"sort"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Corporate action types.
const (
	CorpDividend = "dividend" // cash dividend: Cash per share
	CorpSplit    = "split"    // split, reverse split, bonus/stock dividend: Ratio = new shares per old share
	CorpRights   = "rights"   // rights issue: Ratio new shares per old share at price Cash
)

// Price adjustment modes for ParamAdjust and ApplyAdjust.
const (
	AdjNone = ""     // raw prices
	AdjPre  = "pre"  // forward-adjusted (前复权): latest price unchanged
	AdjPost = "post" // backward-adjusted (后复权): earliest price unchanged
)

// ParamAdjust selects the price adjustment of FetchOHLCV on equity venues
// (AdjNone/AdjPre/AdjPost). Adapters that cannot serve the mode return CodeNotSupport.
const ParamAdjust = "adjust"

// CorpAction is one corporate action taking effect at ExTime (ex-date, unix ms).
type CorpAction struct {
	Symbol   string  `json:"symbol"`
	Type     string  `json:"type"`
	ExTime   int64   `json:"exTime"`
	PayTime  int64   `json:"payTime"`
	Ratio    float64 `json:"ratio"`
	Cash     float64 `json:"cash"`
	Currency string  `json:"currency"`
	Info     *Info   `json:"info"`
}

// AdjFactor is the cumulative backward adjustment factor effective from Time onward:
// post-adjusted price = raw price * Factor.
type AdjFactor struct {
	Time   int64   `json:"time"`
	Factor float64 `json:"factor"`
}

// FinReport is one financial statement, or a valuation snapshot, of a company.
// Items uses the standard field names of fin_dict.go (Fin* constants: units of Currency, decimals for ratios,
// outflows negative) for the figures the adapter maps, and the source's field names lower-cased, in source units,
// for everything else; Info keeps the raw record.
type FinReport struct {
	Symbol    string             `json:"symbol"`
	Statement string             `json:"statement"` // FinIncome/FinBalance/FinCashflow/FinValuation
	Period    string             `json:"period"`    // "annual", "quarter", "ttm"
	EndTime   int64              `json:"endTime"`   // fiscal period end
	PubTime   int64              `json:"pubTime"`   // when it became public (use this to avoid look-ahead)
	Currency  string             `json:"currency"`
	Items     map[string]float64 `json:"items"`
	Info      *Info              `json:"info"`
}

const (
	FinIncome    = "income"
	FinBalance   = "balance"
	FinCashflow  = "cashflow"
	FinValuation = "valuation"
)

// CorpActionFetcher is an optional capability of equity venues: dividends, splits and
// rights issues with ExTime in [since, until], ascending.
type CorpActionFetcher interface {
	FetchCorpActions(symbol string, since, until int64, params map[string]interface{}) ([]*CorpAction, *errs.Error)
}

// AdjFactorFetcher is an optional capability of equity venues that publish cumulative
// adjustment factors directly. Venues that only publish corporate actions implement
// CorpActionFetcher; callers derive factors with AdjFactorsFromActions.
type AdjFactorFetcher interface {
	FetchAdjFactors(symbol string, since, until int64, params map[string]interface{}) ([]*AdjFactor, *errs.Error)
}

// FundamentalsFetcher is an optional capability of equity venues: financial statements
// and valuation snapshots, ascending by EndTime.
type FundamentalsFetcher interface {
	FetchFinReports(symbol, statement, period string, since int64, limit int, params map[string]interface{}) ([]*FinReport, *errs.Error)
}

// PriceLimitFetcher is an optional capability of venues and data sources of markets with daily price limits
// (TradeRules.PriceLimit): the limit-up and limit-down prices of each trading day, ascending by time. The limits of
// the current day are also in Ticker.UpperLimit/LowerLimit where the venue quotes them.
type PriceLimitFetcher interface {
	FetchPriceLimits(symbol string, since int64, limit int, params map[string]interface{}) ([]*PriceLimit, *errs.Error)
}

// TTMReports derives trailing-twelve-month reports (Period "ttm") from the quarterly reports of one flow statement
// (FinIncome or FinCashflow; balance sheets are point-in-time and cannot be summed), ascending by EndTime. Sources
// publish either single-quarter figures (cumulative=false, e.g. EODHD) or fiscal-year-to-date figures (cumulative=true,
// e.g. Tushare: Q1, H1, 9M, then the full year whose Period is "annual"). The result has one report for each period
// end that has four consecutive quarters (about 3 months apart); Items keeps only the fields present in all four.
// PubTime is the latest of the reports used, so the TTM is never visible before all its parts are.
func TTMReports(reports []*FinReport, cumulative bool) []*FinReport {
	adjacent := func(prev, cur *FinReport) bool {
		days := (cur.EndTime - prev.EndTime) / 86400000
		return days >= 80 && days <= 100
	}
	quarters := reports
	if cumulative { // year-to-date -> single quarter: subtract the previous report unless it closed the prior year
		quarters = make([]*FinReport, 0, len(reports))
		for i, r := range reports {
			if i == 0 || !adjacent(reports[i-1], r) {
				continue // nothing to difference with
			}
			q := *r
			if prev := reports[i-1]; prev.Period != "annual" { // after the year end the cumulation restarts
				q.Items = make(map[string]float64, len(r.Items))
				for k, v := range r.Items {
					if pv, ok := prev.Items[k]; ok {
						q.Items[k] = v - pv
					}
				}
			}
			quarters = append(quarters, &q)
		}
	}
	var res []*FinReport
	for i := 3; i < len(quarters); i++ {
		win := quarters[i-3 : i+1]
		ok := true
		for j := 1; j < 4 && ok; j++ {
			ok = adjacent(win[j-1], win[j])
		}
		if !ok {
			continue
		}
		t := *win[3]
		t.Period, t.Items, t.Info = "ttm", map[string]float64{}, nil
		for k := range win[3].Items {
			sum, all := 0.0, true
			for _, w := range win {
				v, has := w.Items[k]
				sum, all = sum+v, all && has
			}
			if all {
				t.Items[k] = sum
			}
		}
		for _, w := range win {
			t.PubTime = max(t.PubTime, w.PubTime)
		}
		res = append(res, &t)
	}
	return res
}

// AdjFactorsFromActions derives cumulative backward factors from corporate actions.
// klines are raw (unadjusted) bars ascending by time, covering each action's ex-date;
// the close of the last bar before ExTime is the reference price. Actions without a
// preceding bar are skipped.
func AdjFactorsFromActions(klines []*Kline, actions []*CorpAction) []*AdjFactor {
	acts := append([]*CorpAction(nil), actions...)
	sort.SliceStable(acts, func(i, j int) bool { return acts[i].ExTime < acts[j].ExTime })
	res := make([]*AdjFactor, 0, len(acts))
	factor := 1.0
	for _, a := range acts {
		idx := sort.Search(len(klines), func(i int) bool { return klines[i].Time >= a.ExTime })
		if idx == 0 {
			continue
		}
		prev := klines[idx-1].Close
		exPrice := prev // theoretical ex-price
		switch a.Type {
		case CorpDividend:
			exPrice = prev - a.Cash
		case CorpSplit:
			if a.Ratio > 0 {
				exPrice = prev / a.Ratio
			}
		case CorpRights:
			exPrice = (prev + a.Cash*a.Ratio) / (1 + a.Ratio)
		}
		if prev <= 0 || exPrice <= 0 || exPrice == prev {
			continue
		}
		factor *= prev / exPrice
		if n := len(res); n > 0 && res[n-1].Time == a.ExTime {
			res[n-1].Factor = factor
		} else {
			res = append(res, &AdjFactor{Time: a.ExTime, Factor: factor})
		}
	}
	return res
}

// ApplyAdjust returns price-adjusted copies of raw klines (ascending). factors are
// cumulative backward factors ascending by time; bars before the first factor use 1.
// Volumes are left unadjusted.
func ApplyAdjust(klines []*Kline, factors []*AdjFactor, mode string) []*Kline {
	if mode == AdjNone || len(factors) == 0 {
		return klines
	}
	base := 1.0
	if mode == AdjPre {
		base = factors[len(factors)-1].Factor
	}
	res := make([]*Kline, len(klines))
	fi, cur := 0, 1.0
	for i, k := range klines {
		for fi < len(factors) && factors[fi].Time <= k.Time {
			cur = factors[fi].Factor
			fi++
		}
		c, r := *k, cur/base
		c.Open, c.High, c.Low, c.Close = k.Open*r, k.High*r, k.Low*r, k.Close*r
		res[i] = &c
	}
	return res
}

// PopAdjust removes params[ParamAdjust] from args and returns it (AdjNone when absent), or an error when it is not
// AdjNone/AdjPre/AdjPost.
func PopAdjust(args map[string]interface{}) (string, *errs.Error) {
	switch adjust := utils.PopMapVal(args, ParamAdjust, AdjNone); adjust {
	case AdjNone, AdjPre, AdjPost:
		return adjust, nil
	default:
		return "", errs.NewMsg(errs.CodeParamInvalid, "invalid adjust %q, use %q, %q or %q", adjust, AdjNone, AdjPre, AdjPost)
	}
}

// StockSpec is the equity-specific part of a Market (Market.Stock).
//
// Quantity convention of every stock adapter (amounts are shares):
//   - Precision.Amount: the share step of any order or position quantity (1, or the fractional step); the board lot
//     only where the venue states that no other quantity can ever be ordered (TradeRules.OddLot = OddLotNone).
//   - LotSize: the board lot, the multiple regular orders are placed in (HK per-stock lots, 100 for A-shares);
//     1 = any whole number of shares above the minimum (US, KRX, SSE STAR, BSE).
//   - TradeRules.MinBuyQty / BuyQtyStep: minimum and increment of buy orders (STAR 200 + 1). When the adapter and the
//     published exchange rules give neither and LotSize > 1, the root fills both with LotSize on loading.
//   - TradeRules.OddLot: how a quantity that is not a whole lot may be traded; "" = unknown (treat as whole lots only).
//   - Limits.Amount.Min: the smallest regular order (the lot, or the board minimum).
//
// Adapters reject an order their venue would reject (a buy that is not in whole lots) instead of rounding it.
type StockSpec struct {
	LotSize    float64 `json:"lotSize"`    // 每手股数（整手交易单位），1=无整手要求；口径见上
	Fractional bool    `json:"fractional"` // 允许碎股（小于 1 股）
	ISIN       string  `json:"isin"`
	// Board is the listing board when the exchange has boards with different rules (Board* constants), "" = unknown or none.
	Board string `json:"board,omitempty"`
}

// BoardLot is the board lot of the market in shares: StockSpec.LotSize, 1 when there is none.
func (m *Market) BoardLot() float64 {
	if m.Stock != nil && m.Stock.LotSize > 0 {
		return m.Stock.LotSize
	}
	return 1
}

// CheckBoardLot is the error of a regular order whose amount is not a whole number of board lots, nil when it is
// (or the market has no lot). Adapters call it for the orders their venue takes in whole lots only, instead of
// rounding the amount; odd-lot order types of the venue are exempt by not calling it.
func (m *Market) CheckBoardLot(amount float64) *errs.Error {
	lot := m.BoardLot()
	if n := amount / lot; lot > 1 && math.Abs(n-math.Round(n)) > 1e-9 {
		return errs.NewMsg(errs.CodePrecisionViolation, "amount %v of %s is not a multiple of the board lot %v", amount, m.Symbol, lot)
	}
	return nil
}
