package banexg

// This file is the venue-neutral description of how an instrument trades: trading rules (Market.Rules), the fee
// schedule (Market.FeeSpec) and the margin requirement (Market.MarginSpec). Callers must not branch on venue names;
// everything that differs between markets is expressed here per instrument.
//
// Unknown is always the zero value and is never the same as "no restriction": flags are Tri (TriUnknown/TriYes/TriNo),
// modes are strings with an explicit "none" constant, and counts whose 0 is meaningful are pointers (nil = unknown).
// Adapters fill only what the venue reports or what is a published rule of the listing exchange (exchange_rules.go);
// they never guess.

// Tri is a flag with three states; the zero value is unknown.
type Tri int8

const (
	TriUnknown Tri = 0
	TriYes     Tri = 1
	TriNo      Tri = -1
)

// TriOf converts a known boolean.
func TriOf(v bool) Tri {
	if v {
		return TriYes
	}
	return TriNo
}

// Known reports whether the flag is set.
func (t Tri) Known() bool { return t != TriUnknown }

// Or returns the flag as a boolean, def when it is unknown.
func (t Tri) Or(def bool) bool {
	if t == TriUnknown {
		return def
	}
	return t == TriYes
}

func (t Tri) String() string {
	switch t {
	case TriYes:
		return "yes"
	case TriNo:
		return "no"
	}
	return "unknown"
}

// Days returns a pointer to n, for the pointer counts of TradeRules (SellLockDays, SettleDays).
func Days(n int) *int { return &n }

// TradeRules.OddLot: how a quantity that is not a multiple of the board lot (StockSpec.LotSize) may be traded.
const (
	OddLotNone     = "none"      // never: every order is a multiple of the lot
	OddLotCloseAll = "close_all" // only a sell order that sells the whole remaining odd balance at once
	OddLotSell     = "sell"      // any sell order may be an odd quantity; buys are whole lots
	OddLotAny      = "any"       // buys and sells in any multiple of the amount step
)

// TradeRules.CloseMode: how reductions of two-sided futures positions are flagged (ParamOffset).
const (
	CloseModeNone       = "none"        // net positions, or no open/close flag
	CloseModeTodayFlag  = "close_today" // today's quantity needs OffsetCloseToday, older quantity OffsetCloseYesterday/OffsetClose
	CloseModeFIFO       = "fifo"        // one close flag, the exchange consumes the oldest position first (yesterday first)
	CloseModeTodayFirst = "today_first" // one close flag, today's quantity is consumed first
	CloseModeFlag       = "close"       // one close flag, the consumption order is not known
)

// TradeRules.Delivery: how a derivative is settled at expiry.
const (
	DeliveryCash     = "cash"
	DeliveryPhysical = "physical"
)

// TradeRules are the trading rules of one instrument. Every field is independent: an unknown field says nothing.
type TradeRules struct {
	// SellLockDays is N of T+N: a quantity bought becomes sellable N trading days later. 0 = sellable at once
	// (T+0), 1 = from the next trading day (China A-shares); nil = unknown.
	SellLockDays *int `json:"sellLockDays,omitempty"`
	// ShortSell says whether a position can be opened by a plain sell order (a short). TriNo for cash equity markets
	// where shorting needs a separate securities-lending arrangement; brokers report it per security.
	ShortSell Tri `json:"shortSell,omitempty"`
	// PriceLimit says whether the exchange sets daily limit-up/limit-down prices. The prices of a day are data
	// (Ticker.UpperLimit/LowerLimit, PriceLimitFetcher); LimitUpPct/LimitDownPct are the band of the rule.
	PriceLimit Tri `json:"priceLimit,omitempty"`
	// LimitUpPct and LimitDownPct are the band as a positive fraction of the reference price (0.1 = 10%) when it is
	// fixed by rule; 0 = unknown or not a fixed percentage. They are the regular band: listing days and other
	// exceptions follow the exchange. Do not derive limit prices from them when the data carries the prices.
	LimitUpPct   float64 `json:"limitUpPct,omitempty"`
	LimitDownPct float64 `json:"limitDownPct,omitempty"`
	// OddLot is one of the OddLot* constants, "" = unknown.
	OddLot string `json:"oddLot,omitempty"`
	// MinBuyQty is the smallest quantity of a buy (opening) order and BuyQtyStep the increment above it, both in
	// the units of order amounts. They differ from the board lot on boards such as SSE STAR (200, then 1) and the
	// Beijing Stock Exchange (100, then 1). 0 = unknown: use StockSpec.LotSize / Precision.Amount / Limits.Amount.Min.
	MinBuyQty  float64 `json:"minBuyQty,omitempty"`
	BuyQtyStep float64 `json:"buyQtyStep,omitempty"`
	// CloseMode is one of the CloseMode* constants, "" = unknown.
	CloseMode string `json:"closeMode,omitempty"`
	// SettleDays is N of the cash settlement cycle T+N: sale proceeds and delivery settle N business days after the
	// trade (US equities 1, Hong Kong 2). 0 = same day; nil = unknown.
	SettleDays *int `json:"settleDays,omitempty"`
	// Delivery is DeliveryCash or DeliveryPhysical for derivatives, "" = unknown or not applicable.
	Delivery string `json:"delivery,omitempty"`
	// StampDuty and TransferFee say whether trades of the instrument are subject to the market's stamp duty and
	// registration/transfer fee: TriNo = exempt (e.g. ETFs), TriYes = charged, unknown = not reported. The rates are
	// in FeeSpec when the adapter knows them.
	StampDuty   Tri `json:"stampDuty,omitempty"`
	TransferFee Tri `json:"transferFee,omitempty"`
}

// Clone returns a copy that can be changed without touching r; nil for nil.
func (r *TradeRules) Clone() *TradeRules {
	if r == nil {
		return nil
	}
	c := *r
	if r.SellLockDays != nil {
		c.SellLockDays = Days(*r.SellLockDays)
	}
	if r.SettleDays != nil {
		c.SettleDays = Days(*r.SettleDays)
	}
	return &c
}

// Merge fills the unknown fields of r from def and returns r (a copy of def when r is nil). What r knows wins.
func (r *TradeRules) Merge(def *TradeRules) *TradeRules {
	if def == nil {
		return r
	}
	if r == nil {
		return def.Clone()
	}
	if r.SellLockDays == nil && def.SellLockDays != nil {
		r.SellLockDays = Days(*def.SellLockDays)
	}
	if r.SettleDays == nil && def.SettleDays != nil {
		r.SettleDays = Days(*def.SettleDays)
	}
	if r.ShortSell == TriUnknown {
		r.ShortSell = def.ShortSell
	}
	if r.PriceLimit == TriUnknown {
		r.PriceLimit = def.PriceLimit
		if r.LimitUpPct == 0 && r.LimitDownPct == 0 {
			r.LimitUpPct, r.LimitDownPct = def.LimitUpPct, def.LimitDownPct
		}
	}
	if r.OddLot == "" {
		r.OddLot = def.OddLot
	}
	if r.MinBuyQty == 0 && r.BuyQtyStep == 0 {
		r.MinBuyQty, r.BuyQtyStep = def.MinBuyQty, def.BuyQtyStep
	}
	if r.CloseMode == "" {
		r.CloseMode = def.CloseMode
	}
	if r.Delivery == "" {
		r.Delivery = def.Delivery
	}
	if r.StampDuty == TriUnknown {
		r.StampDuty = def.StampDuty
	}
	if r.TransferFee == TriUnknown {
		r.TransferFee = def.TransferFee
	}
	return r
}

// SellLock returns N of T+N and whether it is known.
func (r *TradeRules) SellLock() (int, bool) {
	if r == nil || r.SellLockDays == nil {
		return 0, false
	}
	return *r.SellLockDays, true
}

// Settle returns N of the cash settlement cycle T+N and whether it is known.
func (r *TradeRules) Settle() (int, bool) {
	if r == nil || r.SettleDays == nil {
		return 0, false
	}
	return *r.SettleDays, true
}

/*
**************************   Fees   **************************
 */

// FeeItem.Type: what a fee component is.
const (
	FeeCommission = "commission" // the venue's or broker's own charge
	FeeExchange   = "exchange"   // exchange trading/handling fee
	FeeTax        = "tax"        // stamp duty, transaction tax
	FeeTransfer   = "transfer"   // registration / transfer fee
	FeeRegulatory = "regulatory" // regulator levies
	FeeClearing   = "clearing"
	FeeOther      = "other"
)

// FeeItem.Basis: what FeeItem rates multiply.
const (
	FeeBasisNotional = "notional" // rate x traded value (amount x price x contract size); 0.0001 = 0.01%
	FeeBasisUnit     = "unit"     // amount of Currency per base unit (share; contract size x contracts for contracts)
	FeeBasisContract = "contract" // amount of Currency per contract / lot (the unit of order amounts on that venue)
	FeeBasisOrder    = "order"    // flat amount of Currency per order
)

// FeeSpec.Source: whose charge the items are.
const (
	FeeSourceExchange = "exchange" // published by the listing exchange / regulator, a broker adds its own on top
	FeeSourceAccount  = "account"  // what this venue charges this account, everything included
	FeeSourceVenue    = "venue"    // the venue's public default schedule (the account may differ)
)

// FeeSpec is the structured fee schedule of an instrument. Market.Maker/Taker keep working for venues with a
// maker/taker rate; FeeSpec adds what they cannot say: charges per contract, open/close/close-today rates, taxes,
// minimums, the currency, and whether a zero rate is a real zero.
type FeeSpec struct {
	// RatesKnown says Market.Maker and Market.Taker are what the venue reports, so 0 means free. When false a zero
	// Maker/Taker is unknown (non-zero values are always meant).
	RatesKnown bool `json:"ratesKnown,omitempty"`
	// Currency the items are charged in; "" = the settle currency of contracts, else per Market.FeeSide.
	Currency string `json:"currency,omitempty"`
	Source   string `json:"source,omitempty"` // FeeSource*, "" = unknown
	// Items are charged together (each that applies to the fill). Empty: only Maker/Taker are known.
	Items []FeeItem `json:"items,omitempty"`
}

// FeeItem is one component of a fee schedule. An item exists only when its Rate is known, so 0 is a real zero.
type FeeItem struct {
	Type  string `json:"type"`           // FeeCommission, FeeExchange, FeeTax ...
	Basis string `json:"basis"`          // FeeBasis*
	Side  string `json:"side,omitempty"` // "" both sides, OdSideBuy or OdSideSell
	// Rate applies to every fill that has no more specific rate below: opening fills, and closing fills when Close
	// is nil. For FeeBasisNotional it is a fraction, else an amount of Currency.
	Rate float64 `json:"rate"`
	// Close is the rate of closing fills when it differs from Rate; CloseToday the rate of fills that close a
	// position opened in the same trading day (OffsetCloseToday). nil = not distinguished by the source: Close falls
	// back to Rate, CloseToday to Close.
	Close      *float64 `json:"close,omitempty"`
	CloseToday *float64 `json:"closeToday,omitempty"`
	Maker      *float64 `json:"maker,omitempty"`    // rate of maker fills when it differs from Rate; may be negative (rebate)
	Min        float64  `json:"min,omitempty"`      // minimum per order, 0 = none
	Max        float64  `json:"max,omitempty"`      // cap per order, 0 = none
	Currency   string   `json:"currency,omitempty"` // overrides FeeSpec.Currency
}

// RateOf returns the rate of the item for a fill with the given ParamOffset value ("" and OffsetOpen: Rate).
func (f *FeeItem) RateOf(offset string) float64 {
	switch offset {
	case OffsetCloseToday:
		if f.CloseToday != nil {
			return *f.CloseToday
		}
		fallthrough
	case OffsetClose, OffsetCloseYesterday:
		if f.Close != nil {
			return *f.Close
		}
	}
	return f.Rate
}

// MakerTaker returns the maker and taker rates of the market and whether they are known: non-zero rates always are,
// zero rates only when the adapter vouches for them (FeeSpec.RatesKnown).
func (m *Market) MakerTaker() (maker, taker float64, known bool) {
	return m.Maker, m.Taker, m.Maker != 0 || m.Taker != 0 || (m.FeeSpec != nil && m.FeeSpec.RatesKnown)
}

/*
**************************   Margin   **************************
 */

// MarginSpec.Source: whose requirement it is.
const (
	MarginSourceExchange = "exchange" // the exchange minimum; brokers add their own on top
	MarginSourceAccount  = "account"  // what this venue requires from this account
	MarginSourceVenue    = "venue"    // the venue's public default
)

// MarginSpec is the margin requirement of an instrument; 0 = unknown in every field. Rates are fractions of the
// position's notional value (0.05 = 5%), amounts are in Currency per contract (the unit of order amounts).
// Market.MarginRate stays the single initial rate (the long one when they differ).
type MarginSpec struct {
	InitLong   float64 `json:"initLong,omitempty"` // initial margin rate of long / short positions
	InitShort  float64 `json:"initShort,omitempty"`
	MaintLong  float64 `json:"maintLong,omitempty"` // maintenance margin rate
	MaintShort float64 `json:"maintShort,omitempty"`
	// Per-contract amounts, for venues that quote margin as money (SPAN-like schedules, brokers' fixed amounts).
	InitLongAmt   float64 `json:"initLongAmt,omitempty"`
	InitShortAmt  float64 `json:"initShortAmt,omitempty"`
	MaintLongAmt  float64 `json:"maintLongAmt,omitempty"`
	MaintShortAmt float64 `json:"maintShortAmt,omitempty"`
	Currency      string  `json:"currency,omitempty"` // of the amounts; "" = Market.Settle
	Source        string  `json:"source,omitempty"`   // MarginSource*, "" = unknown
}

/*
**************************   Daily price limits   **************************
 */

// PriceLimit is the limit-up and limit-down price of one trading day; 0 = none on that side.
type PriceLimit struct {
	Symbol string  `json:"symbol"`
	Time   int64   `json:"time"` // trading day: 00:00 of the date in the market's time zone, unix ms
	Upper  float64 `json:"upper"`
	Lower  float64 `json:"lower"`
	// PrevClose is the reference price the band was computed from when the source gives it, else 0.
	PrevClose float64 `json:"prevClose,omitempty"`
}
