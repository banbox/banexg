package banexg

import (
	"maps"
	"slices"
)

// Standard names of FinReport.Items. Adapters store a figure under the standard name when their source has it and
// keep every other numeric field under the source's own lower-cased name, so a standard name means the same thing
// whatever the source, and nothing is lost.
//
// Conventions of the standard fields:
//   - Money is in units of FinReport.Currency (not thousands or millions); share counts are single shares.
//   - Ratios, yields, margins and rates are decimals (0.05 = 5%); multiples (PE, PB ...) are plain numbers.
//   - Income statement: revenues and profits are positive, costs and expenses are positive amounts (a cost of 30 is
//     30, not -30), losses are negative profits.
//   - Cash flow statement: inflows are positive and outflows negative (FinCapex and FinDividendsPaid are normally
//     negative).
//   - Flow figures cover the report's Period as the source publishes it (see the adapter readme for sources whose
//     quarterly figures are fiscal-year-to-date; TTMReports converts them).
//
// Fields of a source that do not follow these conventions are converted by the adapter (StdFinItems scale); fields
// left under their source name are in source units.
const (
	// income statement (FinIncome)
	FinRevenue         = "revenue"           // total operating revenue
	FinCostOfRevenue   = "cost_of_revenue"   // cost of goods and services sold
	FinGrossProfit     = "gross_profit"      // revenue - cost of revenue
	FinOperatingExp    = "operating_expense" // total operating expenses excluding cost of revenue
	FinRDExpense       = "rd_expense"        // research and development
	FinSGAExpense      = "sga_expense"       // selling, general and administrative
	FinOperatingIncome = "operating_income"  // operating profit
	FinInterestExpense = "interest_expense"
	FinPretaxIncome    = "pretax_income"    // profit before income tax
	FinIncomeTax       = "income_tax"       // income tax expense
	FinNetIncomeTotal  = "net_income_total" // net profit including minority interests
	FinNetIncome       = "net_income"       // net profit attributable to the parent's (common) shareholders
	FinEBIT            = "ebit"
	FinEBITDA          = "ebitda"
	FinEPSBasic        = "eps_basic"   // per share, in Currency
	FinEPSDiluted      = "eps_diluted" // per share, in Currency

	// balance sheet (FinBalance)
	FinTotalAssets      = "total_assets"
	FinCurrentAssets    = "current_assets"
	FinCash             = "cash"        // cash and cash equivalents
	FinReceivables      = "receivables" // accounts (trade) receivable
	FinInventory        = "inventory"
	FinFixedAssets      = "fixed_assets" // property, plant and equipment, net
	FinGoodwill         = "goodwill"
	FinIntangibles      = "intangibles" // intangible assets excluding goodwill
	FinTotalLiabilities = "total_liabilities"
	FinCurrentLiab      = "current_liabilities"
	FinPayables         = "payables"           // accounts (trade) payable
	FinShortDebt        = "short_debt"         // short-term borrowings
	FinLongDebt         = "long_debt"          // long-term borrowings
	FinTotalEquity      = "total_equity_total" // total equity including minority interests
	FinEquity           = "total_equity"       // equity attributable to the parent's shareholders
	FinMinorityInterest = "minority_interest"
	FinRetainedEarnings = "retained_earnings"

	// cash flow statement (FinCashflow)
	FinCashFromOps       = "cash_from_operations" // net cash from operating activities
	FinCashFromInvesting = "cash_from_investing"  // net cash from investing activities
	FinCashFromFinancing = "cash_from_financing"  // net cash from financing activities
	FinCapex             = "capex"                // purchase of fixed and intangible assets, an outflow (negative)
	FinDividendsPaid     = "dividends_paid"       // an outflow (negative)
	FinDepreciation      = "depreciation_amortization"
	FinFreeCashFlow      = "free_cash_flow" // cash from operations + capex
	FinNetChangeInCash   = "net_change_in_cash"

	// valuation snapshot (FinValuation)
	FinMarketCap      = "market_cap"       // total market value, in Currency
	FinFloatMarketCap = "float_market_cap" // market value of the free-float / tradable shares
	FinSharesTotal    = "shares_total"     // total shares outstanding
	FinSharesFloat    = "shares_float"     // tradable (float) shares
	FinPE             = "pe"               // price / earnings of the last fiscal year
	FinPETTM          = "pe_ttm"           // price / trailing twelve months earnings
	FinPEForward      = "pe_forward"
	FinPB             = "pb"             // price / book
	FinPS             = "ps"             // price / sales of the last fiscal year
	FinPSTTM          = "ps_ttm"         // price / trailing twelve months sales
	FinDividendYield  = "dividend_yield" // decimal, trailing twelve months unless the adapter says otherwise
	FinTurnoverRate   = "turnover_rate"  // traded shares / total shares of the day, decimal
	FinEnterpriseVal  = "enterprise_value"
	FinEVToEBITDA     = "ev_ebitda"
	FinROE            = "roe" // decimal
	FinROA            = "roa" // decimal
)

// FinField maps one source field to a standard name. Scale converts the source unit to the standard one (10000 for
// a value in 万, 0.01 for a percentage, -1 for an outflow the source reports as a positive number); 0 means 1.
type FinField struct {
	Std   string
	Scale float64
}

// StdFinItems renames the fields of items that dict knows (keyed by the source's lower-cased field name) to their
// standard names, converting units, and returns items. Fields dict does not know stay as they are. When two source
// fields map to one standard name, or the standard name is already present, the first one kept wins (source names in
// alphabetical order) and the other stays under its source name.
func StdFinItems(items map[string]float64, dict map[string]FinField) map[string]float64 {
	for _, src := range slices.Sorted(maps.Keys(dict)) {
		f := dict[src]
		v, ok := items[src]
		if !ok || f.Std == "" || f.Std == src && (f.Scale == 0 || f.Scale == 1) {
			continue
		}
		if f.Scale != 0 {
			v *= f.Scale
		}
		if f.Std != src {
			if _, taken := items[f.Std]; taken {
				continue
			}
			delete(items, src)
		}
		items[f.Std] = v
	}
	return items
}
