package webull

import (
	"encoding/json"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type Webull struct {
	*banexg.Exchange
	accIDs  map[string]string // account name -> Webull account_id, resolved once
	accLock sync.Mutex
}

// AccountInfo is an item of GET /trading/accounts/list.
type AccountInfo struct {
	AccountID   string `json:"account_id"`
	AccountType string `json:"account_type"`
}

// Instrument is an item of GET /trading/instruments/stocks/profiles/list.
type Instrument struct {
	Symbol       string    `json:"symbol"`
	Name         string    `json:"name"`
	InstrumentID string    `json:"instrument_id"`
	ExchangeCode string    `json:"exchange_code"`
	Category     string    `json:"category"`
	SubCategory  string    `json:"sub_category"`
	Status       string    `json:"status"`
	Fractionable bool      `json:"fractionable"`
	LotSize      utils.Num `json:"lot_size"`
	Currency     string    `json:"currency"`
}

type InstrumentPage struct {
	Data          []json.RawMessage `json:"data"`
	PaginationKey string            `json:"pagination_key"`
}

// Balance is GET /trading/assets/balances/get.
type Balance struct {
	TotalAssetCurrency       string          `json:"total_asset_currency"`
	TotalNetLiquidationValue utils.Num       `json:"total_net_liquidation_value"`
	CurrencyAssets           []CurrencyAsset `json:"account_currency_assets"`
}

type CurrencyAsset struct {
	Currency            string    `json:"currency"`
	CashBalance         utils.Num `json:"cash_balance"`
	BuyingPower         utils.Num `json:"buying_power"`
	NetLiquidationValue utils.Num `json:"net_liquidation_value"`
	MarketValue         utils.Num `json:"market_value"`
}

// Position is an item of GET /trading/assets/positions/list.
type Position struct {
	Symbol         string    `json:"symbol"`
	Currency       string    `json:"currency"`
	Quantity       utils.Num `json:"quantity"`
	CostPrice      utils.Num `json:"cost_price"`
	LastPrice      utils.Num `json:"last_price"`
	MarketValue    utils.Num `json:"market_value"`
	UnrealizedPL   utils.Num `json:"unrealized_profit_loss"`
	UnrealizedRate utils.Num `json:"unrealized_profit_loss_rate"`
	InstrumentType string    `json:"instrument_type"`
}

// OrderGroup is one entry of the order query endpoints; combo orders carry several orders.
type OrderGroup struct {
	ClientOrderID string      `json:"client_order_id"`
	Orders        []OrderItem `json:"orders"`
}

type OrderItem struct {
	ClientOrderID  string    `json:"client_order_id"`
	OrderID        string    `json:"order_id"`
	Symbol         string    `json:"symbol"`
	Side           string    `json:"side"`
	Status         string    `json:"status"`
	OrderType      string    `json:"order_type"`
	TimeInForce    string    `json:"time_in_force"`
	TotalQuantity  utils.Num `json:"total_quantity"`
	FilledQuantity utils.Num `json:"filled_quantity"`
	FilledPrice    utils.Num `json:"filled_price"`
	LimitPrice     utils.Num `json:"limit_price"`
	StopPrice      utils.Num `json:"stop_price"`
	PlaceTimeAt    string    `json:"place_time_at"`
	FilledTimeAt   string    `json:"filled_time_at"`
}

type OrderPage struct {
	Data          []json.RawMessage `json:"data"`
	PaginationKey string            `json:"pagination_key"`
}

// Snapshot is an item of GET /market-data/stocks/snapshots/list.
type Snapshot struct {
	Symbol        string      `json:"symbol"`
	Price         utils.Num   `json:"price"`
	Open          utils.Num   `json:"open"`
	High          utils.Num   `json:"high"`
	Low           utils.Num   `json:"low"`
	PreClose      utils.Num   `json:"pre_close"`
	Volume        utils.Num   `json:"volume"`
	Change        utils.Num   `json:"change"`
	Bid           utils.Num   `json:"bid"`
	Ask           utils.Num   `json:"ask"`
	BidSize       utils.Num   `json:"bid_size"`
	AskSize       utils.Num   `json:"ask_size"`
	LastTradeTime json.Number `json:"last_trade_time"`
	QuoteTime     json.Number `json:"quote_time"`
}

type DepthLevel struct {
	Price utils.Num `json:"price"`
	Size  utils.Num `json:"size"`
}

// Depth is GET /market-data/stocks/depths/list.
type Depth struct {
	QuoteTime json.Number  `json:"quote_time"`
	Asks      []DepthLevel `json:"asks"`
	Bids      []DepthLevel `json:"bids"`
}

type Bar struct {
	Time   string    `json:"time"`
	Open   utils.Num `json:"open"`
	High   utils.Num `json:"high"`
	Low    utils.Num `json:"low"`
	Close  utils.Num `json:"close"`
	Volume utils.Num `json:"volume"`
}

// BarsResp is POST /market-data/stocks/bars/list.
type BarsResp struct {
	Result []struct {
		Symbol string `json:"symbol"`
		Result []Bar  `json:"result"`
	} `json:"result"`
}

// OrderAck is the response of place, replace and cancel.
type OrderAck struct {
	ClientOrderID string `json:"client_order_id"`
	OrderID       string `json:"order_id"`
}
