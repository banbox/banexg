package massive

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type Massive struct {
	*banexg.Exchange
	feed  string // default websocket cluster from banexg.OptFeed
	types string // reference ticker types to load
	ws    banexg.WsSingle
	clock func() int64 // overrides the current time (unix ms) of the calendar in tests
}

// page is the envelope of the paged REST endpoints.
type page[T any] struct {
	Results []T    `json:"results"`
	NextURL string `json:"next_url"`
}

// RefTicker is an item of GET /v3/reference/tickers.
type RefTicker struct {
	Ticker          string `json:"ticker"`
	Name            string `json:"name"`
	Market          string `json:"market"`
	Locale          string `json:"locale"`
	Type            string `json:"type"`
	Active          bool   `json:"active"`
	PrimaryExchange string `json:"primary_exchange"`
}

// Agg is an aggregate bar of GET /v2/aggs.
type Agg struct {
	T  int64     `json:"t"`
	O  utils.Num `json:"o"`
	H  utils.Num `json:"h"`
	L  utils.Num `json:"l"`
	C  utils.Num `json:"c"`
	V  utils.Num `json:"v"`
	Vw utils.Num `json:"vw"`
	N  utils.Num `json:"n"`
}

// SnapBar is the day / min / prevDay bar of a snapshot.
type SnapBar struct {
	O  utils.Num `json:"o"`
	H  utils.Num `json:"h"`
	L  utils.Num `json:"l"`
	C  utils.Num `json:"c"`
	V  utils.Num `json:"v"`
	Vw utils.Num `json:"vw"`
}

// SnapTrade is lastTrade of a snapshot; t is in nanoseconds.
type SnapTrade struct {
	P utils.Num `json:"p"`
	S utils.Num `json:"s"`
	T utils.Num `json:"t"`
}

// SnapQuote is lastQuote of a snapshot: p/s are the bid, P/S the ask; t is in nanoseconds.
type SnapQuote struct {
	Sym string    `json:"T"` // declared so that the ticker of /v2/last/nbbo never folds into t (encoding/json matches keys case-insensitively)
	P   utils.Num `json:"P"`
	S   utils.Num `json:"S"`
	Bp  utils.Num `json:"p"`
	Bs  utils.Num `json:"s"`
	T   utils.Num `json:"t"`
}

// Snapshot is an item of the stock snapshot endpoints. updated is in nanoseconds.
type Snapshot struct {
	Ticker           string     `json:"ticker"`
	Day              *SnapBar   `json:"day"`
	Min              *SnapBar   `json:"min"`
	PrevDay          *SnapBar   `json:"prevDay"`
	LastTrade        *SnapTrade `json:"lastTrade"`
	LastQuote        *SnapQuote `json:"lastQuote"`
	TodaysChange     utils.Num  `json:"todaysChange"`
	TodaysChangePerc utils.Num  `json:"todaysChangePerc"`
	Updated          utils.Num  `json:"updated"`
}

// Split is an item of GET /stocks/v1/splits.
type Split struct {
	Ticker         string    `json:"ticker"`
	ExecutionDate  string    `json:"execution_date"`
	SplitFrom      utils.Num `json:"split_from"`
	SplitTo        utils.Num `json:"split_to"`
	AdjustmentType string    `json:"adjustment_type"`
}

// Dividend is an item of GET /stocks/v1/dividends.
type Dividend struct {
	Ticker         string    `json:"ticker"`
	ExDividendDate string    `json:"ex_dividend_date"`
	PayDate        string    `json:"pay_date"`
	CashAmount     utils.Num `json:"cash_amount"`
	Currency       string    `json:"currency"`
}

// Holiday is an item of GET /v1/marketstatus/upcoming; open/close (UTC) are set on early closes.
type Holiday struct {
	Date     string `json:"date"`
	Exchange string `json:"exchange"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Open     string `json:"open"`
	Close    string `json:"close"`
}

// Financial is the part shared by the financial statement records; the numbers are read into FinReport.Items.
type Financial struct {
	PeriodEnd  string `json:"period_end"`
	FilingDate string `json:"filing_date"`
	Date       string `json:"date"` // ratios snapshot date
}

// Websocket events. The same short keys mean different things per event, so each event has its own struct.
type wsHead struct {
	Ev string `json:"ev"`
}

type wsTrade struct {
	Sym string    `json:"sym"`
	I   string    `json:"i"`
	P   utils.Num `json:"p"`
	S   utils.Num `json:"s"`
	Ds  string    `json:"ds"`
	T   int64     `json:"t"`
}

type wsQuote struct {
	Sym string    `json:"sym"`
	Bp  utils.Num `json:"bp"`
	Bs  utils.Num `json:"bs"`
	Ap  utils.Num `json:"ap"`
	As  utils.Num `json:"as"`
	T   int64     `json:"t"`
}

type wsMinute struct {
	Sym string    `json:"sym"`
	O   utils.Num `json:"o"`
	H   utils.Num `json:"h"`
	L   utils.Num `json:"l"`
	C   utils.Num `json:"c"`
	V   utils.Num `json:"v"`
	Dv  string    `json:"dv"`
	Vw  utils.Num `json:"vw"`
	S   int64     `json:"s"`
}

type wsStatus struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}
