package banexg

import "github.com/banbox/banexg/errs"

// ParamOffset is the open/close flag of orders on venues with two-sided (hedged)
// futures positions and separate today/yesterday closing rules (e.g. China futures).
const ParamOffset = "offset"

const (
	OffsetOpen           = "open"
	OffsetClose          = "close"
	OffsetCloseToday     = "close_today"
	OffsetCloseYesterday = "close_yesterday"
)

// Settlement is the daily settlement (mark-to-market) price of a dated futures contract.
type Settlement struct {
	Symbol       string  `json:"symbol"`
	Time         int64   `json:"time"` // trading day, unix ms
	Price        float64 `json:"price"`
	OpenInterest float64 `json:"openInterest"`
}

// ContractChainFetcher is an optional capability of dated-futures venues.
// product is the underlying product code (e.g. "rb", "ES").
type ContractChainFetcher interface {
	// FetchContracts lists the currently listed contracts of a product, ascending by expiry.
	FetchContracts(product string, params map[string]interface{}) ([]*Market, *errs.Error)
	// FetchMainContract returns the dominant (most actively traded) contract of a product.
	FetchMainContract(product string, params map[string]interface{}) (*Market, *errs.Error)
}

// SettlementFetcher is an optional capability of dated-futures venues: daily settlement
// prices ascending by time.
type SettlementFetcher interface {
	FetchSettlements(symbol string, since int64, limit int, params map[string]interface{}) ([]*Settlement, *errs.Error)
}

// FutureSpec is the dated-futures part of a Market (Market.Futures).
type FutureSpec struct {
	DeliveryMonth int `json:"deliveryMonth"` // 交割月 YYYYMM，连续/指数合约为 0
}

// FutureExchange is a futures exchange: the code venues name it by, its ISO 10383 MIC and time zone.
type FutureExchange struct{ Code, MIC, TimeZone string }

// Every MIC was checked against the ISO 10383 register (2026-11 publication, status ACTIVE). XCEC (COMEX) is a
// segment of XNYM, XCBF of XCBO and XINE of XSGE; the segment is the listing venue adapters report.
var futureExchanges = []FutureExchange{
	{"CME", "XCME", "America/Chicago"}, {"CBOT", "XCBT", "America/Chicago"}, {"NYMEX", "XNYM", "America/Chicago"},
	{"COMEX", "XCEC", "America/Chicago"}, {"XCBF", "XCBF", "America/Chicago"}, {"XEUR", "XEUR", "Europe/Berlin"},
	{"IFEU", "IFEU", "Europe/London"},
	{"SHFE", "XSGE", "Asia/Shanghai"}, {"DCE", "XDCE", "Asia/Shanghai"}, {"CZCE", "XZCE", "Asia/Shanghai"},
	{"CFFEX", "CCFX", "Asia/Shanghai"}, {"INE", "XINE", "Asia/Shanghai"}, {"GFEX", "GFEX", "Asia/Shanghai"},
}

// FutureExchangeOf finds a futures exchange by code or MIC; the zero value when unknown.
func FutureExchangeOf(codeOrMIC string) FutureExchange {
	for _, x := range futureExchanges {
		if x.Code == codeOrMIC || x.MIC == codeOrMIC {
			return x
		}
	}
	return FutureExchange{}
}
