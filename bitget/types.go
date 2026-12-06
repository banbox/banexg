package bitget

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/sasha-s/go-deadlock"
)

// WsPendingRecon stores info needed to restore subscriptions after the reconnection login.
type WsPendingRecon struct {
	Client     *banexg.WsClient
	ConnID     int
	Generation uint64
	Keys       []string
}

type Bitget struct {
	*banexg.Exchange
	// LeverageBrackets caches leverage tiers by symbol id.
	LeverageBrackets     map[string]*banexg.SymbolLvgBrackets
	LeverageBracketsLock deadlock.Mutex
	// marginModes remembers the mode chosen by SetMarginMode per account and symbol.
	marginModes    map[string]string
	marginModeLock deadlock.Mutex
	// WsAuthDone tracks login completion channels per client key; WsAuthed whether the login succeeded.
	WsAuthDone      map[string]chan *errs.Error
	WsAuthed        map[string]bool
	WsPendingRecons map[string]*WsPendingRecon
	WsAuthLock      deadlock.Mutex
	// fillSeen de-duplicates repeated order channel fill pushes.
	fillSeen fillSeen
}

// numStr accepts both JSON strings and numbers (merge-depth returns numeric levels).
type numStr string

func (n *numStr) UnmarshalJSON(b []byte) error {
	*n = numStr(strings.Trim(string(b), `"`))
	return nil
}

// SpotSymbol describes /spot/public/symbols item.
type SpotSymbol struct {
	Symbol             string `json:"symbol"`
	BaseCoin           string `json:"baseCoin"`
	QuoteCoin          string `json:"quoteCoin"`
	MinTradeAmount     string `json:"minTradeAmount"`
	MaxTradeAmount     string `json:"maxTradeAmount"`
	TakerFeeRate       string `json:"takerFeeRate"`
	MakerFeeRate       string `json:"makerFeeRate"`
	PricePrecision     string `json:"pricePrecision"`
	QuantityPrecision  string `json:"quantityPrecision"`
	MinTradeUSDT       string `json:"minTradeUSDT"`
	MaxMarketOrderCost string `json:"maxMarketOrderValue"`
	Status             string `json:"status"`
	OpenTime           string `json:"openTime"`
}

// Contract describes /mix/market/contracts item.
type Contract struct {
	Symbol             string   `json:"symbol"`
	BaseCoin           string   `json:"baseCoin"`
	QuoteCoin          string   `json:"quoteCoin"`
	SupportMarginCoins []string `json:"supportMarginCoins"`
	MakerFeeRate       string   `json:"makerFeeRate"`
	TakerFeeRate       string   `json:"takerFeeRate"`
	MinTradeNum        string   `json:"minTradeNum"`
	PriceEndStep       string   `json:"priceEndStep"`
	PricePlace         string   `json:"pricePlace"`
	SizeMultiplier     string   `json:"sizeMultiplier"`
	SymbolType         string   `json:"symbolType"` // perpetual / delivery
	MinTradeUSDT       string   `json:"minTradeUSDT"`
	SymbolStatus       string   `json:"symbolStatus"`
	DeliveryTime       string   `json:"deliveryTime"`
	LaunchTime         string   `json:"launchTime"`
	MinLever           string   `json:"minLever"`
	MaxLever           string   `json:"maxLever"`
	MaxMarketOrderQty  string   `json:"maxMarketOrderQty"`
	MaxOrderQty        string   `json:"maxOrderQty"`
}

// Ticker describes spot and mix ticker items (mix ones carry mark/index/funding too).
type Ticker struct {
	Symbol      string `json:"symbol"`
	LastPr      string `json:"lastPr"`
	AskPr       string `json:"askPr"`
	AskSz       string `json:"askSz"`
	BidPr       string `json:"bidPr"`
	BidSz       string `json:"bidSz"`
	High24h     string `json:"high24h"`
	Low24h      string `json:"low24h"`
	Open        string `json:"open"`    // spot 24h open
	Open24h     string `json:"open24h"` // mix 24h open
	BaseVolume  string `json:"baseVolume"`
	QuoteVolume string `json:"quoteVolume"`
	MarkPrice   string `json:"markPrice"`
	IndexPrice  string `json:"indexPrice"`
	Ts          string `json:"ts"`
}

// OrderBook describes /market/orderbook and /market/merge-depth data.
type OrderBook struct {
	Asks [][]numStr `json:"asks"`
	Bids [][]numStr `json:"bids"`
	Ts   string     `json:"ts"`
}

// SpotAsset describes /spot/account/assets item.
type SpotAsset struct {
	Coin      string `json:"coin"`
	Available string `json:"available"`
	Frozen    string `json:"frozen"`
	Locked    string `json:"locked"`
	UTime     string `json:"uTime"`
}

// MixAccount describes /mix/account/accounts item.
type MixAccount struct {
	MarginCoin    string `json:"marginCoin"`
	Locked        string `json:"locked"`
	Available     string `json:"available"`
	AccountEquity string `json:"accountEquity"`
	Equity        string `json:"equity"` // ws
	UnrealizedPL  string `json:"unrealizedPL"`
	// leverage fields of /mix/account/account
	CrossedMarginLeverage string `json:"crossedMarginLeverage"`
	IsolatedLongLever     string `json:"isolatedLongLever"`
	IsolatedShortLever    string `json:"isolatedShortLever"`
	MarginMode            string `json:"marginMode"`
	PosMode               string `json:"posMode"`
}

// Position describes /mix/position/all-position item and the ws positions channel.
type Position struct {
	PosId          string `json:"posId"`
	Symbol         string `json:"symbol"`
	InstId         string `json:"instId"`
	MarginCoin     string `json:"marginCoin"`
	HoldSide       string `json:"holdSide"`
	MarginMode     string `json:"marginMode"`
	PosMode        string `json:"posMode"`
	Total          string `json:"total"`
	OpenPriceAvg   string `json:"openPriceAvg"`
	Leverage       string `json:"leverage"`
	MarginSize     string `json:"marginSize"`
	UnrealizedPL   string `json:"unrealizedPL"`
	LiquidationPx  string `json:"liquidationPrice"`
	KeepMarginRate string `json:"keepMarginRate"`
	MarkPrice      string `json:"markPrice"`
	MarginRatio    string `json:"marginRatio"`
	CTime          string `json:"cTime"`
	UTime          string `json:"uTime"`
}

// Order describes spot/mix order items of REST and the ws orders channel.
type Order struct {
	Symbol        string `json:"symbol"`
	InstId        string `json:"instId"` // ws
	OrderId       string `json:"orderId"`
	ClientOid     string `json:"clientOid"`
	Price         string `json:"price"`
	PriceAvg      string `json:"priceAvg"`
	Size          string `json:"size"`
	BaseVolume    string `json:"baseVolume"`
	AccBaseVolume string `json:"accBaseVolume"` // ws, accumulated filled
	QuoteVolume   string `json:"quoteVolume"`
	OrderType     string `json:"orderType"`
	Side          string `json:"side"`
	Force         string `json:"force"`
	State         string `json:"state"`  // mix detail
	Status        string `json:"status"` // spot and mix lists
	PosSide       string `json:"posSide"`
	TradeSide     string `json:"tradeSide"`
	ReduceOnly    string `json:"reduceOnly"`
	MarginCoin    string `json:"marginCoin"`
	Fee           string `json:"fee"`
	FeeDetail     any    `json:"feeDetail"`
	CTime         string `json:"cTime"`
	UTime         string `json:"uTime"`
	// ws fill fields
	FillPrice   string `json:"fillPrice"`
	FillFee     string `json:"fillFee"`
	FillFeeCoin string `json:"fillFeeCoin"`
	TradeId     string `json:"tradeId"`
	FillTime    string `json:"fillTime"`
	TradeScope  string `json:"tradeScope"`
	// plan orders
	PlanType     string `json:"planType"`
	PlanStatus   string `json:"planStatus"`
	TriggerPrice string `json:"triggerPrice"`
	ExecutePrice string `json:"executePrice"`
}

// Fill describes /mix/order/fills (fillList) and /spot/trade/fills items.
type Fill struct {
	TradeId    string `json:"tradeId"`
	OrderId    string `json:"orderId"`
	Symbol     string `json:"symbol"`
	OrderType  string `json:"orderType"` // spot
	Side       string `json:"side"`
	TradeSide  string `json:"tradeSide"` // mix hedge mode: open/close
	PosMode    string `json:"posMode"`   // mix: one_way_mode/hedge_mode
	Price      string `json:"price"`     // mix
	PriceAvg   string `json:"priceAvg"`  // spot
	BaseVolume string `json:"baseVolume"`
	Size       string `json:"size"` // spot base amount
	TradeScope string `json:"tradeScope"`
	FeeDetail  any    `json:"feeDetail"` // mix: list, spot: object
	CTime      string `json:"cTime"`
}

// FundRate describes /mix/market/current-fund-rate and history-fund-rate items.
type FundRate struct {
	Symbol      string `json:"symbol"`
	FundingRate string `json:"fundingRate"`
	Interval    string `json:"fundingRateInterval"`
	NextUpdate  string `json:"nextUpdate"`
	FundingTime string `json:"fundingTime"`
	MinFundRate string `json:"minFundingRate"`
	MaxFundRate string `json:"maxFundingRate"`
}

// LeverTier describes /mix/market/query-position-lever item.
type LeverTier struct {
	Level          string `json:"level"`
	StartUnit      string `json:"startUnit"`
	EndUnit        string `json:"endUnit"`
	Leverage       string `json:"leverage"`
	KeepMarginRate string `json:"keepMarginRate"`
}

// Bill describes /mix/account/bill and /spot/account/bills items.
type Bill struct {
	BillId       string `json:"billId"`
	Symbol       string `json:"symbol"`
	Amount       string `json:"amount"`
	Fee          string `json:"fee"`
	BusinessType string `json:"businessType"`
	GroupType    string `json:"groupType"` // spot
	Coin         string `json:"coin"`
	CTime        string `json:"cTime"`
}

// OrderResult describes place/cancel/modify responses.
type OrderResult struct {
	OrderId   string `json:"orderId"`
	ClientOid string `json:"clientOid"`
	Success   string `json:"success"`
	Msg       string `json:"msg"`
}
