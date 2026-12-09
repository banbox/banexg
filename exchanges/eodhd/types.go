package eodhd

import (
	"bytes"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// EODHD is a read-only data source for global stock markets (EOD Historical Data REST API).
type EODHD struct {
	*banexg.Exchange
}

// fnum is a JSON number that EODHD may also send as a numeric string, null or "NA" (real-time quotes of illiquid
// symbols); the latter two become 0.
type fnum float64

func (n *fnum) UnmarshalJSON(b []byte) error {
	if string(bytes.Trim(bytes.TrimSpace(b), `"`)) == "NA" {
		*n = 0
		return nil
	}
	var v utils.Num
	err := v.UnmarshalJSON(b)
	*n = fnum(v)
	return err
}

// eodBar is an item of GET /eod/{id}: close is split-adjusted by nothing (raw), adjusted_close by splits and dividends.
type eodBar struct {
	Date          string `json:"date"`
	Open          fnum   `json:"open"`
	High          fnum   `json:"high"`
	Low           fnum   `json:"low"`
	Close         fnum   `json:"close"`
	AdjustedClose fnum   `json:"adjusted_close"`
	Volume        fnum   `json:"volume"`
}

// intraBar is an item of GET /intraday/{id}; timestamp is the bar start in unix seconds.
type intraBar struct {
	Timestamp int64 `json:"timestamp"`
	Open      fnum  `json:"open"`
	High      fnum  `json:"high"`
	Low       fnum  `json:"low"`
	Close     fnum  `json:"close"`
	Volume    fnum  `json:"volume"`
}

// quote is an item of GET /real-time/{id}.
type quote struct {
	Code          string `json:"code"`
	Timestamp     fnum   `json:"timestamp"`
	Open          fnum   `json:"open"`
	High          fnum   `json:"high"`
	Low           fnum   `json:"low"`
	Close         fnum   `json:"close"`
	Volume        fnum   `json:"volume"`
	PreviousClose fnum   `json:"previousClose"`
	Change        fnum   `json:"change"`
	ChangeP       fnum   `json:"change_p"`
}

// dividend is an item of GET /div/{id}. date is the ex-date; value is adjusted for later splits.
type dividend struct {
	Date            string `json:"date"`
	PaymentDate     string `json:"paymentDate"`
	Value           fnum   `json:"value"`
	UnadjustedValue fnum   `json:"unadjustedValue"`
	Currency        string `json:"currency"`
}

// split is an item of GET /splits/{id}; split is "new/old" shares, e.g. "4.000000/1.000000".
type split struct {
	Date  string `json:"date"`
	Split string `json:"split"`
}

// listing is an item of GET /exchange-symbol-list/{exchange}.
type listing struct {
	Code     string `json:"Code"`
	Name     string `json:"Name"`
	Exchange string `json:"Exchange"`
	Currency string `json:"Currency"`
	Type     string `json:"Type"`
	Isin     string `json:"Isin"`
}

// exchangeDetails is the data of GET /v2/exchange-details/{code}.
type exchangeDetails struct {
	Name         string `json:"Name"`
	Code         string `json:"Code"`
	Timezone     string `json:"Timezone"`
	TradingHours struct {
		Open            string `json:"Open"`
		Close           string `json:"Close"`
		WorkingDays     string `json:"WorkingDays"`
		PreMarketOpen   string `json:"PreMarketOpen"`
		PreMarketClose  string `json:"PreMarketClose"`
		AfterHoursOpen  string `json:"AfterHoursOpen"`
		AfterHoursClose string `json:"AfterHoursClose"`
		LunchBreakStart string `json:"LunchBreakStart"`
		LunchBreakEnd   string `json:"LunchBreakEnd"`
	} `json:"TradingHours"`
	ExchangeHolidays map[string]struct {
		Holiday    string `json:"Holiday"`
		Type       string `json:"Type"`
		EarlyClose string `json:"EarlyClose"`
	} `json:"ExchangeHolidays"`
}
