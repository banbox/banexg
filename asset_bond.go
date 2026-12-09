package banexg

import "github.com/banbox/banexg/errs"

// BondInfo is the static terms of a bond.
type BondInfo struct {
	Symbol     string  `json:"symbol"`
	Type       string  `json:"type"` // 券种，如 Bill/Note/Bond/FRN/TIPS
	ISIN       string  `json:"isin"`
	CUSIP      string  `json:"cusip"`
	Issuer     string  `json:"issuer"`
	Currency   string  `json:"currency"`
	Coupon     float64 `json:"coupon"`     // annual coupon rate, 0.045 = 4.5%
	CouponFreq int     `json:"couponFreq"` // payments per year, 0 for zero-coupon
	FaceValue  float64 `json:"faceValue"`
	IssueTime  int64   `json:"issueTime"`
	Maturity   int64   `json:"maturity"`
	DayCount   string  `json:"dayCount"` // e.g. "ACT/ACT", "30/360"
	Info       *Info   `json:"info"`
}

// YieldCurve is one day's yields by tenor ("1M", "2Y", "10Y" ...), in decimal (0.045 = 4.5%).
type YieldCurve struct {
	Curve  string             `json:"curve"`
	Time   int64              `json:"time"`
	Yields map[string]float64 `json:"yields"`
}

// BondInfoFetcher is an optional capability of venues that list bonds.
type BondInfoFetcher interface {
	FetchBondInfo(symbol string, params map[string]interface{}) (*BondInfo, *errs.Error)
}

// YieldCurveFetcher is an optional capability of rates data sources: historical
// yield curves ascending by time. curve names are source specific (see adapter readme).
type YieldCurveFetcher interface {
	FetchYieldCurves(curve string, since int64, limit int, params map[string]interface{}) ([]*YieldCurve, *errs.Error)
}
