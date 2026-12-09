package cryptocom

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type Cryptocom struct {
	*banexg.Exchange
	reqID  atomic.Int64 // last request id, ids only grow
	wsSeen sync.Map     // *banexg.WsClient already settled after connecting
}

// rspHead is the envelope of every REST and websocket reply; Result stays raw for typed decoding.
type rspHead struct {
	ID      utils.Str       `json:"id"`
	Method  string          `json:"method"`
	Code    utils.Num       `json:"code"`
	Message string          `json:"message"`
	Result  json.RawMessage `json:"result"`
}

// dataRsp is the result of the list endpoints: {"data": [...]}.
type dataRsp struct {
	Data []json.RawMessage `json:"data"`
}

// Instrument is an item of public/get-instruments.
type Instrument struct {
	Symbol         string    `json:"symbol"`
	InstType       string    `json:"inst_type"`
	BaseCcy        string    `json:"base_ccy"`
	QuoteCcy       string    `json:"quote_ccy"`
	PriceTick      utils.Num `json:"price_tick_size"`
	QtyTick        utils.Num `json:"qty_tick_size"`
	MaxLeverage    utils.Num `json:"max_leverage"`
	Tradable       bool      `json:"tradable"`
	ExpiryMs       utils.Num `json:"expiry_timestamp_ms"`
	ContractSize   utils.Num `json:"contract_size"`
	ProductType    string    `json:"product_type"`
	MarginBuy      bool      `json:"margin_buy_enabled"`
	MarginSell     bool      `json:"margin_sell_enabled"`
	LastUpdateTime utils.Num `json:"last_updated_time"`
}

// TickerRsp is an item of public/get-tickers and a ticker.* push.
type TickerRsp struct {
	Instrument string    `json:"i"`
	Time       utils.Num `json:"t"`
	Last       utils.Num `json:"a"`
	Bid        utils.Num `json:"b"`
	BidSize    utils.Num `json:"bs"`
	Ask        utils.Num `json:"k"`
	AskSize    utils.Num `json:"ks"`
	Change     utils.Num `json:"c"` // 24h change as a ratio
	High       utils.Num `json:"h"`
	Low        utils.Num `json:"l"`
	Volume     utils.Num `json:"v"`
	VolumeUsd  utils.Num `json:"vv"`
	OpenInt    utils.Num `json:"oi"`
}

// CandleRsp is a candle of public/get-candlestick and candlestick.* pushes.
type CandleRsp struct {
	Time   utils.Num `json:"t"`
	Open   utils.Num `json:"o"`
	High   utils.Num `json:"h"`
	Low    utils.Num `json:"l"`
	Close  utils.Num `json:"c"`
	Volume utils.Num `json:"v"`
}

// BookRsp is the data item of public/get-book and book.* snapshots. Levels are [price, size, order count].
type BookRsp struct {
	Asks [][]utils.Num `json:"asks"`
	Bids [][]utils.Num `json:"bids"`
	Time utils.Num     `json:"t"`
	Seq  utils.Num     `json:"u"`
}

// OrderRsp is an order of the get-open-orders / get-order-detail / get-order-history endpoints and user.order.
type OrderRsp struct {
	OrderID      utils.Str `json:"order_id"`
	ClientOid    string    `json:"client_oid"`
	Instrument   string    `json:"instrument_name"`
	OrderType    string    `json:"order_type"`
	TimeInForce  string    `json:"time_in_force"`
	Side         string    `json:"side"`
	ExecInst     []string  `json:"exec_inst"`
	Quantity     utils.Num `json:"quantity"`
	LimitPrice   utils.Num `json:"limit_price"`
	RefPrice     utils.Num `json:"ref_price"`
	AvgPrice     utils.Num `json:"avg_price"`
	CumQuantity  utils.Num `json:"cumulative_quantity"`
	CumValue     utils.Num `json:"cumulative_value"`
	CumFee       utils.Num `json:"cumulative_fee"`
	Status       string    `json:"status"`
	FeeCurrency  string    `json:"fee_instrument_name"`
	CreateTime   utils.Num `json:"create_time"`
	UpdateTime   utils.Num `json:"update_time"`
	Reason       string    `json:"reason"`
	RejectReason string    `json:"reject_reason"`
}

// TradeRsp is a public trade of public/get-trades and trade.* pushes.
type TradeRsp struct {
	ID         utils.Str `json:"d"`
	Time       utils.Num `json:"t"`
	Price      utils.Num `json:"p"`
	Quantity   utils.Num `json:"q"`
	Side       string    `json:"s"`
	Instrument string    `json:"i"`
}

// MyTradeRsp is a fill of private/get-trades and user.trade.
type MyTradeRsp struct {
	TradeID     utils.Str `json:"trade_id"`
	OrderID     utils.Str `json:"order_id"`
	ClientOid   string    `json:"client_oid"`
	Instrument  string    `json:"instrument_name"`
	Side        string    `json:"side"`
	TakerSide   string    `json:"taker_side"`
	Quantity    utils.Num `json:"traded_quantity"`
	Price       utils.Num `json:"traded_price"`
	Fees        utils.Num `json:"fees"` // negative: deducted from the balance
	FeeCurrency string    `json:"fee_instrument_name"`
	CreateTime  utils.Num `json:"create_time"`
}

// BalanceRsp is the account item of private/user-balance and user.balance.
type BalanceRsp struct {
	Currency  string `json:"instrument_name"`
	Positions []struct {
		Currency string    `json:"instrument_name"`
		Quantity utils.Num `json:"quantity"`
		Reserved utils.Num `json:"reserved_qty"`
	} `json:"position_balances"`
}

// PositionRsp is an item of private/get-positions and user.positions.
type PositionRsp struct {
	Instrument  string    `json:"instrument_name"`
	Quantity    utils.Num `json:"quantity"`
	Cost        utils.Num `json:"cost"`
	OpenPosCost utils.Num `json:"open_pos_cost"`
	OpenPnl     utils.Num `json:"open_position_pnl"`
	UpdateMs    utils.Num `json:"update_timestamp_ms"`
	IsolationID utils.Str `json:"isolation_id"`
	IsolType    string    `json:"isolation_type"`
	Margin      utils.Num `json:"pos_initial_margin"`
	MaintMargin utils.Num `json:"pos_maintenance_margin"`
	MarkPrice   utils.Num `json:"mark_price"`
	Leverage    utils.Num `json:"leverage"`
	LiqPrice    utils.Num `json:"liquidation_price"`
}

// ValueRsp is a (t, v) row of public/get-valuations and mark.* / funding.* pushes.
type ValueRsp struct {
	Time  utils.Num `json:"t"`
	Value utils.Num `json:"v"`
}

// OrderAck is the result of create-order, cancel-order and amend-order.
type OrderAck struct {
	OrderID   utils.Str `json:"order_id"`
	ClientOid string    `json:"client_oid"`
}
