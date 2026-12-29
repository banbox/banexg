package gate

import (
	"sync"

	"encoding/json"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
)

type Gate struct {
	*banexg.Exchange
	// LeverageBrackets caches risk limit tiers by banexg symbol.
	banexg.LeverageTiers
	// accInfos caches /account/detail per account name: the user id (futures private ws payloads) and unified mode.
	accInfos    map[string]*accInfo
	accInfoLock sync.Mutex
	// fills tracks cumulative fills per order id to turn order pushes into per-fill MyTrades.
	fills banexg.FillTracker
}

type accInfo struct {
	UserId  int64
	Unified bool
}

// SpotPair is an item of /spot/currency_pairs.
type SpotPair struct {
	Id              string    `json:"id"`
	Base            string    `json:"base"`
	Quote           string    `json:"quote"`
	Fee             utils.Num `json:"fee"` // percent
	MinBaseAmount   utils.Num `json:"min_base_amount"`
	MinQuoteAmount  utils.Num `json:"min_quote_amount"`
	MaxQuoteAmount  utils.Num `json:"max_quote_amount"`
	AmountPrecision int       `json:"amount_precision"`
	Precision       int       `json:"precision"`
	TradeStatus     string    `json:"trade_status"`
	BuyStart        utils.Num `json:"buy_start"`
}

// Contract is an item of /futures/{settle}/contracts.
type Contract struct {
	Name             string    `json:"name"`
	QuantoMultiplier utils.Num `json:"quanto_multiplier"`
	OrderPriceRound  utils.Num `json:"order_price_round"`
	OrderSizeMin     utils.Num `json:"order_size_min"`
	OrderSizeMax     utils.Num `json:"order_size_max"`
	EnableDecimal    bool      `json:"enable_decimal"` // order sizes may be fractional
	LeverageMin      utils.Num `json:"leverage_min"`
	LeverageMax      utils.Num `json:"leverage_max"`
	MakerFeeRate     utils.Num `json:"maker_fee_rate"`
	TakerFeeRate     utils.Num `json:"taker_fee_rate"`
	FundingRate      utils.Num `json:"funding_rate"`
	FundingNextApply utils.Num `json:"funding_next_apply"`
	FundingInterval  utils.Num `json:"funding_interval"`
	MarkPrice        utils.Num `json:"mark_price"`
	IndexPrice       utils.Num `json:"index_price"`
	Status           string    `json:"status"`
	InDelisting      bool      `json:"in_delisting"`
	CreateTime       utils.Num `json:"create_time"`
}

// Ticker covers spot and futures tickers (REST and websocket).
type Ticker struct {
	CurrencyPair     string    `json:"currency_pair"`
	Contract         string    `json:"contract"`
	Last             utils.Num `json:"last"`
	LowestAsk        utils.Num `json:"lowest_ask"`
	LowestSize       utils.Num `json:"lowest_size"`
	HighestBid       utils.Num `json:"highest_bid"`
	HighestSize      utils.Num `json:"highest_size"`
	ChangePercentage utils.Num `json:"change_percentage"`
	ChangePrice      utils.Num `json:"change_price"`
	BaseVolume       utils.Num `json:"base_volume"`
	QuoteVolume      utils.Num `json:"quote_volume"`
	Volume24hBase    utils.Num `json:"volume_24h_base"`
	Volume24hQuote   utils.Num `json:"volume_24h_quote"`
	High24h          utils.Num `json:"high_24h"`
	Low24h           utils.Num `json:"low_24h"`
	MarkPrice        utils.Num `json:"mark_price"`
	IndexPrice       utils.Num `json:"index_price"`
	FundingRate      utils.Num `json:"funding_rate"`
}

type BookLevel struct {
	P utils.Num `json:"p"`
	S utils.Num `json:"s"`
}

// SpotBook is /spot/order_book and the spot.order_book snapshot; levels are [price, size] pairs.
type SpotBook struct {
	Current utils.Num  `json:"current"`
	T       utils.Num  `json:"t"`
	Id      utils.Num  `json:"id"`
	S       string     `json:"s"`
	Asks    [][]string `json:"asks"`
	Bids    [][]string `json:"bids"`
}

// FutBook is /futures/{settle}/order_book and the futures.order_book snapshot.
type FutBook struct {
	Current  utils.Num   `json:"current"`
	T        utils.Num   `json:"t"`
	Id       utils.Num   `json:"id"`
	Contract string      `json:"contract"`
	Asks     []BookLevel `json:"asks"`
	Bids     []BookLevel `json:"bids"`
}

// FutCandle is a futures candlestick; V is in contracts, Sum (REST) and A (ws) are the quote turnover.
type FutCandle struct {
	T   utils.Num `json:"t"`
	V   utils.Num `json:"v"`
	C   utils.Num `json:"c"`
	H   utils.Num `json:"h"`
	L   utils.Num `json:"l"`
	O   utils.Num `json:"o"`
	Sum utils.Num `json:"sum"`
	A   utils.Num `json:"a"` // turnover (ws)
	N   string    `json:"n"` // "<interval>_<contract>" (ws)
}

// SpotCandleWs is a spot.candlesticks push (REST spot candles are string arrays).
type SpotCandleWs struct {
	T utils.Num `json:"t"`
	V utils.Num `json:"v"` // quote volume
	A utils.Num `json:"a"` // base volume
	C utils.Num `json:"c"`
	H utils.Num `json:"h"`
	L utils.Num `json:"l"`
	O utils.Num `json:"o"`
	N string    `json:"n"`
}

// MyFill is an item of /spot/my_trades and /futures/{settle}/my_trades(_timerange).
type MyFill struct {
	Id           json.Number `json:"id"`
	TradeId      json.Number `json:"trade_id"` // timerange endpoint
	OrderId      json.Number `json:"order_id"`
	CreateTime   utils.Num   `json:"create_time"`
	CreateTimeMs utils.Num   `json:"create_time_ms"`
	CurrencyPair string      `json:"currency_pair"`
	Contract     string      `json:"contract"`
	Side         string      `json:"side"` // spot
	Role         string      `json:"role"`
	Amount       utils.Num   `json:"amount"` // spot
	Size         utils.Num   `json:"size"`   // futures, contracts, negative = sell
	Price        utils.Num   `json:"price"`
	Fee          utils.Num   `json:"fee"`
	FeeCurrency  string      `json:"fee_currency"` // spot
	Text         string      `json:"text"`
}

type SpotOrder struct {
	Id           string    `json:"id"`
	Text         string    `json:"text"`
	CreateTimeMs utils.Num `json:"create_time_ms"`
	UpdateTimeMs utils.Num `json:"update_time_ms"`
	Status       string    `json:"status"`
	CurrencyPair string    `json:"currency_pair"`
	Type         string    `json:"type"`
	Side         string    `json:"side"`
	Amount       utils.Num `json:"amount"`
	Price        utils.Num `json:"price"`
	TimeInForce  string    `json:"time_in_force"`
	Left         utils.Num `json:"left"`
	FilledAmount utils.Num `json:"filled_amount"`
	FilledTotal  utils.Num `json:"filled_total"`
	AvgDealPrice utils.Num `json:"avg_deal_price"`
	Fee          utils.Num `json:"fee"`
	FeeCurrency  string    `json:"fee_currency"`
	FinishAs     string    `json:"finish_as"`
	Event        string    `json:"event"` // ws only
}

type FutOrder struct {
	Id           json.Number `json:"id"`
	Contract     string      `json:"contract"`
	CreateTime   utils.Num   `json:"create_time"`
	CreateTimeMs utils.Num   `json:"create_time_ms"`
	FinishTime   utils.Num   `json:"finish_time"`
	FinishTimeMs utils.Num   `json:"finish_time_ms"`
	UpdateTime   utils.Num   `json:"update_time"`
	Status       string      `json:"status"`
	FinishAs     string      `json:"finish_as"`
	Size         utils.Num   `json:"size"`
	Left         utils.Num   `json:"left"`
	Price        utils.Num   `json:"price"`
	FillPrice    utils.Num   `json:"fill_price"`
	Tif          string      `json:"tif"`
	Text         string      `json:"text"`
	IsReduceOnly bool        `json:"is_reduce_only"`
	IsClose      bool        `json:"is_close"`
	Tkfr         utils.Num   `json:"tkfr"`
	Mkfr         utils.Num   `json:"mkfr"`
	Fee          utils.Num   `json:"fee"` // cumulative amount of the futures.orders push; REST rows only have rates
}

type FutInitial struct {
	Contract   string    `json:"contract"`
	Size       utils.Num `json:"size"`
	Price      utils.Num `json:"price"`
	Tif        string    `json:"tif"`
	ReduceOnly bool      `json:"reduce_only"`
	Close      bool      `json:"close"`
	// responses report the flags as is_reduce_only / is_close
	IsReduceOnly bool `json:"is_reduce_only"`
	IsClose      bool `json:"is_close"`
}

type PriceTrigger struct {
	Price utils.Num `json:"price"`
	Rule  utils.Num `json:"rule"`
}

// FutTrigOrder is a futures price-triggered order.
type FutTrigOrder struct {
	Id         json.Number  `json:"id"`
	Initial    FutInitial   `json:"initial"`
	Trigger    PriceTrigger `json:"trigger"`
	Status     string       `json:"status"`
	FinishAs   string       `json:"finish_as"`
	CreateTime utils.Num    `json:"create_time"`
	FinishTime utils.Num    `json:"finish_time"`
}

type SpotPut struct {
	Type   string    `json:"type"`
	Side   string    `json:"side"`
	Price  utils.Num `json:"price"`
	Amount utils.Num `json:"amount"`
}

type SpotTrigger struct {
	Price utils.Num `json:"price"`
	Rule  string    `json:"rule"`
}

// SpotTrigOrder is a spot price-triggered order.
type SpotTrigOrder struct {
	Id      json.Number `json:"id"`
	Market  string      `json:"market"`
	Trigger SpotTrigger `json:"trigger"`
	Put     SpotPut     `json:"put"`
	Status  string      `json:"status"`
	Reason  string      `json:"reason"`
	Ctime   utils.Num   `json:"ctime"`
	Ftime   utils.Num   `json:"ftime"`
}

type SpotAccount struct {
	Currency  string    `json:"currency"`
	Available utils.Num `json:"available"`
	Locked    utils.Num `json:"locked"`
}

// UnifiedAccount is /unified/accounts; balances are keyed by currency.
type UnifiedAccount struct {
	Balances map[string]struct {
		Available utils.Num `json:"available"`
		Freeze    utils.Num `json:"freeze"`
		Borrowed  utils.Num `json:"borrowed"`
	} `json:"balances"`
}

type FutAccount struct {
	Total          utils.Num `json:"total"`
	UnrealisedPnl  utils.Num `json:"unrealised_pnl"`
	PositionMargin utils.Num `json:"position_margin"`
	OrderMargin    utils.Num `json:"order_margin"`
	Available      utils.Num `json:"available"`
	Currency       string    `json:"currency"`
	InDualMode     bool      `json:"in_dual_mode"`
	PositionMode   string    `json:"position_mode"`
}

// FutPosition is a REST position or a futures.positions push (time_ms).
type FutPosition struct {
	Contract           string    `json:"contract"`
	Size               utils.Num `json:"size"`
	Leverage           utils.Num `json:"leverage"` // 0 means cross margin
	CrossLeverageLimit utils.Num `json:"cross_leverage_limit"`
	Value              utils.Num `json:"value"`
	Margin             utils.Num `json:"margin"`
	EntryPrice         utils.Num `json:"entry_price"`
	LiqPrice           utils.Num `json:"liq_price"`
	MarkPrice          utils.Num `json:"mark_price"`
	UnrealisedPnl      utils.Num `json:"unrealised_pnl"`
	MaintenanceRate    utils.Num `json:"maintenance_rate"`
	MaintenanceMargin  utils.Num `json:"maintenance_margin"`
	Mode               string    `json:"mode"`
	UpdateTime         utils.Num `json:"update_time"`
	TimeMs             utils.Num `json:"time_ms"`
	Pid                utils.Num `json:"pid"`
}

type RiskTier struct {
	Tier            utils.Num `json:"tier"`
	RiskLimit       utils.Num `json:"risk_limit"`
	MaintenanceRate utils.Num `json:"maintenance_rate"`
	LeverageMax     utils.Num `json:"leverage_max"`
	Deduction       utils.Num `json:"deduction"`
	Contract        string    `json:"contract"`
}

type FutBill struct {
	Time     utils.Num `json:"time"`
	Change   utils.Num `json:"change"`
	Type     string    `json:"type"`
	Text     string    `json:"text"`
	Contract string    `json:"contract"`
	TradeId  string    `json:"trade_id"`
	Id       string    `json:"id"`
}

type FundingRecord struct {
	T utils.Num `json:"t"`
	R utils.Num `json:"r"`
}

// idResp is the response of create-trigger-order endpoints.
type idResp struct {
	Id json.Number `json:"id"`
}
