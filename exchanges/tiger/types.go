package tiger

import (
	"encoding/json"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type Tiger struct {
	*banexg.Exchange
	accLock   sync.Mutex
	accIDs    map[string]string // account name -> Tiger account number
	accTypes  map[string]string // Tiger account number -> accountType (GLOBAL, STANDARD, PAPER ...)
	grabLock  sync.Mutex
	grabbedOk bool
}

// Envelope is the response of every method: {"code":0,"message":"success","data":...}.
type Envelope struct {
	Code    utils.Num       `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type AccountInfo struct {
	Account     string `json:"account"`
	AccountType string `json:"accountType"`
	Capability  string `json:"capability"`
	Status      string `json:"status"`
}

type SymbolName struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
}

type TickSize struct {
	Begin    utils.Str `json:"begin"`
	End      utils.Str `json:"end"`
	TickSize utils.Num `json:"tickSize"`
}

// Contract is an item of `contracts`.
type Contract struct {
	Symbol          string     `json:"symbol"`
	Name            string     `json:"name"`
	Currency        string     `json:"currency"`
	SecType         string     `json:"secType"`
	Market          string     `json:"market"`
	PrimaryExchange string     `json:"primaryExchange"`
	LotSize         utils.Num  `json:"lotSize"`
	Tradeable       *bool      `json:"tradeable"`
	IsEtf           bool       `json:"isEtf"`
	Fractional      bool       `json:"supportFractionalShare"`
	TickSizes       []TickSize `json:"tickSizes"`
	// margin and short data of the account the contract was asked for; absent fields stay nil/0
	Shortable              interface{} `json:"shortable"` // bool, or a number of shares on some responses
	Marginable             *bool       `json:"marginable"`
	LongInitialMargin      utils.Num   `json:"longInitialMargin"`
	LongMaintenanceMargin  utils.Num   `json:"longMaintenanceMargin"`
	ShortInitialMargin     utils.Num   `json:"shortInitialMargin"`
	ShortMaintenanceMargin utils.Num   `json:"shortMaintenanceMargin"`
}

// Brief is an item of `quote_real_time`.
type Brief struct {
	Symbol      string    `json:"symbol"`
	LatestPrice utils.Num `json:"latestPrice"`
	LatestTime  utils.Num `json:"latestTime"`
	PreClose    utils.Num `json:"preClose"`
	Open        utils.Num `json:"open"`
	High        utils.Num `json:"high"`
	Low         utils.Num `json:"low"`
	AskPrice    utils.Num `json:"askPrice"`
	AskSize     utils.Num `json:"askSize"`
	BidPrice    utils.Num `json:"bidPrice"`
	BidSize     utils.Num `json:"bidSize"`
	Volume      utils.Num `json:"volume"`
	Amount      utils.Num `json:"amount"`
	Status      string    `json:"status"`
}

type KlineItem struct {
	Time   utils.Num `json:"time"`
	Open   utils.Num `json:"open"`
	High   utils.Num `json:"high"`
	Low    utils.Num `json:"low"`
	Close  utils.Num `json:"close"`
	Volume utils.Num `json:"volume"`
	Amount utils.Num `json:"amount"`
}

// KlineResp is an item of `kline`.
type KlineResp struct {
	Symbol        string      `json:"symbol"`
	NextPageToken string      `json:"nextPageToken"`
	Items         []KlineItem `json:"items"`
}

type DepthLevel struct {
	Price  utils.Num `json:"price"`
	Volume utils.Num `json:"volume"`
	Count  utils.Num `json:"count"`
}

type Depth struct {
	Symbol string       `json:"symbol"`
	Asks   []DepthLevel `json:"asks"`
	Bids   []DepthLevel `json:"bids"`
}

// Position is an item of `positions`. Position/PositionScale form the quantity (773 with scale 5 = 0.00773);
// PositionQty is the decimal value.
type Position struct {
	Symbol         string    `json:"symbol"`
	Market         string    `json:"market"`
	Currency       string    `json:"currency"`
	Position       utils.Num `json:"position"`
	PositionScale  utils.Num `json:"positionScale"`
	PositionQty    *float64  `json:"positionQty"`
	AverageCost    utils.Num `json:"averageCost"`
	LatestPrice    utils.Num `json:"latestPrice"`
	MarketValue    utils.Num `json:"marketValue"`
	UnrealizedPnl  utils.Num `json:"unrealizedPnl"`
	UnrealizedRate utils.Num `json:"unrealizedPnlPercent"`
	UpdateTime     utils.Num `json:"updateTimestamp"`
}

// Order is an item of `orders` / `active_orders`. id is the global order id (above 2^53: keep it as text).
type Order struct {
	ID                  utils.Str `json:"id"`
	OrderID             utils.Str `json:"orderId"`
	Symbol              string    `json:"symbol"`
	Market              string    `json:"market"`
	Currency            string    `json:"currency"`
	Action              string    `json:"action"`
	OrderType           string    `json:"orderType"`
	TotalQuantity       utils.Num `json:"totalQuantity"`
	TotalQuantityScale  utils.Num `json:"totalQuantityScale"`
	FilledQuantity      utils.Num `json:"filledQuantity"`
	FilledQuantityScale utils.Num `json:"filledQuantityScale"`
	LimitPrice          utils.Num `json:"limitPrice"`
	AuxPrice            utils.Num `json:"auxPrice"`
	TrailingPercent     utils.Num `json:"trailingPercent"`
	AvgFillPrice        utils.Num `json:"avgFillPrice"`
	Commission          utils.Num `json:"commission"`
	TimeInForce         string    `json:"timeInForce"`
	OutsideRth          *bool     `json:"outsideRth"`
	Status              utils.Str `json:"status"`
	OpenTime            utils.Num `json:"openTime"`
	LatestTime          utils.Num `json:"latestTime"`
	UpdateTime          utils.Num `json:"updateTime"`
	UserMark            string    `json:"userMark"`
}

// ItemPage is the data of list methods (orders, positions, accounts ...): {"items":[...],"nextPageToken":"..."}.
type ItemPage struct {
	Items         []json.RawMessage `json:"items"`
	NextPageToken string            `json:"nextPageToken"`
}

// OrderAck is the data of `place_order` / `modify_order` / `cancel_order`.
type OrderAck struct {
	ID      utils.Str `json:"id"`
	OrderID utils.Str `json:"orderId"`
}

type CalendarDay struct {
	Date string `json:"date"`
	Type string `json:"type"`
}

type CorpItem struct {
	ActionType  string    `json:"actionType"`
	ExecuteDate utils.Str `json:"executeDate"`
	PayDate     utils.Str `json:"payDate"`
	Amount      utils.Num `json:"amount"`
	Currency    string    `json:"currency"`
	FromFactor  utils.Num `json:"fromFactor"`
	ToFactor    utils.Num `json:"toFactor"`
	Ratio       utils.Num `json:"ratio"`
}

// Asset is an item of `assets` (global and paper accounts): summary fields plus per segment figures.
type Asset struct {
	Account        string         `json:"account"`
	Currency       string         `json:"currency"`
	NetLiquidation utils.Num      `json:"netLiquidation"`
	CashValue      utils.Num      `json:"cashValue"`
	AvailableFunds utils.Num      `json:"availableFunds"`
	BuyingPower    utils.Num      `json:"buyingPower"`
	Segments       []AssetSegment `json:"segments"`
}

type AssetSegment struct {
	Category       string    `json:"category"`
	Currency       string    `json:"currency"`
	NetLiquidation utils.Num `json:"netLiquidation"`
	CashBalance    utils.Num `json:"cashBalance"`
	CashValue      utils.Num `json:"cashValue"`
	AvailableFunds utils.Num `json:"availableFunds"`
	CashAvailable  utils.Num `json:"cashAvailableForTrade"`
	// CurrencyAssets lists the cash per currency (prime_assets).
	CurrencyAssets []CurrencyAsset `json:"currencyAssets"`
}

type CurrencyAsset struct {
	Currency      string    `json:"currency"`
	CashBalance   utils.Num `json:"cashBalance"`
	CashAvailable utils.Num `json:"cashAvailableForTrade"`
}

// AssetPage is the data of `assets` / `prime_assets`.
type AssetPage struct {
	Items []json.RawMessage `json:"items"`
}
