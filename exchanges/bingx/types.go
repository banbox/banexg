package bingx

import (
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type BingX struct {
	*banexg.Exchange
	lockAcc sync.Mutex
	hedged  map[string]bool // credential account -> hedge (dual side) position mode, cached
	lkeys   map[string]*listenKey
	fills   banexg.FillTracker
	balMap  map[string]*banexg.Balances // swap balance state by account, merged from ACCOUNT_UPDATE pushes
}

// spotSymbol is an item of GET /openApi/spot/v1/common/symbols (data.symbols).
type spotSymbol struct {
	Symbol      string    `json:"symbol"`
	Status      int       `json:"status"` // 1 online
	TickSize    utils.Num `json:"tickSize"`
	StepSize    utils.Num `json:"stepSize"`
	ApiBuy      *bool     `json:"apiStateBuy"` // nil when the exchange omits it
	ApiSell     *bool     `json:"apiStateSell"`
	MinNotional utils.Num `json:"minNotional"`
	MaxNotional utils.Num `json:"maxNotional"`
	TimeOnline  int64     `json:"timeOnline"`
}

// contract is an item of GET /openApi/swap/v2/quote/contracts.
type contract struct {
	Symbol     string    `json:"symbol"`
	Asset      string    `json:"asset"`
	Currency   string    `json:"currency"`
	PricePrec  int       `json:"pricePrecision"`
	QtyPrec    int       `json:"quantityPrecision"`
	MakerFee   utils.Num `json:"makerFeeRate"`
	TakerFee   utils.Num `json:"takerFeeRate"`
	MinQty     utils.Num `json:"tradeMinQuantity"`
	MinUSDT    utils.Num `json:"tradeMinUSDT"`
	Status     int       `json:"status"` // 1 online
	LaunchTime int64     `json:"launchTime"`
	ContractId string    `json:"contractId"`
}

// ticker covers the spot v2 and swap v2 24h statistics.
type ticker struct {
	Symbol    string    `json:"symbol"`
	Open      utils.Num `json:"openPrice"`
	High      utils.Num `json:"highPrice"`
	Low       utils.Num `json:"lowPrice"`
	Last      utils.Num `json:"lastPrice"`
	Change    utils.Num `json:"priceChange"`
	Volume    utils.Num `json:"volume"`
	QuoteVol  utils.Num `json:"quoteVolume"`
	CloseTime int64     `json:"closeTime"`
	BidPrice  utils.Num `json:"bidPrice"`
	BidQty    utils.Num `json:"bidQty"`
	AskPrice  utils.Num `json:"askPrice"`
	AskQty    utils.Num `json:"askQty"`
}

// swapKline is an item of GET /openApi/swap/v3/quote/klines.
type swapKline struct {
	Open   utils.Num `json:"open"`
	High   utils.Num `json:"high"`
	Low    utils.Num `json:"low"`
	Close  utils.Num `json:"close"`
	Volume utils.Num `json:"volume"`
	Time   int64     `json:"time"`
	// mark price klines name the open time differently
	OpenTime int64 `json:"openTime"`
}

// depth is the data of the spot v1 / swap v2 order book endpoints.
type depth struct {
	Bids [][2]utils.Num `json:"bids"`
	Asks [][2]utils.Num `json:"asks"`
	Ts   int64          `json:"ts"`
	T    int64          `json:"T"`
}

type premium struct {
	Symbol      string    `json:"symbol"`
	MarkPrice   utils.Num `json:"markPrice"`
	IndexPrice  utils.Num `json:"indexPrice"`
	FundingRate utils.Num `json:"lastFundingRate"`
	NextTime    int64     `json:"nextFundingTime"`
	UpdateTime  int64     `json:"updateTime"`
}

type fundingItem struct {
	Symbol string    `json:"symbol"`
	Rate   utils.Num `json:"fundingRate"`
	Time   int64     `json:"fundingTime"`
}

type spotBalance struct {
	Balances []struct {
		Asset  string    `json:"asset"`
		Free   utils.Num `json:"free"`
		Locked utils.Num `json:"locked"`
	} `json:"balances"`
}

// swapBalance is an item of GET /openApi/swap/v3/user/balance.
type swapBalance struct {
	Asset      string    `json:"asset"`
	Balance    utils.Num `json:"balance"`
	Equity     utils.Num `json:"equity"`
	Unrealized utils.Num `json:"unrealizedProfit"`
	Available  utils.Num `json:"availableMargin"`
	Used       utils.Num `json:"usedMargin"`
	Frozen     utils.Num `json:"freezedMargin"`
}

// position is an item of GET /openApi/swap/v2/user/positions.
type position struct {
	Id         utils.Str `json:"positionId"`
	Symbol     string    `json:"symbol"`
	Currency   string    `json:"currency"`
	Amt        utils.Num `json:"positionAmt"`
	Side       string    `json:"positionSide"`
	Isolated   bool      `json:"isolated"`
	AvgPrice   utils.Num `json:"avgPrice"`
	PosValue   utils.Num `json:"positionValue"`
	InitMargin utils.Num `json:"initialMargin"`
	Margin     utils.Num `json:"margin"`
	Leverage   utils.Num `json:"leverage"`
	Unrealized utils.Num `json:"unrealizedProfit"`
	LiqPrice   utils.Num `json:"liquidationPrice"`
	MarkPrice  utils.Num `json:"markPrice"`
	PnlRatio   utils.Num `json:"pnlRatio"`
	RiskRate   utils.Num `json:"riskRate"`
	Updated    int64     `json:"updateTime"`
}

// order covers spot and swap order records; json field matching is case-insensitive so
// clientOrderID/clientOrderId and StopPrice/stopPrice share one field.
type order struct {
	Symbol      string    `json:"symbol"`
	OrderId     utils.Str `json:"orderId"`
	ClientId    string    `json:"clientOrderId"`
	Side        string    `json:"side"`
	PosSide     string    `json:"positionSide"`
	Type        string    `json:"type"`
	Status      string    `json:"status"`
	Price       utils.Num `json:"price"`
	StopPrice   utils.Num `json:"stopPrice"`
	OrigQty     utils.Num `json:"origQty"`
	ExecQty     utils.Num `json:"executedQty"`
	AvgPrice    utils.Num `json:"avgPrice"`
	CumQuote    utils.Num `json:"cumQuote"`            // swap
	CumQuoteQty utils.Num `json:"cummulativeQuoteQty"` // spot
	OrigQuote   utils.Num `json:"origQuoteOrderQty"`
	Commission  utils.Num `json:"commission"` // swap
	Fee         utils.Num `json:"fee"`        // spot
	FeeAsset    string    `json:"feeAsset"`
	Time        int64     `json:"time"`
	TransactT   int64     `json:"transactTime"`
	UpdateTime  int64     `json:"updateTime"`
	ReduceOnly  utils.Str `json:"reduceOnly"`
	PostOnly    bool      `json:"postOnly"`
}

type spotFill struct {
	Symbol   string    `json:"symbol"`
	Id       utils.Str `json:"id"`
	OrderId  utils.Str `json:"orderId"`
	Price    utils.Num `json:"price"`
	Qty      utils.Num `json:"qty"`
	QuoteQty utils.Num `json:"quoteQty"`
	Fee      utils.Num `json:"commission"`
	FeeAsset string    `json:"commissionAsset"`
	Time     int64     `json:"time"`
	IsBuyer  bool      `json:"isBuyer"`
	IsMaker  bool      `json:"isMaker"`
}

type swapFill struct {
	Symbol   string    `json:"symbol"`
	Qty      utils.Num `json:"qty"`
	QuoteQty utils.Num `json:"quoteQty"`
	Role     string    `json:"role"`
	Fee      utils.Num `json:"commission"`
	FeeAsset string    `json:"commissionAsset"`
	Price    utils.Num `json:"price"`
	OrderId  utils.Str `json:"orderId"`
	TradeId  utils.Str `json:"tradeId"`
	Filled   string    `json:"filledTime"`
	ClientId string    `json:"clientOrderID"`
	Side     string    `json:"side"`
	PosSide  string    `json:"positionSide"`
}
