package kucoin

import (
	"encoding/json"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
)

type KuCoin struct {
	*banexg.Exchange
	// LeverageBrackets caches risk limit tiers by contract id (loaded lazily per symbol).
	banexg.LeverageTiers
}

// envelope is the body of every REST response: {"code":"200000","msg":..., "data":...}.
type envelope struct {
	Code string          `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type SpotSymbol struct {
	Symbol         string    `json:"symbol"`
	BaseCurrency   string    `json:"baseCurrency"`
	QuoteCurrency  string    `json:"quoteCurrency"`
	FeeCurrency    string    `json:"feeCurrency"`
	BaseMinSize    utils.Num `json:"baseMinSize"`
	BaseMaxSize    utils.Num `json:"baseMaxSize"`
	QuoteMinSize   utils.Num `json:"quoteMinSize"`
	QuoteMaxSize   utils.Num `json:"quoteMaxSize"`
	BaseIncrement  utils.Num `json:"baseIncrement"`
	QuoteIncrement utils.Num `json:"quoteIncrement"`
	PriceIncrement utils.Num `json:"priceIncrement"`
	MinFunds       utils.Num `json:"minFunds"`
	MakerFeeCoef   utils.Num `json:"makerFeeCoefficient"`
	TakerFeeCoef   utils.Num `json:"takerFeeCoefficient"`
	EnableTrading  bool      `json:"enableTrading"`
}

type SpotTickers struct {
	Time   utils.Num    `json:"time"`
	Ticker []SpotTicker `json:"ticker"`
}

type SpotTicker struct {
	Symbol       string    `json:"symbol"`
	Buy          utils.Num `json:"buy"`
	BestBidSize  utils.Num `json:"bestBidSize"`
	Sell         utils.Num `json:"sell"`
	BestAskSize  utils.Num `json:"bestAskSize"`
	ChangeRate   utils.Num `json:"changeRate"`
	ChangePrice  utils.Num `json:"changePrice"`
	High         utils.Num `json:"high"`
	Low          utils.Num `json:"low"`
	Vol          utils.Num `json:"vol"`
	VolValue     utils.Num `json:"volValue"`
	Last         utils.Num `json:"last"`
	AveragePrice utils.Num `json:"averagePrice"`
}

// Contract is an item of /api/v1/contracts/active. Sizes are in lots; Multiplier is base units per lot
// (for inverse contracts a lot is worth 1 USD and the multiplier is not a base amount).
type Contract struct {
	Symbol                  string    `json:"symbol"`
	Type                    string    `json:"type"`
	FirstOpenDate           utils.Num `json:"firstOpenDate"`
	BaseCurrency            string    `json:"baseCurrency"`
	QuoteCurrency           string    `json:"quoteCurrency"`
	SettleCurrency          string    `json:"settleCurrency"`
	MaxOrderQty             utils.Num `json:"maxOrderQty"`
	MaxPrice                utils.Num `json:"maxPrice"`
	LotSize                 utils.Num `json:"lotSize"`
	TickSize                utils.Num `json:"tickSize"`
	Multiplier              utils.Num `json:"multiplier"`
	MakerFeeRate            utils.Num `json:"makerFeeRate"`
	TakerFeeRate            utils.Num `json:"takerFeeRate"`
	IsInverse               bool      `json:"isInverse"`
	Status                  string    `json:"status"`
	FundingFeeRate          utils.Num `json:"fundingFeeRate"`
	PredictedFundingFeeRate utils.Num `json:"predictedFundingFeeRate"`
	FundingRateGranularity  utils.Num `json:"fundingRateGranularity"`
	NextFundingRateTime     utils.Num `json:"nextFundingRateTime"`
	MaxLeverage             utils.Num `json:"maxLeverage"`
	MarkPrice               utils.Num `json:"markPrice"`
	IndexPrice              utils.Num `json:"indexPrice"`
	LastTradePrice          utils.Num `json:"lastTradePrice"`
	TurnoverOf24h           utils.Num `json:"turnoverOf24h"`
	VolumeOf24h             utils.Num `json:"volumeOf24h"`
	HighPrice               utils.Num `json:"highPrice"`
	LowPrice                utils.Num `json:"lowPrice"`
	PriceChgPct             utils.Num `json:"priceChgPct"`
	PriceChg                utils.Num `json:"priceChg"`
	SupportCross            bool      `json:"supportCross"`
}

type FutTicker struct {
	Symbol       string    `json:"symbol"`
	BestBidPrice utils.Num `json:"bestBidPrice"`
	BestBidSize  utils.Num `json:"bestBidSize"`
	BestAskPrice utils.Num `json:"bestAskPrice"`
	BestAskSize  utils.Num `json:"bestAskSize"`
	Price        utils.Num `json:"price"`
	Ts           utils.Num `json:"ts"` // time of the quote, ns
}

// Book is a spot or futures order book; levels are [price, size] (size in lots for futures).
type Book struct {
	Time      utils.Num     `json:"time"`      // spot REST, ms
	Timestamp utils.Num     `json:"timestamp"` // ws, ms
	Ts        utils.Num     `json:"ts"`        // futures, ns
	Sequence  utils.Num     `json:"sequence"`
	Bids      [][]utils.Num `json:"bids"`
	Asks      [][]utils.Num `json:"asks"`
}

// Order covers spot HF orders and futures orders (REST single orders and list items).
type Order struct {
	Id            string    `json:"id"`
	Symbol        string    `json:"symbol"`
	Type          string    `json:"type"`
	Side          string    `json:"side"`
	Price         utils.Num `json:"price"`
	Size          utils.Num `json:"size"`
	Funds         utils.Num `json:"funds"`
	DealSize      utils.Num `json:"dealSize"`
	DealFunds     utils.Num `json:"dealFunds"`
	DealValue     utils.Num `json:"dealValue"`    // futures
	AvgDealPrice  utils.Num `json:"avgDealPrice"` // futures
	FilledSize    utils.Num `json:"filledSize"`   // futures
	Fee           utils.Num `json:"fee"`
	FeeCurrency   string    `json:"feeCurrency"`
	TimeInForce   string    `json:"timeInForce"`
	PostOnly      bool      `json:"postOnly"`
	ClientOid     string    `json:"clientOid"`
	CancelExist   bool      `json:"cancelExist"`
	Active        bool      `json:"active"`   // spot
	IsActive      bool      `json:"isActive"` // futures
	CreatedAt     utils.Num `json:"createdAt"`
	LastUpdatedAt utils.Num `json:"lastUpdatedAt"` // spot
	UpdatedAt     utils.Num `json:"updatedAt"`     // futures
	ReduceOnly    bool      `json:"reduceOnly"`
	Stop          string    `json:"stop"`
	StopPrice     utils.Num `json:"stopPrice"`
	StopTriggered bool      `json:"stopTriggered"`
	Status        string    `json:"status"` // futures: open/done
}

// Fill is a spot (hf/fills) or futures (fills) trade.
type Fill struct {
	Symbol      string      `json:"symbol"`
	TradeId     json.Number `json:"tradeId"` // spot ids are numbers, futures strings
	OrderId     string      `json:"orderId"`
	Side        string      `json:"side"`
	Liquidity   string      `json:"liquidity"`
	Price       utils.Num   `json:"price"`
	Size        utils.Num   `json:"size"`
	Fee         utils.Num   `json:"fee"`
	FeeCurrency string      `json:"feeCurrency"`
	Type        string      `json:"type"`      // spot order type
	OrderType   string      `json:"orderType"` // futures order type
	CreatedAt   utils.Num   `json:"createdAt"` // ms
	TradeTime   utils.Num   `json:"tradeTime"` // futures, ns
}

type SpotAccount struct {
	Currency  string    `json:"currency"`
	Type      string    `json:"type"`
	Balance   utils.Num `json:"balance"`
	Available utils.Num `json:"available"`
	Holds     utils.Num `json:"holds"`
}

type FutAccount struct {
	AccountEquity    utils.Num `json:"accountEquity"`
	UnrealisedPNL    utils.Num `json:"unrealisedPNL"`
	MarginBalance    utils.Num `json:"marginBalance"`
	PositionMargin   utils.Num `json:"positionMargin"`
	OrderMargin      utils.Num `json:"orderMargin"`
	FrozenFunds      utils.Num `json:"frozenFunds"`
	AvailableBalance utils.Num `json:"availableBalance"`
	Currency         string    `json:"currency"`
}

// FutPosition is a REST position or a position push; CurrentQty is signed lots (one-way mode).
type FutPosition struct {
	Id                string    `json:"id"`
	Symbol            string    `json:"symbol"`
	CrossMode         bool      `json:"crossMode"`
	CurrentQty        utils.Num `json:"currentQty"`
	CurrentTimestamp  utils.Num `json:"currentTimestamp"`
	IsOpen            bool      `json:"isOpen"`
	MarkPrice         utils.Num `json:"markPrice"`
	MarkValue         utils.Num `json:"markValue"`
	PosCost           utils.Num `json:"posCost"`
	PosInit           utils.Num `json:"posInit"`
	PosMargin         utils.Num `json:"posMargin"`
	PosMaint          utils.Num `json:"posMaint"`
	UnrealisedPnl     utils.Num `json:"unrealisedPnl"`
	UnrealisedPnlPcnt utils.Num `json:"unrealisedPnlPcnt"`
	AvgEntryPrice     utils.Num `json:"avgEntryPrice"`
	LiquidationPrice  utils.Num `json:"liquidationPrice"`
	SettleCurrency    string    `json:"settleCurrency"`
	MarginMode        string    `json:"marginMode"`
	Leverage          utils.Num `json:"leverage"`
	RealLeverage      utils.Num `json:"realLeverage"`
	MaintMarginReq    utils.Num `json:"maintMarginReq"`
}

type RiskLevel struct {
	Level          utils.Num `json:"level"`
	MaxRiskLimit   utils.Num `json:"maxRiskLimit"`
	MinRiskLimit   utils.Num `json:"minRiskLimit"`
	MaxLeverage    utils.Num `json:"maxLeverage"`
	InitialMargin  utils.Num `json:"initialMargin"`
	MaintainMargin utils.Num `json:"maintainMargin"`
}

type FundingCur struct {
	Symbol         string    `json:"symbol"`
	Granularity    utils.Num `json:"granularity"`
	TimePoint      utils.Num `json:"timePoint"`
	Value          utils.Num `json:"value"`
	PredictedValue utils.Num `json:"predictedValue"`
	FundingTime    utils.Num `json:"fundingTime"`
}

type FundingHist struct {
	Symbol      string    `json:"symbol"`
	FundingRate utils.Num `json:"fundingRate"`
	Timepoint   utils.Num `json:"timepoint"`
}

type Bullet struct {
	Token           string `json:"token"`
	InstanceServers []struct {
		Endpoint     string    `json:"endpoint"`
		PingInterval utils.Num `json:"pingInterval"`
		PingTimeout  utils.Num `json:"pingTimeout"`
	} `json:"instanceServers"`
}
