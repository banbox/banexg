package banexg

import "github.com/banbox/banexg/errs"

// OptionGreeks is the risk snapshot of one option contract. IVs are decimals (0.55 = 55%).
type OptionGreeks struct {
	Symbol     string  `json:"symbol"`
	TimeStamp  int64   `json:"timestamp"`
	Delta      float64 `json:"delta"`
	Gamma      float64 `json:"gamma"`
	Vega       float64 `json:"vega"`
	Theta      float64 `json:"theta"`
	Rho        float64 `json:"rho"`
	MarkIV     float64 `json:"markIV"`
	BidIV      float64 `json:"bidIV"`
	AskIV      float64 `json:"askIV"`
	MarkPrice  float64 `json:"markPrice"`
	Underlying float64 `json:"underlying"` // underlying (index or forward) price
	Info       *Info   `json:"info"`
}

// GreeksFetcher is an optional capability of venues that list options.
// Empty symbols means every loaded option; adapters may require ParamSymbol-like scoping (see readme).
type GreeksFetcher interface {
	FetchGreeks(symbols []string, params map[string]interface{}) ([]*OptionGreeks, *errs.Error)
}
