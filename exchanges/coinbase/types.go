package coinbase

import (
	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
)

type Coinbase struct {
	*banexg.Exchange
	// fills tracks cumulative fills per order id to turn order pushes into per-fill MyTrades.
	fills banexg.FillTracker
	// seqs holds the last sequence_num seen per stream client to detect dropped messages.
	seqs seqTracker
}

// Product is an item of market/products (spot).
type Product struct {
	ProductId       string    `json:"product_id"`
	Price           utils.Num `json:"price"`
	PricePct24h     utils.Num `json:"price_percentage_change_24h"`
	Volume24h       utils.Num `json:"volume_24h"`
	BaseIncrement   utils.Num `json:"base_increment"`
	QuoteIncrement  utils.Num `json:"quote_increment"`
	PriceIncrement  utils.Num `json:"price_increment"`
	QuoteMinSize    utils.Num `json:"quote_min_size"`
	QuoteMaxSize    utils.Num `json:"quote_max_size"`
	BaseMinSize     utils.Num `json:"base_min_size"`
	BaseMaxSize     utils.Num `json:"base_max_size"`
	Status          string    `json:"status"`
	IsDisabled      bool      `json:"is_disabled"`
	TradingDisabled bool      `json:"trading_disabled"`
	CancelOnly      bool      `json:"cancel_only"`
	ViewOnly        bool      `json:"view_only"`
	ProductType     string    `json:"product_type"`
	BaseCurrencyId  string    `json:"base_currency_id"`
	QuoteCurrencyId string    `json:"quote_currency_id"`
	High24h         utils.Num `json:"high_24h"`
	Low24h          utils.Num `json:"low_24h"`
	BestBid         utils.Num `json:"best_bid_price"`
	BestAsk         utils.Num `json:"best_ask_price"`
}

type Products struct {
	Products []*Product `json:"products"`
}

type BookLevel struct {
	Price utils.Num `json:"price"`
	Size  utils.Num `json:"size"`
}

type BookRes struct {
	PriceBook struct {
		Bids []BookLevel `json:"bids"`
		Asks []BookLevel `json:"asks"`
		Time string      `json:"time"`
	} `json:"pricebook"`
}

type Candle struct {
	Start  utils.Num `json:"start"`
	Low    utils.Num `json:"low"`
	High   utils.Num `json:"high"`
	Open   utils.Num `json:"open"`
	Close  utils.Num `json:"close"`
	Volume utils.Num `json:"volume"`
}

type TickerRes struct {
	BestBid utils.Num `json:"best_bid"`
	BestAsk utils.Num `json:"best_ask"`
}

type Amount struct {
	Value    utils.Num `json:"value"`
	Currency string    `json:"currency"`
}

type Account struct {
	Currency  string `json:"currency"`
	Available Amount `json:"available_balance"`
	Hold      Amount `json:"hold"`
}

type AccountsRes struct {
	Accounts []*Account `json:"accounts"`
	HasNext  bool       `json:"has_next"`
	Cursor   string     `json:"cursor"`
}

// OrderCfg is the single entry of Order.order_configuration (whatever its key).
type OrderCfg struct {
	BaseSize      utils.Num `json:"base_size"`
	QuoteSize     utils.Num `json:"quote_size"`
	LimitPrice    utils.Num `json:"limit_price"`
	StopPrice     utils.Num `json:"stop_price"`
	PostOnly      bool      `json:"post_only"`
	StopDirection string    `json:"stop_direction"`
}

// Order is a REST order (orders/historical/*).
type Order struct {
	OrderId            string              `json:"order_id"`
	ProductId          string              `json:"product_id"`
	Side               string              `json:"side"`
	ClientOrderId      string              `json:"client_order_id"`
	Status             string              `json:"status"`
	TimeInForce        string              `json:"time_in_force"`
	CreatedTime        string              `json:"created_time"`
	LastFillTime       string              `json:"last_fill_time"`
	FilledSize         utils.Num           `json:"filled_size"`
	AverageFilledPrice utils.Num           `json:"average_filled_price"`
	FilledValue        utils.Num           `json:"filled_value"`
	TotalFees          utils.Num           `json:"total_fees"`
	SizeInQuote        bool                `json:"size_in_quote"`
	OrderType          string              `json:"order_type"`
	OrderConfiguration map[string]OrderCfg `json:"order_configuration"`
}

type OrderRes struct {
	Order *Order `json:"order"`
}

type OrdersRes struct {
	Orders  []*Order `json:"orders"`
	HasNext bool     `json:"has_next"`
	Cursor  string   `json:"cursor"`
}

type Fill struct {
	TradeId     string    `json:"trade_id"`
	OrderId     string    `json:"order_id"`
	TradeTime   string    `json:"trade_time"`
	Price       utils.Num `json:"price"`
	Size        utils.Num `json:"size"`
	Commission  utils.Num `json:"commission"`
	ProductId   string    `json:"product_id"`
	Liquidity   string    `json:"liquidity_indicator"`
	SizeInQuote bool      `json:"size_in_quote"`
	Side        string    `json:"side"`
}

type FillsRes struct {
	Fills  []*Fill `json:"fills"`
	Cursor string  `json:"cursor"`
}

// NewOrderRes is the create order response; failures arrive as HTTP 200 with success=false.
type NewOrderRes struct {
	Success         bool `json:"success"`
	SuccessResponse struct {
		OrderId string `json:"order_id"`
	} `json:"success_response"`
	ErrorResponse struct {
		Error         string `json:"error"`
		Message       string `json:"message"`
		ErrorDetails  string `json:"error_details"`
		FailureReason string `json:"new_order_failure_reason"`
	} `json:"error_response"`
}

type EditOrderRes struct {
	Success bool `json:"success"`
	Errors  []struct {
		EditFailureReason string `json:"edit_failure_reason"`
	} `json:"errors"`
}

type CancelRes struct {
	Results []struct {
		Success       bool   `json:"success"`
		FailureReason string `json:"failure_reason"`
		OrderId       string `json:"order_id"`
	} `json:"results"`
}
