package saxo

import (
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type Saxo struct {
	*banexg.Exchange
	lock      sync.Mutex
	exchanges map[string]*ExchangeInfo // Saxo ExchangeId -> exchange, filled by FetchMarkets
	streams   map[string]*stream       // credential account name -> stream state
	tokenLock sync.Mutex               // serializes token refreshes
}

// ExchangeInfo is a Saxo exchange (ref/v1/exchanges).
type ExchangeInfo struct {
	ExchangeId  string `json:"ExchangeId"`
	Name        string `json:"Name"`
	CountryCode string `json:"CountryCode"`
	Currency    string `json:"Currency"`
	IsoMic      string `json:"IsoMic"`
	Mic         string `json:"Mic"`
	TimeZoneId  string `json:"TimeZoneId"`
}

type TickElement struct {
	HighPrice utils.Num `json:"HighPrice"`
	TickSize  utils.Num `json:"TickSize"`
}

// TickScheme gives the tick size per price band: the first element with price <= HighPrice applies,
// DefaultTickSize above the last band (converted by ticksOf to Market.Ticks).
type TickScheme struct {
	DefaultTickSize utils.Num     `json:"DefaultTickSize"`
	Elements        []TickElement `json:"Elements"`
}

// Details is the part of ref/v1/instruments/details this adapter reads.
type Details struct {
	AssetType    string `json:"AssetType"`
	Uic          int64  `json:"Uic"`
	Symbol       string `json:"Symbol"`
	Description  string `json:"Description"`
	CurrencyCode string `json:"CurrencyCode"`
	Exchange     struct {
		ExchangeId  string `json:"ExchangeId"`
		CountryCode string `json:"CountryCode"`
		TimeZoneId  string `json:"TimeZoneId"`
	} `json:"Exchange"`
	Format struct {
		Decimals      int `json:"Decimals"`
		OrderDecimals int `json:"OrderDecimals"`
	} `json:"Format"`
	AmountDecimals           int         `json:"AmountDecimals"`
	TickSize                 utils.Num   `json:"TickSize"`
	TickSizeScheme           *TickScheme `json:"TickSizeScheme"`
	MinimumTradeSize         utils.Num   `json:"MinimumTradeSize"`
	MinimumLotSize           utils.Num   `json:"MinimumLotSize"`
	LotSize                  utils.Num   `json:"LotSize"`
	FractionalMinimumLotSize utils.Num   `json:"FractionalMinimumLotSize"`
	LotSizeType              string      `json:"LotSizeType"`
	IncrementSize            utils.Num   `json:"IncrementSize"`
	IsTradable               *bool       `json:"IsTradable"`
	IsComplex                bool        `json:"IsComplex"`
	SupportedOrderTypes      []string    `json:"SupportedOrderTypes"`
	OrderSetting             *struct {
		MaxOrderSize  utils.Num `json:"MaxOrderSize"`
		MinOrderValue utils.Num `json:"MinOrderValue"`
	} `json:"OrderSetting"`
	MinimumOrderValue utils.Num `json:"MinimumOrderValue"`
}

type Quote struct {
	Ask              utils.Num `json:"Ask"`
	Bid              utils.Num `json:"Bid"`
	Mid              utils.Num `json:"Mid"`
	AskSize          utils.Num `json:"AskSize"`
	BidSize          utils.Num `json:"BidSize"`
	DelayedByMinutes int       `json:"DelayedByMinutes"`
	ErrorCode        string    `json:"ErrorCode"`
	PriceTypeAsk     string    `json:"PriceTypeAsk"`
	PriceTypeBid     string    `json:"PriceTypeBid"`
}

type MarketDepth struct {
	Ask     []utils.Num `json:"Ask"`
	AskSize []utils.Num `json:"AskSize"`
	Bid     []utils.Num `json:"Bid"`
	BidSize []utils.Num `json:"BidSize"`
}

// Price is an infoprices / prices item (REST or merged stream state).
type Price struct {
	AssetType   string `json:"AssetType"`
	Uic         int64  `json:"Uic"`
	LastUpdated string `json:"LastUpdated"`
	Quote       Quote  `json:"Quote"`
	PriceInfo   struct {
		High          utils.Num `json:"High"`
		Low           utils.Num `json:"Low"`
		NetChange     utils.Num `json:"NetChange"`
		PercentChange utils.Num `json:"PercentChange"`
	} `json:"PriceInfo"`
	PriceInfoDetails struct {
		AskSize    utils.Num `json:"AskSize"`
		BidSize    utils.Num `json:"BidSize"`
		LastClose  utils.Num `json:"LastClose"`
		LastTraded utils.Num `json:"LastTraded"`
		Open       utils.Num `json:"Open"`
		Volume     utils.Num `json:"Volume"`
	} `json:"PriceInfoDetails"`
	MarketDepth *MarketDepth `json:"MarketDepth"`
}

// ChartSample is a chart/v3 sample; forex samples carry bid/ask fields, others the plain ones.
type ChartSample struct {
	Time     string    `json:"Time"`
	Open     utils.Num `json:"Open"`
	High     utils.Num `json:"High"`
	Low      utils.Num `json:"Low"`
	Close    utils.Num `json:"Close"`
	Volume   utils.Num `json:"Volume"`
	OpenAsk  utils.Num `json:"OpenAsk"`
	OpenBid  utils.Num `json:"OpenBid"`
	HighAsk  utils.Num `json:"HighAsk"`
	HighBid  utils.Num `json:"HighBid"`
	LowAsk   utils.Num `json:"LowAsk"`
	LowBid   utils.Num `json:"LowBid"`
	CloseAsk utils.Num `json:"CloseAsk"`
	CloseBid utils.Num `json:"CloseBid"`
}

type Duration struct {
	DurationType       string `json:"DurationType"`
	ExpirationDateTime string `json:"ExpirationDateTime"`
}

// OrderRaw is an open order (port/v1/orders) or an order event / activity (ENS, cs/v1/audit/orderactivities).
type OrderRaw struct {
	OrderId           utils.Str `json:"OrderId"`
	AccountKey        string    `json:"AccountKey"`
	AssetType         string    `json:"AssetType"`
	Uic               int64     `json:"Uic"`
	BuySell           string    `json:"BuySell"`
	Amount            utils.Num `json:"Amount"`
	FilledAmount      utils.Num `json:"FilledAmount"`
	FillAmount        utils.Num `json:"FillAmount"`
	Price             utils.Num `json:"Price"`
	StopLimitPrice    utils.Num `json:"StopLimitPrice"`
	AveragePrice      utils.Num `json:"AveragePrice"`
	ExecutionPrice    utils.Num `json:"ExecutionPrice"`
	OpenOrderType     string    `json:"OpenOrderType"`
	OrderType         string    `json:"OrderType"`
	Status            string    `json:"Status"`
	SubStatus         string    `json:"SubStatus"`
	OrderTime         string    `json:"OrderTime"`
	ActivityTime      string    `json:"ActivityTime"`
	Duration          Duration  `json:"Duration"`
	ExternalReference string    `json:"ExternalReference"`
	SequenceId        utils.Str `json:"SequenceId"`
	ActivityType      string    `json:"ActivityType"`
	DisplayAndFormat  struct {
		Symbol string `json:"Symbol"`
	} `json:"DisplayAndFormat"`
}

type NetPosition struct {
	NetPositionId   string `json:"NetPositionId"`
	NetPositionBase struct {
		AccountId string    `json:"AccountId"`
		Amount    utils.Num `json:"Amount"`
		AssetType string    `json:"AssetType"`
		Uic       int64     `json:"Uic"`
	} `json:"NetPositionBase"`
	NetPositionView struct {
		AverageOpenPrice  utils.Num `json:"AverageOpenPrice"`
		CurrentPrice      utils.Num `json:"CurrentPrice"`
		Exposure          utils.Num `json:"Exposure"`
		ExposureCurrency  string    `json:"ExposureCurrency"`
		ProfitLossOnTrade utils.Num `json:"ProfitLossOnTrade"`
	} `json:"NetPositionView"`
}

type Balance struct {
	Currency                     string    `json:"Currency"`
	CashBalance                  utils.Num `json:"CashBalance"`
	CashAvailableForTrading      utils.Num `json:"CashAvailableForTrading"`
	CashBlocked                  utils.Num `json:"CashBlocked"`
	TotalValue                   utils.Num `json:"TotalValue"`
	MarginAvailableForTrading    utils.Num `json:"MarginAvailableForTrading"`
	MarginUsedByCurrentPositions utils.Num `json:"MarginUsedByCurrentPositions"`
	UnrealizedMarginProfitLoss   utils.Num `json:"UnrealizedMarginProfitLoss"`
	NonMarginPositionsValue      utils.Num `json:"NonMarginPositionsValue"`
}

type ClientInfo struct {
	ClientKey         string `json:"ClientKey"`
	DefaultAccountKey string `json:"DefaultAccountKey"`
	DefaultCurrency   string `json:"DefaultCurrency"`
}

type errorInfo struct {
	ErrorCode string `json:"ErrorCode"`
	Message   string `json:"Message"`
}
