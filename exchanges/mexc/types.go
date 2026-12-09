package mexc

import (
	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
)

type MEXC struct {
	*banexg.Exchange
	wsState
}

// SpotSymbol is an item of /api/v3/exchangeInfo symbols.
type SpotSymbol struct {
	Symbol               string    `json:"symbol"`
	Status               string    `json:"status"`
	BaseAsset            string    `json:"baseAsset"`
	QuoteAsset           string    `json:"quoteAsset"`
	BaseAssetPrecision   int       `json:"baseAssetPrecision"`
	QuoteAssetPrecision  int       `json:"quoteAssetPrecision"`
	BaseSizePrecision    utils.Num `json:"baseSizePrecision"`
	QuoteAmountPrecision utils.Num `json:"quoteAmountPrecision"`
	MaxQuoteAmount       utils.Num `json:"maxQuoteAmount"`
	MakerCommission      utils.Num `json:"makerCommission"`
	TakerCommission      utils.Num `json:"takerCommission"`
	IsSpotTradingAllowed bool      `json:"isSpotTradingAllowed"`
	FirstOpenTime        utils.Num `json:"firstOpenTime"`
}

// SpotTicker is an item of /api/v3/ticker/24hr.
type SpotTicker struct {
	Symbol             string    `json:"symbol"`
	PriceChange        utils.Num `json:"priceChange"`
	PriceChangePercent utils.Num `json:"priceChangePercent"` // ratio, 0.01 = 1%
	LastPrice          utils.Num `json:"lastPrice"`
	BidPrice           utils.Num `json:"bidPrice"`
	BidQty             utils.Num `json:"bidQty"`
	AskPrice           utils.Num `json:"askPrice"`
	AskQty             utils.Num `json:"askQty"`
	OpenPrice          utils.Num `json:"openPrice"`
	HighPrice          utils.Num `json:"highPrice"`
	LowPrice           utils.Num `json:"lowPrice"`
	Volume             utils.Num `json:"volume"`
	QuoteVolume        utils.Num `json:"quoteVolume"`
	CloseTime          utils.Num `json:"closeTime"`
}

type SpotBook struct {
	LastUpdateId utils.Num  `json:"lastUpdateId"`
	Bids         [][]string `json:"bids"`
	Asks         [][]string `json:"asks"`
	Timestamp    utils.Num  `json:"timestamp"`
}

// SpotOrder covers new/cancel/query/list order responses (fields differ per endpoint).
type SpotOrder struct {
	Symbol             string    `json:"symbol"`
	OrderId            utils.Str `json:"orderId"`
	ClientOrderId      utils.Str `json:"clientOrderId"`
	OrigClientOrderId  utils.Str `json:"origClientOrderId"`
	Price              utils.Num `json:"price"`
	OrigQty            utils.Num `json:"origQty"`
	Qty                utils.Num `json:"Qty"` // the order query response names the original quantity this way
	ExecutedQty        utils.Num `json:"executedQty"`
	CumulativeQuoteQty utils.Num `json:"cumulativeQuoteQty"`
	CummulativeQuote   utils.Num `json:"cummulativeQuoteQty"` // spelled this way by some responses
	OrigQuoteOrderQty  utils.Num `json:"origQuoteOrderQty"`
	Status             string    `json:"status"`
	TimeInForce        string    `json:"timeInForce"`
	Type               string    `json:"type"`
	Side               string    `json:"side"`
	Time               utils.Num `json:"time"`
	TransactTime       utils.Num `json:"transactTime"`
	UpdateTime         utils.Num `json:"updateTime"`
}

type SpotAccount struct {
	Balances []struct {
		Asset  string    `json:"asset"`
		Free   utils.Num `json:"free"`
		Locked utils.Num `json:"locked"`
	} `json:"balances"`
}

type SpotMyTrade struct {
	Symbol          string    `json:"symbol"`
	Id              utils.Str `json:"id"`
	OrderId         utils.Str `json:"orderId"`
	Price           utils.Num `json:"price"`
	Qty             utils.Num `json:"qty"`
	QuoteQty        utils.Num `json:"quoteQty"`
	Commission      utils.Num `json:"commission"`
	CommissionAsset string    `json:"commissionAsset"`
	Time            utils.Num `json:"time"`
	IsBuyer         bool      `json:"isBuyer"`
	IsMaker         bool      `json:"isMaker"`
	ClientOrderId   utils.Str `json:"clientOrderId"`
}

// Contract is an item of /api/v1/contract/detail.
type Contract struct {
	Symbol       string    `json:"symbol"`
	BaseCoin     string    `json:"baseCoin"`
	QuoteCoin    string    `json:"quoteCoin"`
	SettleCoin   string    `json:"settleCoin"`
	FutureType   int       `json:"futureType"` // 1 perpetual, 2 delivery
	ContractSize utils.Num `json:"contractSize"`
	MinLeverage  utils.Num `json:"minLeverage"`
	MaxLeverage  utils.Num `json:"maxLeverage"`
	PriceUnit    utils.Num `json:"priceUnit"`
	VolUnit      utils.Num `json:"volUnit"`
	MinVol       utils.Num `json:"minVol"`
	MaxVol       utils.Num `json:"maxVol"`
	LimitMaxVol  utils.Num `json:"limitMaxVol"`
	TakerFeeRate utils.Num `json:"takerFeeRate"`
	MakerFeeRate utils.Num `json:"makerFeeRate"`
	State        int       `json:"state"` // 0 enabled
	ApiAllowed   bool      `json:"apiAllowed"`
	CreateTime   utils.Num `json:"createTime"`
}

type FutTicker struct {
	Symbol       string    `json:"symbol"`
	LastPrice    utils.Num `json:"lastPrice"`
	Bid1         utils.Num `json:"bid1"`
	Ask1         utils.Num `json:"ask1"`
	Volume24     utils.Num `json:"volume24"`
	Amount24     utils.Num `json:"amount24"`
	Lower24Price utils.Num `json:"lower24Price"`
	High24Price  utils.Num `json:"high24Price"`
	RiseFallRate utils.Num `json:"riseFallRate"`
	RiseFallVal  utils.Num `json:"riseFallValue"`
	IndexPrice   utils.Num `json:"indexPrice"`
	FairPrice    utils.Num `json:"fairPrice"`
	Timestamp    utils.Num `json:"timestamp"`
}

type FutBook struct {
	Asks      [][]utils.Num `json:"asks"` // [price, contracts, orders]
	Bids      [][]utils.Num `json:"bids"`
	Version   utils.Num     `json:"version"`
	Timestamp utils.Num     `json:"timestamp"`
}

// FutKline is the column-wise kline response (time in seconds).
type FutKline struct {
	Time   []utils.Num `json:"time"`
	Open   []utils.Num `json:"open"`
	Close  []utils.Num `json:"close"`
	High   []utils.Num `json:"high"`
	Low    []utils.Num `json:"low"`
	Vol    []utils.Num `json:"vol"`
	Amount []utils.Num `json:"amount"`
}

type FutFunding struct {
	Symbol         string    `json:"symbol"`
	FundingRate    utils.Num `json:"fundingRate"`
	CollectCycle   utils.Num `json:"collectCycle"` // hours
	NextSettleTime utils.Num `json:"nextSettleTime"`
	IdxPrice       utils.Num `json:"idxPrice"`
	FairPrice      utils.Num `json:"fairPrice"`
	Timestamp      utils.Num `json:"timestamp"`
}

type FutFundingRec struct {
	Symbol      string    `json:"symbol"`
	FundingRate utils.Num `json:"fundingRate"`
	SettleTime  utils.Num `json:"settleTime"`
}

type FutAsset struct {
	Currency         string    `json:"currency"`
	PositionMargin   utils.Num `json:"positionMargin"`
	FrozenBalance    utils.Num `json:"frozenBalance"`
	AvailableBalance utils.Num `json:"availableBalance"`
	Equity           utils.Num `json:"equity"`
	Unrealized       utils.Num `json:"unrealized"`
}

type FutPosition struct {
	PositionId     utils.Str `json:"positionId"`
	Symbol         string    `json:"symbol"`
	HoldVol        utils.Num `json:"holdVol"`
	PositionType   int       `json:"positionType"` // 1 long, 2 short
	OpenType       int       `json:"openType"`     // 1 isolated, 2 cross
	HoldAvgPrice   utils.Num `json:"holdAvgPrice"`
	LiquidatePrice utils.Num `json:"liquidatePrice"`
	Im             utils.Num `json:"im"`
	Leverage       utils.Num `json:"leverage"`
	MarginRatio    utils.Num `json:"marginRatio"`
	UnRealizedPnl  utils.Num `json:"unRealizedPnl"`
	CreateTime     utils.Num `json:"createTime"`
	UpdateTime     utils.Num `json:"updateTime"`
	State          int       `json:"state"` // pushed positions only: 1 holding, 2 system holding, 3 closed
}

type FutOrder struct {
	OrderId      utils.Str `json:"orderId"`
	Symbol       string    `json:"symbol"`
	Price        utils.Num `json:"price"`
	Vol          utils.Num `json:"vol"`
	Leverage     utils.Num `json:"leverage"`
	Side         int       `json:"side"`      // 1 open long, 2 close short, 3 open short, 4 close long
	OrderType    int       `json:"orderType"` // 1 limit, 2 post only, 3 IOC, 4 FOK, 5 market
	DealAvgPrice utils.Num `json:"dealAvgPrice"`
	DealVol      utils.Num `json:"dealVol"`
	TakerFee     utils.Num `json:"takerFee"`
	MakerFee     utils.Num `json:"makerFee"`
	FeeCurrency  string    `json:"feeCurrency"`
	OpenType     int       `json:"openType"`
	State        int       `json:"state"` // 1 pending, 2 unfilled, 3 filled, 4 canceled, 5 invalid
	ExternalOid  utils.Str `json:"externalOid"`
	PositionMode int       `json:"positionMode"` // 1 hedge, 2 one-way
	CreateTime   utils.Num `json:"createTime"`
	UpdateTime   utils.Num `json:"updateTime"`
}

type FutDeal struct {
	Id          utils.Str `json:"id"`
	Symbol      string    `json:"symbol"`
	Side        int       `json:"side"`
	Vol         utils.Num `json:"vol"`
	Price       utils.Num `json:"price"`
	Fee         utils.Num `json:"fee"`
	FeeCurrency string    `json:"feeCurrency"`
	OrderId     utils.Str `json:"orderId"`
	Timestamp   utils.Num `json:"timestamp"`
	Taker       bool      `json:"taker"`
	IsTaker     bool      `json:"isTaker"` // the private push names it this way
}
