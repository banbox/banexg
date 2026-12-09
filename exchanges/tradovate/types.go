package tradovate

import (
	"encoding/json"
	"strconv"
	"strings"
)

// The JSON entities of the REST API and the user stream. Numbers use the plain types: ids fit in 53 bits.

type Account struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Active   bool   `json:"active"`
	Closed   bool   `json:"closed"`
	Readonly bool   `json:"readonly"`
}

type Product struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	ProductType   string  `json:"productType"`
	Status        string  `json:"status"`
	CurrencyID    int64   `json:"currencyId"`
	ExchangeID    int64   `json:"exchangeId"`
	ValuePerPoint float64 `json:"valuePerPoint"`
	TickSize      float64 `json:"tickSize"`
}

type Exchange struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	MicCode string `json:"micCode"`
}

type Currency struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Maturity struct {
	ID              int64  `json:"id"`
	ProductID       int64  `json:"productId"`
	ExpirationMonth int    `json:"expirationMonth"` // YYYYMM
	ExpirationDate  string `json:"expirationDate"`
	IsFront         bool   `json:"isFront"`
}

type Contract struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	ContractMaturityID int64  `json:"contractMaturityId"`
}

// Order is the order header; quantity, type and prices are in the OrderVersion.
type Order struct {
	ID         int64  `json:"id"`
	AccountID  int64  `json:"accountId"`
	ContractID int64  `json:"contractId"`
	Timestamp  string `json:"timestamp"`
	Action     string `json:"action"`
	OrdStatus  string `json:"ordStatus"`
	ReduceOnly bool   `json:"reduceOnly"`
	ClOrdID    string `json:"clOrdId"`
}

type OrderVersion struct {
	ID          int64   `json:"id"`
	OrderID     int64   `json:"orderId"`
	OrderQty    float64 `json:"orderQty"`
	OrderType   string  `json:"orderType"`
	Price       float64 `json:"price"`
	StopPrice   float64 `json:"stopPrice"`
	TimeInForce string  `json:"timeInForce"`
	ExpireTime  string  `json:"expireTime"`
	Text        string  `json:"text"`
}

type Fill struct {
	ID         int64   `json:"id"`
	OrderID    int64   `json:"orderId"`
	ContractID int64   `json:"contractId"`
	Timestamp  string  `json:"timestamp"`
	Action     string  `json:"action"`
	Qty        float64 `json:"qty"`
	Price      float64 `json:"price"`
	Active     bool    `json:"active"`
}

type Position struct {
	ID         int64   `json:"id"`
	AccountID  int64   `json:"accountId"`
	ContractID int64   `json:"contractId"`
	Timestamp  string  `json:"timestamp"`
	NetPos     float64 `json:"netPos"`
	NetPrice   float64 `json:"netPrice"`
	PrevPos    float64 `json:"prevPos"`
	PrevPrice  float64 `json:"prevPrice"`
}

type CashBalance struct {
	ID         int64   `json:"id"`
	AccountID  int64   `json:"accountId"`
	CurrencyID int64   `json:"currencyId"`
	Amount     float64 `json:"amount"`
}

type Snapshot struct {
	TotalCashValue    float64 `json:"totalCashValue"`
	NetLiq            float64 `json:"netLiq"`
	OpenPnL           float64 `json:"openPnL"`
	RealizedPnL       float64 `json:"realizedPnL"`
	InitialMargin     float64 `json:"initialMargin"`
	MaintenanceMargin float64 `json:"maintenanceMargin"`
}

// Place/modify/cancel results: a non-empty failureReason other than Success is a rejection.
type orderResult struct {
	OrderID   int64 `json:"orderId"`
	CommandID int64 `json:"commandId"`
}

// penalty is the time penalty body of a rate limited endpoint (HTTP 200 or WebSocket status 200).
type penalty struct {
	Ticket  string  `json:"p-ticket"`
	Time    float64 `json:"p-time"`
	Captcha bool    `json:"p-captcha"`
	Message string  `json:"p-message"`
}

// msg is one element of an "a[...]" frame: a response (i, s, d) or a pushed event (e, d).
type msg struct {
	I json.RawMessage `json:"i,omitempty"` // request id: a number, sometimes a string
	S int             `json:"s,omitempty"`
	E string          `json:"e,omitempty"`
	D json.RawMessage `json:"d,omitempty"`
}

func (m *msg) id() (int64, bool) {
	s := strings.Trim(strings.TrimSpace(string(m.I)), `"`)
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// Market data entities.

type entry struct {
	Price float64 `json:"price"`
	Size  float64 `json:"size"`
}

type quoteMsg struct {
	Timestamp  string           `json:"timestamp"`
	ContractID int64            `json:"contractId"`
	Entries    map[string]entry `json:"entries"`
}

type domMsg struct {
	ContractID int64   `json:"contractId"`
	Timestamp  string  `json:"timestamp"`
	Bids       []entry `json:"bids"`
	Offers     []entry `json:"offers"`
}

type bar struct {
	Timestamp  string  `json:"timestamp"`
	Open       float64 `json:"open"`
	High       float64 `json:"high"`
	Low        float64 `json:"low"`
	Close      float64 `json:"close"`
	UpVolume   float64 `json:"upVolume"`
	DownVolume float64 `json:"downVolume"`
}

// chartPacket is one element of "charts": bars of a regular chart, or the end of history marker.
type chartPacket struct {
	ID   int64  `json:"id"`
	Src  string `json:"s"`
	Bars []bar  `json:"bars"`
	EOH  bool   `json:"eoh"`
}

type propsMsg struct {
	EntityType string          `json:"entityType"`
	EventType  string          `json:"eventType"`
	Entity     json.RawMessage `json:"entity"`
}
