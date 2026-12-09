package edgex

import (
	"encoding/json"

	"github.com/banbox/banexg/utils"
)

// edgeX wire types: every number is a decimal string and every id an int64 string; utils.Num/Str accept both.

type Coin struct {
	CoinID            string    `json:"coinId"`
	CoinName          string    `json:"coinName"`
	StepSize          utils.Num `json:"stepSize"`
	Resolution        string    `json:"resolution"`
	StarkExResolution string    `json:"starkExResolution"` // legacy field name of Resolution
}

type Contract struct {
	ContractID          string    `json:"contractId"`
	ContractName        string    `json:"contractName"`
	BaseCoinID          string    `json:"baseCoinId"`
	QuoteCoinID         string    `json:"quoteCoinId"`
	TickSize            utils.Num `json:"tickSize"`
	StepSize            utils.Num `json:"stepSize"`
	MinOrderSize        utils.Num `json:"minOrderSize"`
	MaxOrderSize        utils.Num `json:"maxOrderSize"`
	MaxPositionSize     utils.Num `json:"maxPositionSize"`
	DefaultTakerFeeRate string    `json:"defaultTakerFeeRate"`
	DefaultMakerFeeRate string    `json:"defaultMakerFeeRate"`
	DisplayMaxLeverage  utils.Num `json:"displayMaxLeverage"`
	FundingIntervalMin  utils.Num `json:"fundingRateIntervalMin"`
	Resolution          string    `json:"resolution"`
	StarkExResolution   string    `json:"starkExResolution"`
	EnableTrade         bool      `json:"enableTrade"`
	IsStock             bool      `json:"isStock"`
	IsFx                bool      `json:"isFx"`
}

type Global struct {
	ChainID         string `json:"chainId"`
	NativeChainID   string `json:"nativeChainId"`
	ContractAddress string `json:"contractAddress"`
}

type Meta struct {
	Global       Global      `json:"global"`
	CoinList     []*Coin     `json:"coinList"`
	ContractList []*Contract `json:"contractList"`
}

type Ticker struct {
	ContractID      string    `json:"contractId"`
	LastPrice       utils.Num `json:"lastPrice"`
	Open            utils.Num `json:"open"`
	High            utils.Num `json:"high"`
	Low             utils.Num `json:"low"`
	Size            utils.Num `json:"size"`
	Value           utils.Num `json:"value"`
	PriceChange     utils.Num `json:"priceChange"`
	PriceChangePct  utils.Num `json:"priceChangePercent"` // a fraction
	MarkPrice       utils.Num `json:"markPrice"`
	IndexPrice      utils.Num `json:"indexPrice"`
	OraclePrice     utils.Num `json:"oraclePrice"`
	OpenInterest    utils.Num `json:"openInterest"`
	FundingRate     utils.Num `json:"fundingRate"`
	FundingTime     utils.Str `json:"fundingTime"`
	NextFundingTime utils.Str `json:"nextFundingTime"`
	EndTime         utils.Str `json:"endTime"`
}

type BookLevel struct {
	Price utils.Num `json:"price"`
	Size  utils.Num `json:"size"`
}

type Depth struct {
	ContractID   string      `json:"contractId"`
	Level        int         `json:"level"`
	DepthType    string      `json:"depthType"`
	StartVersion utils.Str   `json:"startVersion"`
	EndVersion   utils.Str   `json:"endVersion"`
	Asks         []BookLevel `json:"asks"`
	Bids         []BookLevel `json:"bids"`
}

type Kline struct {
	ContractID string    `json:"contractId"`
	KlineTime  utils.Str `json:"klineTime"`
	Open       utils.Num `json:"open"`
	High       utils.Num `json:"high"`
	Low        utils.Num `json:"low"`
	Close      utils.Num `json:"close"`
	Size       utils.Num `json:"size"`
	Value      utils.Num `json:"value"`
	Trades     utils.Num `json:"trades"`
}

type FundingItem struct {
	ContractID   string    `json:"contractId"`
	FundingTime  utils.Str `json:"fundingTime"`
	FundingRate  utils.Num `json:"fundingRate"`
	IsSettlement bool      `json:"isSettlement"`
	OraclePrice  utils.Num `json:"oraclePrice"`
	IndexPrice   utils.Num `json:"indexPrice"`
	MarkPrice    utils.Num `json:"markPrice"`
	IntervalMin  utils.Num `json:"fundingRateIntervalMin"`
}

type WsTrade struct {
	ContractID   string    `json:"contractId"`
	Price        utils.Num `json:"price"`
	Size         utils.Num `json:"size"`
	Time         utils.Str `json:"time"`
	IsBuyerMaker bool      `json:"isBuyerMaker"`
	TicketID     string    `json:"ticketId"`
}

// Order is the order record of REST and of the private stream. Fills are reported as cumFill* (settled) on
// REST and cumMatch* (matched) on the stream.
type Order struct {
	ID            string    `json:"id"`
	ContractID    string    `json:"contractId"`
	Side          string    `json:"side"`
	Price         utils.Num `json:"price"`
	Size          utils.Num `json:"size"`
	ClientOrderID string    `json:"clientOrderId"`
	Type          string    `json:"type"`
	TimeInForce   string    `json:"timeInForce"`
	ReduceOnly    bool      `json:"reduceOnly"`
	TriggerPrice  utils.Num `json:"triggerPrice"`
	Status        string    `json:"status"`
	CancelReason  string    `json:"cancelReason"`
	CumFillSize   utils.Num `json:"cumFillSize"`
	CumFillValue  utils.Num `json:"cumFillValue"`
	CumFillFee    utils.Num `json:"cumFillFee"`
	CumMatchSize  utils.Num `json:"cumMatchSize"`
	CumMatchValue utils.Num `json:"cumMatchValue"`
	CumMatchFee   utils.Num `json:"cumMatchFee"`
	CreatedTime   utils.Str `json:"createdTime"`
	UpdatedTime   utils.Str `json:"updatedTime"`
}

type Fill struct {
	ID          string    `json:"id"`
	OrderID     string    `json:"orderId"`
	ContractID  string    `json:"contractId"`
	OrderSide   string    `json:"orderSide"`
	FillSize    utils.Num `json:"fillSize"`
	FillValue   utils.Num `json:"fillValue"`
	FillFee     utils.Num `json:"fillFee"`
	FillPrice   utils.Num `json:"fillPrice"`
	RealizePnl  utils.Num `json:"realizePnl"`
	Direction   string    `json:"direction"` // MAKER / TAKER
	MatchTime   utils.Str `json:"matchTime"`
	CreatedTime utils.Str `json:"createdTime"`
}

type Collateral struct {
	CoinID string    `json:"coinId"`
	Amount utils.Num `json:"amount"`
}

type CollateralAsset struct {
	CoinID            string    `json:"coinId"`
	TotalEquity       utils.Num `json:"totalEquity"`
	AvailableAmount   utils.Num `json:"availableAmount"`
	OrderFrozenAmount utils.Num `json:"orderFrozenAmount"`
	InitialMargin     utils.Num `json:"initialMarginRequirement"`
}

// Position is a positionList entry: openSize is signed (negative = short).
type Position struct {
	ContractID  string    `json:"contractId"`
	OpenSize    utils.Num `json:"openSize"`
	OpenValue   utils.Num `json:"openValue"`
	UpdatedTime utils.Str `json:"updatedTime"`
}

type PositionAsset struct {
	ContractID    string    `json:"contractId"`
	PositionValue utils.Num `json:"positionValue"`
	MaxLeverage   utils.Num `json:"maxLeverage"`
	InitialMargin utils.Num `json:"initialMarginRequirement"`
	AvgEntryPrice utils.Num `json:"avgEntryPrice"`
	LiquidatePx   utils.Num `json:"liquidatePrice"`
	UnrealizePnl  utils.Num `json:"unrealizePnl"`
}

type AccountAsset struct {
	CollateralList           []*Collateral      `json:"collateralList"`
	PositionList             []*Position        `json:"positionList"`
	PositionAssetList        []*PositionAsset   `json:"positionAssetList"`
	CollateralAssetModelList []*CollateralAsset `json:"collateralAssetModelList"`
}

// page is the paging envelope of list endpoints.
type page struct {
	DataList json.RawMessage `json:"dataList"`
	Next     string          `json:"nextPageOffsetData"`
}
