package alpaca

import (
	"encoding/json"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
)

type Alpaca struct {
	*banexg.Exchange
	feed string // default market data feed from banexg.OptFeed
	ws   banexg.WsSingle
}

// Asset is an item of GET /v2/assets.
type Asset struct {
	Symbol       string    `json:"symbol"`
	Name         string    `json:"name"`
	Exchange     string    `json:"exchange"`
	Status       string    `json:"status"`
	Tradable     bool      `json:"tradable"`
	Fractionable bool      `json:"fractionable"`
	MarginLong   utils.Num `json:"margin_requirement_long"` // percent, 30 = 30%
	MarginShort  utils.Num `json:"margin_requirement_short"`
	Shortable    *bool     `json:"shortable"`
}

// Account is GET /v2/account.
type Account struct {
	Id               string    `json:"id"`
	Status           string    `json:"status"`
	Currency         string    `json:"currency"`
	Cash             utils.Num `json:"cash"`
	Equity           utils.Num `json:"equity"`
	BuyingPower      utils.Num `json:"buying_power"`
	InitialMargin    utils.Num `json:"initial_margin"`
	LongMarketValue  utils.Num `json:"long_market_value"`
	ShortMarketValue utils.Num `json:"short_market_value"`
}

// Position is an item of GET /v2/positions.
type Position struct {
	Symbol        string    `json:"symbol"`
	Side          string    `json:"side"`
	Qty           utils.Num `json:"qty"`
	QtyAvailable  utils.Num `json:"qty_available"`
	AvgEntryPrice utils.Num `json:"avg_entry_price"`
	MarketValue   utils.Num `json:"market_value"`
	CurrentPrice  utils.Num `json:"current_price"`
	UnrealizedPl  utils.Num `json:"unrealized_pl"`
	UnrealizedPlc utils.Num `json:"unrealized_plpc"`
}

// Order is an Alpaca order (REST and trade updates stream).
type Order struct {
	Id             string    `json:"id"`
	ClientOrderId  string    `json:"client_order_id"`
	CreatedAt      string    `json:"created_at"`
	UpdatedAt      string    `json:"updated_at"`
	SubmittedAt    string    `json:"submitted_at"`
	FilledAt       string    `json:"filled_at"`
	Symbol         string    `json:"symbol"`
	Notional       utils.Num `json:"notional"`
	Qty            utils.Num `json:"qty"`
	FilledQty      utils.Num `json:"filled_qty"`
	FilledAvgPrice utils.Num `json:"filled_avg_price"`
	Type           string    `json:"type"`
	Side           string    `json:"side"`
	TimeInForce    string    `json:"time_in_force"`
	LimitPrice     utils.Num `json:"limit_price"`
	StopPrice      utils.Num `json:"stop_price"`
	TrailPercent   utils.Num `json:"trail_percent"`
	TrailPrice     utils.Num `json:"trail_price"`
	Status         string    `json:"status"`
	ExtendedHours  bool      `json:"extended_hours"`
	Legs           []Order   `json:"legs"`
}

// Bar is a historical or streamed aggregate (the stream adds T and S).
type Bar struct {
	Ty string    `json:"T"` // message type; declared so that it never folds into t (encoding/json matches keys case-insensitively)
	S  string    `json:"S"`
	T  string    `json:"t"`
	O  utils.Num `json:"o"`
	H  utils.Num `json:"h"`
	L  utils.Num `json:"l"`
	C  utils.Num `json:"c"`
	V  utils.Num `json:"v"`
	N  utils.Num `json:"n"`
	Vw utils.Num `json:"vw"`
}

type BarsResp struct {
	Bars          []Bar  `json:"bars"`
	NextPageToken string `json:"next_page_token"`
}

type Quote struct {
	Ty string    `json:"T"`
	S  string    `json:"S"`
	T  string    `json:"t"`
	Ap utils.Num `json:"ap"`
	As utils.Num `json:"as"`
	Bp utils.Num `json:"bp"`
	Bs utils.Num `json:"bs"`
}

type Trade struct {
	Ty string    `json:"T"`
	S  string    `json:"S"`
	T  string    `json:"t"`
	I  utils.Num `json:"i"`
	P  utils.Num `json:"p"`
	X  string    `json:"x"`
	Sz utils.Num `json:"s"`
}

// Snapshot is a value of GET /v2/stocks/snapshots.
type Snapshot struct {
	LatestTrade  *Trade `json:"latestTrade"`
	LatestQuote  *Quote `json:"latestQuote"`
	DailyBar     *Bar   `json:"dailyBar"`
	PrevDailyBar *Bar   `json:"prevDailyBar"`
}

// CalendarDay is an item of GET /v3/calendar/{market}.
type CalendarDay struct {
	Date           string `json:"date"`
	CoreStart      string `json:"core_start"`
	CoreEnd        string `json:"core_end"`
	PreStart       string `json:"pre_start"`
	PreEnd         string `json:"pre_end"`
	PostStart      string `json:"post_start"`
	PostEnd        string `json:"post_end"`
	OvernightStart string `json:"overnight_start"`
	OvernightEnd   string `json:"overnight_end"`
}

// CorpActionsResp is GET /v1/corporate-actions; only the actions that map to banexg types are decoded.
type CorpActionsResp struct {
	Actions struct {
		ForwardSplits  []json.RawMessage `json:"forward_splits"`
		ReverseSplits  []json.RawMessage `json:"reverse_splits"`
		StockDividends []json.RawMessage `json:"stock_dividends"`
		CashDividends  []json.RawMessage `json:"cash_dividends"`
	} `json:"corporate_actions"`
	NextPageToken string `json:"next_page_token"`
}

// CorpActionItem is the union of the fields of the decoded corporate action types.
type CorpActionItem struct {
	Symbol      string    `json:"symbol"`
	ExDate      string    `json:"ex_date"`
	PayableDate string    `json:"payable_date"`
	Rate        utils.Num `json:"rate"`
	NewRate     utils.Num `json:"new_rate"`
	OldRate     utils.Num `json:"old_rate"`
	Currency    string    `json:"currency"`
}
