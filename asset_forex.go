package banexg

import "github.com/banbox/banexg/errs"

// SwapRate is the overnight financing (rollover) charged or paid for holding a
// forex/CFD position, as an annualized rate of position value. Positive = account receives.
type SwapRate struct {
	Symbol string  `json:"symbol"`
	Long   float64 `json:"long"`
	Short  float64 `json:"short"`
	Time   int64   `json:"time"`
	Info   *Info   `json:"info"`
}

// SwapRateFetcher is an optional capability of forex/CFD brokers. It is the OTC
// counterpart of FundingFetcher for perpetual contracts.
type SwapRateFetcher interface {
	FetchSwapRates(symbols []string, params map[string]interface{}) ([]*SwapRate, *errs.Error)
}

// ForexSpec is the forex-specific part of a Market (Market.Forex).
type ForexSpec struct {
	PipSize float64 `json:"pipSize"` // 一个点的报价单位，如 0.0001
}
