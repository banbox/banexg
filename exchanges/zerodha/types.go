package zerodha

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// Zerodha is the Kite Connect v3 adapter (NSE / BSE stocks, NFO / BFO futures and options).
type Zerodha struct {
	*banexg.Exchange

	tokens       sync.Map // account -> access token set by SetAccessToken / GenerateSession
	varieties    sync.Map // order id -> variety, needed to modify or cancel an order
	tokenMarkets sync.Map // instrument token -> *banexg.Market of the watched books
	fills        banexg.FillTracker
	quota        orderQuota
	lastFrame    atomic.Int64 // unix ms of the last frame (heartbeats included) of the stream
}

// envelope is the common body of Kite responses: {"status":"success","data":...} or {"status":"error",...}.
type envelope struct {
	Status    string          `json:"status"`
	Data      json.RawMessage `json:"data"`
	Message   string          `json:"message"`
	ErrorType string          `json:"error_type"`
}

// Session is the data of POST /session/token.
type Session struct {
	UserID      string `json:"user_id"`
	UserName    string `json:"user_name"`
	Email       string `json:"email"`
	Broker      string `json:"broker"`
	AccessToken string `json:"access_token"`
	PublicToken string `json:"public_token"`
	LoginTime   string `json:"login_time"`
}

type depthRow struct {
	Price    utils.Num `json:"price"`
	Quantity utils.Num `json:"quantity"`
	Orders   utils.Num `json:"orders"`
}

type quoteRow struct {
	Token     uint32    `json:"instrument_token"`
	Timestamp string    `json:"timestamp"`
	LastPrice utils.Num `json:"last_price"`
	Volume    utils.Num `json:"volume"`
	AvgPrice  utils.Num `json:"average_price"`
	OI        utils.Num `json:"oi"`
	Lower     utils.Num `json:"lower_circuit_limit"`
	Upper     utils.Num `json:"upper_circuit_limit"`
	Ohlc      struct {
		Open  utils.Num `json:"open"`
		High  utils.Num `json:"high"`
		Low   utils.Num `json:"low"`
		Close utils.Num `json:"close"`
	} `json:"ohlc"`
	Depth struct {
		Buy  []depthRow `json:"buy"`
		Sell []depthRow `json:"sell"`
	} `json:"depth"`
}

// orderRow is an order of GET /orders, GET /orders/{id} and of the websocket postbacks.
type orderRow struct {
	OrderID         string    `json:"order_id"`
	ParentOrderID   utils.Str `json:"parent_order_id"`
	ExchangeOrderID utils.Str `json:"exchange_order_id"`
	Status          string    `json:"status"`
	StatusMessage   string    `json:"status_message"`
	OrderTime       string    `json:"order_timestamp"`
	ExchangeTime    string    `json:"exchange_timestamp"`
	ExchangeUpdate  string    `json:"exchange_update_timestamp"`
	Variety         string    `json:"variety"`
	Exchange        string    `json:"exchange"`
	TradingSymbol   string    `json:"tradingsymbol"`
	OrderType       string    `json:"order_type"`
	TransactionType string    `json:"transaction_type"`
	Validity        string    `json:"validity"`
	Product         string    `json:"product"`
	Quantity        utils.Num `json:"quantity"`
	Price           utils.Num `json:"price"`
	TriggerPrice    utils.Num `json:"trigger_price"`
	AveragePrice    utils.Num `json:"average_price"`
	Filled          utils.Num `json:"filled_quantity"`
	Pending         utils.Num `json:"pending_quantity"`
	Tag             string    `json:"tag"`
}

type positionRow struct {
	TradingSymbol string    `json:"tradingsymbol"`
	Exchange      string    `json:"exchange"`
	Product       string    `json:"product"`
	Quantity      utils.Num `json:"quantity"`
	T1Quantity    utils.Num `json:"t1_quantity"`
	AveragePrice  utils.Num `json:"average_price"`
	LastPrice     utils.Num `json:"last_price"`
	Pnl           utils.Num `json:"pnl"`
	Realised      utils.Num `json:"realised"`
}

type marginSeg struct {
	Net       utils.Num `json:"net"`
	Available struct {
		Cash        utils.Num `json:"cash"`
		LiveBalance utils.Num `json:"live_balance"`
		Collateral  utils.Num `json:"collateral"`
	} `json:"available"`
	Utilised struct {
		Debits utils.Num `json:"debits"`
	} `json:"utilised"`
}
