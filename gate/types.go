package gate

import (
	"bytes"
	"encoding/json"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/sasha-s/go-deadlock"
)

type Gate struct {
	*banexg.Exchange
	// LeverageBrackets caches risk limit tiers by banexg symbol.
	LeverageBrackets     map[string]*banexg.SymbolLvgBrackets
	LeverageBracketsLock deadlock.Mutex
	// accInfos caches /account/detail per account name: the user id (futures private ws payloads) and unified mode.
	accInfos    map[string]*accInfo
	accInfoLock deadlock.Mutex
	// wsFills tracks cumulative fills per order id to turn order pushes into per-fill MyTrades.
	wsFills    map[string]*wsFill
	wsFillLock deadlock.Mutex
}

type accInfo struct {
	UserId  int64
	Unified bool
}

// Num decodes a JSON number or a numeric string (Gate mixes both, e.g. sizes, timestamps, prices).
type Num float64

func (n *Num) UnmarshalJSON(b []byte) error {
	b = bytes.Trim(bytes.TrimSpace(b), `"`)
	if len(b) == 0 || string(b) == "null" {
		*n = 0
		return nil
	}
	v, err := strconv.ParseFloat(string(b), 64)
	*n = Num(v)
	return err
}

// SpotPair is an item of /spot/currency_pairs.
type SpotPair struct {
	Id              string `json:"id"`
	Base            string `json:"base"`
	Quote           string `json:"quote"`
	Fee             Num    `json:"fee"` // percent
	MinBaseAmount   Num    `json:"min_base_amount"`
	MinQuoteAmount  Num    `json:"min_quote_amount"`
	MaxQuoteAmount  Num    `json:"max_quote_amount"`
	AmountPrecision int    `json:"amount_precision"`
	Precision       int    `json:"precision"`
	TradeStatus     string `json:"trade_status"`
	BuyStart        Num    `json:"buy_start"`
}

// Contract is an item of /futures/{settle}/contracts.
type Contract struct {
	Name             string `json:"name"`
	QuantoMultiplier Num    `json:"quanto_multiplier"`
	OrderPriceRound  Num    `json:"order_price_round"`
	OrderSizeMin     Num    `json:"order_size_min"`
	OrderSizeMax     Num    `json:"order_size_max"`
	EnableDecimal    bool   `json:"enable_decimal"` // order sizes may be fractional
	LeverageMin      Num    `json:"leverage_min"`
	LeverageMax      Num    `json:"leverage_max"`
	MakerFeeRate     Num    `json:"maker_fee_rate"`
	TakerFeeRate     Num    `json:"taker_fee_rate"`
	FundingRate      Num    `json:"funding_rate"`
	FundingNextApply Num    `json:"funding_next_apply"`
	FundingInterval  Num    `json:"funding_interval"`
	MarkPrice        Num    `json:"mark_price"`
	IndexPrice       Num    `json:"index_price"`
	Status           string `json:"status"`
	InDelisting      bool   `json:"in_delisting"`
	CreateTime       Num    `json:"create_time"`
}

// Ticker covers spot and futures tickers (REST and websocket).
type Ticker struct {
	CurrencyPair     string `json:"currency_pair"`
	Contract         string `json:"contract"`
	Last             Num    `json:"last"`
	LowestAsk        Num    `json:"lowest_ask"`
	LowestSize       Num    `json:"lowest_size"`
	HighestBid       Num    `json:"highest_bid"`
	HighestSize      Num    `json:"highest_size"`
	ChangePercentage Num    `json:"change_percentage"`
	ChangePrice      Num    `json:"change_price"`
	BaseVolume       Num    `json:"base_volume"`
	QuoteVolume      Num    `json:"quote_volume"`
	Volume24hBase    Num    `json:"volume_24h_base"`
	Volume24hQuote   Num    `json:"volume_24h_quote"`
	High24h          Num    `json:"high_24h"`
	Low24h           Num    `json:"low_24h"`
	MarkPrice        Num    `json:"mark_price"`
	IndexPrice       Num    `json:"index_price"`
	FundingRate      Num    `json:"funding_rate"`
}

type BookLevel struct {
	P Num `json:"p"`
	S Num `json:"s"`
}

// SpotBook is /spot/order_book and the spot.order_book snapshot; levels are [price, size] pairs.
type SpotBook struct {
	Current Num        `json:"current"`
	T       Num        `json:"t"`
	Id      Num        `json:"id"`
	S       string     `json:"s"`
	Asks    [][]string `json:"asks"`
	Bids    [][]string `json:"bids"`
}

// FutBook is /futures/{settle}/order_book and the futures.order_book snapshot.
type FutBook struct {
	Current  Num         `json:"current"`
	T        Num         `json:"t"`
	Id       Num         `json:"id"`
	Contract string      `json:"contract"`
	Asks     []BookLevel `json:"asks"`
	Bids     []BookLevel `json:"bids"`
}

// FutCandle is a futures candlestick; V is in contracts, Sum in settle currency.
type FutCandle struct {
	T   Num    `json:"t"`
	V   Num    `json:"v"`
	C   Num    `json:"c"`
	H   Num    `json:"h"`
	L   Num    `json:"l"`
	O   Num    `json:"o"`
	Sum Num    `json:"sum"`
	A   Num    `json:"a"` // base amount (ws)
	N   string `json:"n"` // "<interval>_<contract>" (ws)
}

// SpotCandleWs is a spot.candlesticks push (REST spot candles are string arrays).
type SpotCandleWs struct {
	T Num    `json:"t"`
	V Num    `json:"v"` // quote volume
	A Num    `json:"a"` // base volume
	C Num    `json:"c"`
	H Num    `json:"h"`
	L Num    `json:"l"`
	O Num    `json:"o"`
	N string `json:"n"`
}

// MyFill is an item of /spot/my_trades and /futures/{settle}/my_trades(_timerange).
type MyFill struct {
	Id           json.Number `json:"id"`
	TradeId      json.Number `json:"trade_id"` // timerange endpoint
	OrderId      json.Number `json:"order_id"`
	CreateTime   Num         `json:"create_time"`
	CreateTimeMs Num         `json:"create_time_ms"`
	CurrencyPair string      `json:"currency_pair"`
	Contract     string      `json:"contract"`
	Side         string      `json:"side"` // spot
	Role         string      `json:"role"`
	Amount       Num         `json:"amount"` // spot
	Size         Num         `json:"size"`   // futures, contracts, negative = sell
	Price        Num         `json:"price"`
	Fee          Num         `json:"fee"`
	FeeCurrency  string      `json:"fee_currency"` // spot
	Text         string      `json:"text"`
}

type SpotOrder struct {
	Id           string `json:"id"`
	Text         string `json:"text"`
	CreateTimeMs Num    `json:"create_time_ms"`
	UpdateTimeMs Num    `json:"update_time_ms"`
	Status       string `json:"status"`
	CurrencyPair string `json:"currency_pair"`
	Type         string `json:"type"`
	Side         string `json:"side"`
	Amount       Num    `json:"amount"`
	Price        Num    `json:"price"`
	TimeInForce  string `json:"time_in_force"`
	Left         Num    `json:"left"`
	FilledAmount Num    `json:"filled_amount"`
	FilledTotal  Num    `json:"filled_total"`
	AvgDealPrice Num    `json:"avg_deal_price"`
	Fee          Num    `json:"fee"`
	FeeCurrency  string `json:"fee_currency"`
	FinishAs     string `json:"finish_as"`
	Event        string `json:"event"` // ws only
}

type FutOrder struct {
	Id           json.Number `json:"id"`
	Contract     string      `json:"contract"`
	CreateTime   Num         `json:"create_time"`
	CreateTimeMs Num         `json:"create_time_ms"`
	FinishTime   Num         `json:"finish_time"`
	FinishTimeMs Num         `json:"finish_time_ms"`
	UpdateTime   Num         `json:"update_time"`
	Status       string      `json:"status"`
	FinishAs     string      `json:"finish_as"`
	Size         Num         `json:"size"`
	Left         Num         `json:"left"`
	Price        Num         `json:"price"`
	FillPrice    Num         `json:"fill_price"`
	Tif          string      `json:"tif"`
	Text         string      `json:"text"`
	IsReduceOnly bool        `json:"is_reduce_only"`
	IsClose      bool        `json:"is_close"`
	Tkfr         Num         `json:"tkfr"`
	Mkfr         Num         `json:"mkfr"`
}

type FutInitial struct {
	Contract   string `json:"contract"`
	Size       Num    `json:"size"`
	Price      Num    `json:"price"`
	Tif        string `json:"tif"`
	ReduceOnly bool   `json:"reduce_only"`
	Close      bool   `json:"close"`
}

type PriceTrigger struct {
	Price Num `json:"price"`
	Rule  Num `json:"rule"`
}

// FutTrigOrder is a futures price-triggered order.
type FutTrigOrder struct {
	Id         json.Number  `json:"id"`
	Initial    FutInitial   `json:"initial"`
	Trigger    PriceTrigger `json:"trigger"`
	Status     string       `json:"status"`
	FinishAs   string       `json:"finish_as"`
	CreateTime Num          `json:"create_time"`
	FinishTime Num          `json:"finish_time"`
}

type SpotPut struct {
	Type   string `json:"type"`
	Side   string `json:"side"`
	Price  Num    `json:"price"`
	Amount Num    `json:"amount"`
}

type SpotTrigger struct {
	Price Num    `json:"price"`
	Rule  string `json:"rule"`
}

// SpotTrigOrder is a spot price-triggered order.
type SpotTrigOrder struct {
	Id      json.Number `json:"id"`
	Market  string      `json:"market"`
	Trigger SpotTrigger `json:"trigger"`
	Put     SpotPut     `json:"put"`
	Status  string      `json:"status"`
	Reason  string      `json:"reason"`
	Ctime   Num         `json:"ctime"`
	Ftime   Num         `json:"ftime"`
}

type SpotAccount struct {
	Currency  string `json:"currency"`
	Available Num    `json:"available"`
	Locked    Num    `json:"locked"`
}

// UnifiedAccount is /unified/accounts; balances are keyed by currency.
type UnifiedAccount struct {
	Balances map[string]struct {
		Available Num `json:"available"`
		Freeze    Num `json:"freeze"`
		Borrowed  Num `json:"borrowed"`
	} `json:"balances"`
}

type FutAccount struct {
	Total          Num    `json:"total"`
	UnrealisedPnl  Num    `json:"unrealised_pnl"`
	PositionMargin Num    `json:"position_margin"`
	OrderMargin    Num    `json:"order_margin"`
	Available      Num    `json:"available"`
	Currency       string `json:"currency"`
	InDualMode     bool   `json:"in_dual_mode"`
	PositionMode   string `json:"position_mode"`
}

// FutPosition is a REST position or a futures.positions push (time_ms).
type FutPosition struct {
	Contract           string `json:"contract"`
	Size               Num    `json:"size"`
	Leverage           Num    `json:"leverage"` // 0 means cross margin
	CrossLeverageLimit Num    `json:"cross_leverage_limit"`
	Value              Num    `json:"value"`
	Margin             Num    `json:"margin"`
	EntryPrice         Num    `json:"entry_price"`
	LiqPrice           Num    `json:"liq_price"`
	MarkPrice          Num    `json:"mark_price"`
	UnrealisedPnl      Num    `json:"unrealised_pnl"`
	MaintenanceRate    Num    `json:"maintenance_rate"`
	Mode               string `json:"mode"`
	UpdateTime         Num    `json:"update_time"`
	TimeMs             Num    `json:"time_ms"`
	Pid                Num    `json:"pid"`
}

type RiskTier struct {
	Tier            Num    `json:"tier"`
	RiskLimit       Num    `json:"risk_limit"`
	MaintenanceRate Num    `json:"maintenance_rate"`
	LeverageMax     Num    `json:"leverage_max"`
	Deduction       Num    `json:"deduction"`
	Contract        string `json:"contract"`
}

type FutBill struct {
	Time     Num    `json:"time"`
	Change   Num    `json:"change"`
	Type     string `json:"type"`
	Text     string `json:"text"`
	Contract string `json:"contract"`
	TradeId  string `json:"trade_id"`
	Id       string `json:"id"`
}

type FundingRecord struct {
	T Num `json:"t"`
	R Num `json:"r"`
}

// idResp is the response of create-trigger-order endpoints.
type idResp struct {
	Id json.Number `json:"id"`
}
