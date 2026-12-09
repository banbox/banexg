package grvt

import (
	"encoding/json"

	"github.com/banbox/banexg/utils"
)

// Grvt wire types: the "full" (snake_case) API. Prices and sizes are decimal strings, times unix nanoseconds.

type Instrument struct {
	Instrument       string    `json:"instrument"`
	Hash             string    `json:"instrument_hash"`
	Base             string    `json:"base"`
	Quote            string    `json:"quote"`
	Kind             string    `json:"kind"`
	BaseDecimals     int       `json:"base_decimals"`
	QuoteDecimals    int       `json:"quote_decimals"`
	TickSize         utils.Num `json:"tick_size"`
	MinSize          utils.Num `json:"min_size"`
	MinNotional      utils.Num `json:"min_notional"`
	MaxPositionSize  utils.Num `json:"max_position_size"`
	FundingHours     float64   `json:"funding_interval_hours"`
	AssetClass       string    `json:"asset_class"`
	Status           string    `json:"status"`
	CreateTime       utils.Str `json:"create_time"`
	SettlementPeriod string    `json:"settlement_period"`
}

type Ticker struct {
	EventTime       utils.Str `json:"event_time"`
	Instrument      string    `json:"instrument"`
	MarkPrice       utils.Num `json:"mark_price"`
	IndexPrice      utils.Num `json:"index_price"`
	LastPrice       utils.Num `json:"last_price"`
	BestBidPrice    utils.Num `json:"best_bid_price"`
	BestBidSize     utils.Num `json:"best_bid_size"`
	BestAskPrice    utils.Num `json:"best_ask_price"`
	BestAskSize     utils.Num `json:"best_ask_size"`
	BuyVolume24hB   utils.Num `json:"buy_volume_24h_b"`
	SellVolume24hB  utils.Num `json:"sell_volume_24h_b"`
	BuyVolume24hQ   utils.Num `json:"buy_volume_24h_q"`
	SellVolume24hQ  utils.Num `json:"sell_volume_24h_q"`
	HighPrice       utils.Num `json:"high_price"`
	LowPrice        utils.Num `json:"low_price"`
	OpenPrice       utils.Num `json:"open_price"`
	OpenInterest    utils.Num `json:"open_interest"`
	FundingRate     utils.Num `json:"funding_rate"` // percentage points
	NextFundingTime utils.Str `json:"next_funding_time"`
}

type BookLevel struct {
	Price     utils.Num `json:"price"`
	Size      utils.Num `json:"size"`
	NumOrders int       `json:"num_orders"`
}

type Book struct {
	EventTime  utils.Str   `json:"event_time"`
	Instrument string      `json:"instrument"`
	Bids       []BookLevel `json:"bids"`
	Asks       []BookLevel `json:"asks"`
}

type Candle struct {
	OpenTime   utils.Str `json:"open_time"`
	Open       utils.Num `json:"open"`
	High       utils.Num `json:"high"`
	Low        utils.Num `json:"low"`
	Close      utils.Num `json:"close"`
	VolumeB    utils.Num `json:"volume_b"`
	VolumeQ    utils.Num `json:"volume_q"`
	Trades     int64     `json:"trades"`
	Instrument string    `json:"instrument"`
}

type FundingRow struct {
	Instrument   string    `json:"instrument"`
	FundingRate  utils.Num `json:"funding_rate"` // percentage points
	FundingTime  utils.Str `json:"funding_time"`
	MarkPrice    utils.Num `json:"mark_price"`
	IntervalHour float64   `json:"funding_interval_hours"`
}

type Trade struct {
	EventTime    utils.Str `json:"event_time"`
	Instrument   string    `json:"instrument"`
	IsTakerBuyer bool      `json:"is_taker_buyer"`
	Size         utils.Num `json:"size"`
	Price        utils.Num `json:"price"`
	TradeID      string    `json:"trade_id"`
}

type Signature struct {
	Signer     string      `json:"signer"`
	R          string      `json:"r"`
	S          string      `json:"s"`
	V          int         `json:"v"`
	Expiration utils.Str   `json:"expiration"`
	Nonce      json.Number `json:"nonce"`
	ChainID    string      `json:"chain_id,omitempty"`
}

type OrderLeg struct {
	Instrument    string `json:"instrument"`
	Size          string `json:"size"`
	LimitPrice    string `json:"limit_price"`
	IsBuyingAsset bool   `json:"is_buying_asset"`
}

type OrderMeta struct {
	ClientOrderID utils.Str `json:"client_order_id"`
	CreateTime    utils.Str `json:"create_time"`
}

type OrderState struct {
	Status       string      `json:"status"`
	RejectReason string      `json:"reject_reason"`
	BookSize     []utils.Num `json:"book_size"`
	TradedSize   []utils.Num `json:"traded_size"`
	UpdateTime   utils.Str   `json:"update_time"`
	AvgFillPrice []utils.Num `json:"avg_fill_price"`
}

// Order is the order object of requests and responses.
type Order struct {
	OrderID     string     `json:"order_id,omitempty"`
	SubAccount  string     `json:"sub_account_id"`
	IsMarket    bool       `json:"is_market"`
	TimeInForce string     `json:"time_in_force"`
	PostOnly    bool       `json:"post_only"`
	ReduceOnly  bool       `json:"reduce_only"`
	Legs        []OrderLeg `json:"legs"`
	Signature   Signature  `json:"signature"`
	Metadata    OrderMeta  `json:"metadata"`
	State       OrderState `json:"state"`
}

type Fill struct {
	EventTime     utils.Str `json:"event_time"`
	Instrument    string    `json:"instrument"`
	IsBuyer       bool      `json:"is_buyer"`
	IsTaker       bool      `json:"is_taker"`
	Size          utils.Num `json:"size"`
	Price         utils.Num `json:"price"`
	RealizedPnl   utils.Num `json:"realized_pnl"`
	Fee           utils.Num `json:"fee"`
	FeeRate       utils.Num `json:"fee_rate"`
	TradeID       string    `json:"trade_id"`
	OrderID       string    `json:"order_id"`
	ClientOrderID utils.Str `json:"client_order_id"`
	FeeCurrency   string    `json:"fee_currency"`
}

type Position struct {
	EventTime     utils.Str `json:"event_time"`
	Instrument    string    `json:"instrument"`
	Size          utils.Num `json:"size"`
	Notional      utils.Num `json:"notional"`
	EntryPrice    utils.Num `json:"entry_price"`
	MarkPrice     utils.Num `json:"mark_price"`
	UnrealizedPnl utils.Num `json:"unrealized_pnl"`
	EstLiqPrice   utils.Num `json:"est_liquidation_price"`
	Leverage      utils.Num `json:"leverage"`
	MarginType    string    `json:"margin_type"`
	IsolatedIM    utils.Num `json:"isolated_im"`
	IsolatedMM    utils.Num `json:"isolated_mm"`
	IsolatedBal   utils.Num `json:"isolated_balance"`
	ROI           utils.Num `json:"roi"`
}

type SpotBalance struct {
	Currency   string    `json:"currency"`
	Balance    utils.Num `json:"balance"`
	AvailToTrf utils.Num `json:"available_to_transfer"`
}

type SubAccount struct {
	EventTime      utils.Str     `json:"event_time"`
	SettleCurrency string        `json:"settle_currency"`
	UnrealizedPnl  utils.Num     `json:"unrealized_pnl"`
	TotalEquity    utils.Num     `json:"total_equity"`
	InitialMargin  utils.Num     `json:"initial_margin"`
	MaintMargin    utils.Num     `json:"maintenance_margin"`
	AvailBalance   utils.Num     `json:"available_balance"`
	SpotBalances   []SpotBalance `json:"spot_balances"`
	Positions      []Position    `json:"positions"`
}
