package deribit

import (
	"bytes"
	"encoding/json"
	"strconv"
	"sync/atomic"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type Deribit struct {
	*banexg.Exchange
	reqID atomic.Int64 // JSON-RPC ids of websocket requests
}

// lenientNum decodes numbers and silently maps non-numeric text to 0 (orders carry price "market_price").
type lenientNum float64

func (n *lenientNum) UnmarshalJSON(b []byte) error {
	v, _ := strconv.ParseFloat(string(bytes.Trim(bytes.TrimSpace(b), `"`)), 64)
	*n = lenientNum(v)
	return nil
}

// rpcRsp is the JSON-RPC envelope of every REST response; Result stays raw for typed decoding.
type rpcRsp struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Reason string `json:"reason"`
		Param  string `json:"param"`
	} `json:"data"`
}

type tickStep struct {
	TickSize   utils.Num `json:"tick_size"`
	AbovePrice utils.Num `json:"above_price"`
}

// Instrument is an item of public/get_instruments.
type Instrument struct {
	InstrumentName      string     `json:"instrument_name"`
	Kind                string     `json:"kind"`
	InstrumentType      string     `json:"instrument_type"` // reversed (coin margined) or linear
	BaseCurrency        string     `json:"base_currency"`
	QuoteCurrency       string     `json:"quote_currency"`
	CounterCurrency     string     `json:"counter_currency"`
	SettlementCurrency  string     `json:"settlement_currency"`
	SettlementPeriod    string     `json:"settlement_period"`
	OptionType          string     `json:"option_type"`
	Strike              utils.Num  `json:"strike"`
	ContractSize        utils.Num  `json:"contract_size"`
	TickSize            utils.Num  `json:"tick_size"`
	MinTradeAmount      utils.Num  `json:"min_trade_amount"`
	MakerCommission     utils.Num  `json:"maker_commission"`
	TakerCommission     utils.Num  `json:"taker_commission"`
	MaxLeverage         utils.Num  `json:"max_leverage"`
	ExpirationTimestamp utils.Num  `json:"expiration_timestamp"`
	CreationTimestamp   utils.Num  `json:"creation_timestamp"`
	IsActive            bool       `json:"is_active"`
	TickSizeSteps       []tickStep `json:"tick_size_steps"`
}

// TickerRsp covers public/ticker (stats nested) and public/get_book_summary_by_currency (flat) items,
// plus the ticker.* websocket push.
type TickerRsp struct {
	InstrumentName string    `json:"instrument_name"`
	Timestamp      utils.Num `json:"timestamp"`
	Creation       utils.Num `json:"creation_timestamp"` // summary rows
	LastPrice      utils.Num `json:"last_price"`
	Last           utils.Num `json:"last"`
	BestBid        utils.Num `json:"best_bid_price"`
	BestBidAmount  utils.Num `json:"best_bid_amount"`
	BestAsk        utils.Num `json:"best_ask_price"`
	BestAskAmount  utils.Num `json:"best_ask_amount"`
	BidPrice       utils.Num `json:"bid_price"`
	AskPrice       utils.Num `json:"ask_price"`
	MarkPrice      utils.Num `json:"mark_price"`
	IndexPrice     utils.Num `json:"index_price"`
	Delivery       utils.Num `json:"estimated_delivery_price"`
	CurrentFunding utils.Num `json:"current_funding"`
	Funding8h      utils.Num `json:"funding_8h"`
	High           utils.Num `json:"high"`
	Low            utils.Num `json:"low"`
	Volume         utils.Num `json:"volume"`
	VolumeUsd      utils.Num `json:"volume_usd"`
	VolumeNotional utils.Num `json:"volume_notional"`
	PriceChange    utils.Num `json:"price_change"`
	OpenInterest   utils.Num `json:"open_interest"`
	MaxPrice       utils.Num `json:"max_price"` // price band of the instrument
	MinPrice       utils.Num `json:"min_price"`
	Settlement     utils.Num `json:"settlement_price"`
	MarkIV         utils.Num `json:"mark_iv"` // percent
	BidIV          utils.Num `json:"bid_iv"`
	AskIV          utils.Num `json:"ask_iv"`
	Underlying     utils.Num `json:"underlying_price"`
	Greeks         *struct {
		Delta float64 `json:"delta"`
		Gamma float64 `json:"gamma"`
		Vega  float64 `json:"vega"`
		Theta float64 `json:"theta"`
		Rho   float64 `json:"rho"`
	} `json:"greeks"`
	Stats struct {
		High           utils.Num `json:"high"`
		Low            utils.Num `json:"low"`
		Volume         utils.Num `json:"volume"`
		VolumeUsd      utils.Num `json:"volume_usd"`
		VolumeNotional utils.Num `json:"volume_notional"`
		PriceChange    utils.Num `json:"price_change"`
	} `json:"stats"`
}

// BookRsp is public/get_order_book; levels are [price, amount].
type BookRsp struct {
	InstrumentName string       `json:"instrument_name"`
	Timestamp      utils.Num    `json:"timestamp"`
	ChangeID       int64        `json:"change_id"`
	Bids           [][2]float64 `json:"bids"`
	Asks           [][2]float64 `json:"asks"`
}

// ChartRsp is public/get_tradingview_chart_data: parallel arrays, ticks are candle open times.
type ChartRsp struct {
	Ticks  []int64   `json:"ticks"`
	Open   []float64 `json:"open"`
	High   []float64 `json:"high"`
	Low    []float64 `json:"low"`
	Close  []float64 `json:"close"`
	Volume []float64 `json:"volume"` // base currency
	Cost   []float64 `json:"cost"`   // quote (USD) volume
}

// FundingItem is a public/get_funding_rate_history row.
type FundingItem struct {
	Timestamp  utils.Num `json:"timestamp"`
	Interest8h utils.Num `json:"interest_8h"`
	IndexPrice utils.Num `json:"index_price"`
}

// OrderRsp is an order of the trading endpoints.
type OrderRsp struct {
	OrderID             string     `json:"order_id"`
	Label               string     `json:"label"`
	InstrumentName      string     `json:"instrument_name"`
	Direction           string     `json:"direction"`
	OrderState          string     `json:"order_state"`
	OrderType           string     `json:"order_type"`
	TimeInForce         string     `json:"time_in_force"`
	Price               lenientNum `json:"price"`
	TriggerPrice        lenientNum `json:"trigger_price"`
	Amount              utils.Num  `json:"amount"`
	FilledAmount        utils.Num  `json:"filled_amount"`
	AveragePrice        utils.Num  `json:"average_price"`
	Commission          utils.Num  `json:"commission"`
	CreationTimestamp   utils.Num  `json:"creation_timestamp"`
	LastUpdateTimestamp utils.Num  `json:"last_update_timestamp"`
	PostOnly            bool       `json:"post_only"`
	ReduceOnly          bool       `json:"reduce_only"`
}

// TradeRsp is a fill of private/buy|sell results and private/get_user_trades_*, and the user.trades push.
type TradeRsp struct {
	TradeID        string    `json:"trade_id"`
	OrderID        string    `json:"order_id"`
	Label          string    `json:"label"`
	InstrumentName string    `json:"instrument_name"`
	Direction      string    `json:"direction"`
	OrderType      string    `json:"order_type"`
	State          string    `json:"state"`
	Liquidity      string    `json:"liquidity"` // M maker, T taker
	Amount         utils.Num `json:"amount"`
	Price          utils.Num `json:"price"`
	Fee            utils.Num `json:"fee"`
	FeeCurrency    string    `json:"fee_currency"`
	Timestamp      utils.Num `json:"timestamp"`
	ReduceOnly     bool      `json:"reduce_only"`
}

// OrderResult is the result of buy/sell/edit: the order and the immediate fills.
type OrderResult struct {
	Order  OrderRsp   `json:"order"`
	Trades []TradeRsp `json:"trades"`
}

// Summary is an account summary of one currency (private/get_account_summaries and user.portfolio).
type Summary struct {
	Currency       string    `json:"currency"`
	Balance        utils.Num `json:"balance"`
	Equity         utils.Num `json:"equity"`
	AvailableFunds utils.Num `json:"available_funds"`
	SessionUpl     utils.Num `json:"session_upl"`
}

type PositionRsp struct {
	InstrumentName         string    `json:"instrument_name"`
	Kind                   string    `json:"kind"`
	Direction              string    `json:"direction"`
	Size                   utils.Num `json:"size"`
	AveragePrice           utils.Num `json:"average_price"`
	MarkPrice              utils.Num `json:"mark_price"`
	IndexPrice             utils.Num `json:"index_price"`
	FloatingProfitLoss     utils.Num `json:"floating_profit_loss"`
	InitialMargin          utils.Num `json:"initial_margin"`
	MaintenanceMargin      utils.Num `json:"maintenance_margin"`
	Leverage               utils.Num `json:"leverage"`
	EstimatedLiquidationPx utils.Num `json:"estimated_liquidation_price"`
}

// wsEnvelope is any websocket frame: a response (id/result/error) or a notification (method/params).
type wsEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
	Params struct {
		Channel string          `json:"channel"`
		Type    string          `json:"type"` // heartbeat notifications
		Data    json.RawMessage `json:"data"`
	} `json:"params"`
}
