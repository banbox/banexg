package ctrader

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
)

// Enum decodes a protobuf enum that the JSON proxy sends as a number (or, defensively, as its name).
type Enum int

func (v *Enum) UnmarshalJSON(b []byte) error {
	s := string(bytes.Trim(bytes.TrimSpace(b), `"`))
	if s == "" || s == "null" {
		*v = 0
		return nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		*v = Enum(n)
		return nil
	}
	if n, ok := enumNames[s]; ok {
		*v = Enum(n)
		return nil
	}
	return fmt.Errorf("ctrader: unknown enum value %q", s)
}

// Frame is the JSON envelope (ProtoMessage) of every message in both directions.
type Frame struct {
	PayloadType int             `json:"payloadType"`
	ClientMsgID string          `json:"clientMsgId,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

type outFrame struct {
	ClientMsgID string      `json:"clientMsgId,omitempty"`
	PayloadType int         `json:"payloadType"`
	Payload     interface{} `json:"payload"`
}

// ErrorRes is ProtoOAErrorRes / ProtoErrorRes.
type ErrorRes struct {
	ErrorCode   string `json:"errorCode"`
	Description string `json:"description"`
	RetryAfter  int64  `json:"retryAfter"`
}

type Asset struct {
	AssetID int64  `json:"assetId"`
	Name    string `json:"name"`
}

type AssetClass struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Category struct {
	ID           int64  `json:"id"`
	AssetClassID int64  `json:"assetClassId"`
	Name         string `json:"name"`
}

// LightSymbol is the entry of ProtoOASymbolsListRes.
type LightSymbol struct {
	SymbolID         int64  `json:"symbolId"`
	SymbolName       string `json:"symbolName"`
	Enabled          *bool  `json:"enabled"`
	BaseAssetID      int64  `json:"baseAssetId"`
	QuoteAssetID     int64  `json:"quoteAssetId"`
	SymbolCategoryID int64  `json:"symbolCategoryId"`
	Description      string `json:"description"`
}

type Interval struct {
	StartSecond int64 `json:"startSecond"`
	EndSecond   int64 `json:"endSecond"`
}

type Holiday struct {
	Name        string `json:"name"`
	HolidayDate int64  `json:"holidayDate"` // days since 1970-01-01
	IsRecurring bool   `json:"isRecurring"`
	StartSecond int64  `json:"startSecond"` // both 0: the whole day is closed
	EndSecond   int64  `json:"endSecond"`
	TimeZone    string `json:"scheduleTimeZone"`
}

// Symbol is ProtoOASymbol (full trading rules).
type Symbol struct {
	SymbolID            int64      `json:"symbolId"`
	Digits              int        `json:"digits"`
	PipPosition         int        `json:"pipPosition"`
	SwapRollover3Days   Enum       `json:"swapRollover3Days"`
	SwapLong            float64    `json:"swapLong"`
	SwapShort           float64    `json:"swapShort"`
	MaxVolume           int64      `json:"maxVolume"`
	MinVolume           int64      `json:"minVolume"`
	StepVolume          int64      `json:"stepVolume"`
	Schedule            []Interval `json:"schedule"`
	ScheduleTimeZone    string     `json:"scheduleTimeZone"`
	TradingMode         Enum       `json:"tradingMode"`
	SwapCalculationType Enum       `json:"swapCalculationType"`
	LotSize             int64      `json:"lotSize"`
	Holiday             []Holiday  `json:"holiday"`
	LeverageID          int64      `json:"leverageId"`
	SwapPeriod          int        `json:"swapPeriod"`
	EnableShortSelling  *bool      `json:"enableShortSelling"` // ProtoOASymbol.enableShortSelling, nil when absent
	// Trading commission of the symbol (ProtoOASymbol): the rate is scaled by 10^8, for ctPercentOfValue by 10^5.
	CommissionType     Enum   `json:"commissionType"`               // ct*, absent = ctUSDPerMillion (the protocol default)
	CommissionRate     *int64 `json:"preciseTradingCommissionRate"` // nil when absent
	MinCommission      int64  `json:"preciseMinCommission"`         // per trade, scaled by 10^8
	MinCommissionType  Enum   `json:"minCommissionType"`            // 1 (default) minCommissionAsset, 2 the quote currency
	MinCommissionAsset string `json:"minCommissionAsset"`           // default USD
}

type TradeData struct {
	SymbolID      int64  `json:"symbolId"`
	Volume        int64  `json:"volume"`
	TradeSide     Enum   `json:"tradeSide"`
	OpenTimestamp int64  `json:"openTimestamp"`
	Label         string `json:"label"`
	Comment       string `json:"comment"`
}

type Order struct {
	OrderID             int64     `json:"orderId"`
	TradeData           TradeData `json:"tradeData"`
	OrderType           Enum      `json:"orderType"`
	OrderStatus         Enum      `json:"orderStatus"`
	ExpirationTimestamp int64     `json:"expirationTimestamp"`
	ExecutionPrice      float64   `json:"executionPrice"`
	ExecutedVolume      int64     `json:"executedVolume"`
	UtcLastUpdate       int64     `json:"utcLastUpdateTimestamp"`
	ClosingOrder        bool      `json:"closingOrder"`
	LimitPrice          float64   `json:"limitPrice"`
	StopPrice           float64   `json:"stopPrice"`
	StopLoss            float64   `json:"stopLoss"`
	TakeProfit          float64   `json:"takeProfit"`
	ClientOrderID       string    `json:"clientOrderId"`
	TimeInForce         Enum      `json:"timeInForce"`
	PositionID          int64     `json:"positionId"`
	TrailingStopLoss    bool      `json:"trailingStopLoss"`
}

type Position struct {
	PositionID     int64     `json:"positionId"`
	TradeData      TradeData `json:"tradeData"`
	PositionStatus Enum      `json:"positionStatus"`
	Swap           int64     `json:"swap"`
	Price          float64   `json:"price"`
	StopLoss       float64   `json:"stopLoss"`
	TakeProfit     float64   `json:"takeProfit"`
	UtcLastUpdate  int64     `json:"utcLastUpdateTimestamp"`
	Commission     int64     `json:"commission"`
	UsedMargin     int64     `json:"usedMargin"`
	MoneyDigits    int       `json:"moneyDigits"`
	Trailing       bool      `json:"trailingStopLoss"`
}

type ClosePositionDetail struct {
	EntryPrice   float64 `json:"entryPrice"`
	GrossProfit  int64   `json:"grossProfit"`
	Swap         int64   `json:"swap"`
	Commission   int64   `json:"commission"`
	ClosedVolume int64   `json:"closedVolume"`
	MoneyDigits  int     `json:"moneyDigits"`
}

type Deal struct {
	DealID             int64                `json:"dealId"`
	OrderID            int64                `json:"orderId"`
	PositionID         int64                `json:"positionId"`
	Volume             int64                `json:"volume"`
	FilledVolume       int64                `json:"filledVolume"`
	SymbolID           int64                `json:"symbolId"`
	ExecutionTimestamp int64                `json:"executionTimestamp"`
	ExecutionPrice     float64              `json:"executionPrice"`
	TradeSide          Enum                 `json:"tradeSide"`
	DealStatus         Enum                 `json:"dealStatus"`
	Commission         int64                `json:"commission"`
	ClosePosition      *ClosePositionDetail `json:"closePositionDetail"`
	MoneyDigits        int                  `json:"moneyDigits"`
}

type Trader struct {
	Balance         int64 `json:"balance"`
	DepositAssetID  int64 `json:"depositAssetId"`
	LeverageInCents int64 `json:"leverageInCents"`
	AccountType     Enum  `json:"accountType"`
	MoneyDigits     int   `json:"moneyDigits"`
}

type ExecEvent struct {
	ExecutionType Enum      `json:"executionType"`
	Position      *Position `json:"position"`
	Order         *Order    `json:"order"`
	Deal          *Deal     `json:"deal"`
	ErrorCode     string    `json:"errorCode"`
	IsServerEvent bool      `json:"isServerEvent"`
}

type Trendbar struct {
	Volume       int64 `json:"volume"`
	Period       Enum  `json:"period"`
	Low          int64 `json:"low"`
	DeltaOpen    int64 `json:"deltaOpen"`
	DeltaClose   int64 `json:"deltaClose"`
	DeltaHigh    int64 `json:"deltaHigh"`
	UtcTimestamp int64 `json:"utcTimestampInMinutes"`
}

type SpotEvent struct {
	SymbolID     int64      `json:"symbolId"`
	Bid          int64      `json:"bid"`
	Ask          int64      `json:"ask"`
	Trendbar     []Trendbar `json:"trendbar"`
	SessionClose int64      `json:"sessionClose"`
	Timestamp    int64      `json:"timestamp"`
}

type DepthQuote struct {
	ID   int64 `json:"id"`
	Size int64 `json:"size"` // cents
	Bid  int64 `json:"bid"`
	Ask  int64 `json:"ask"`
}

type DepthEvent struct {
	SymbolID      int64        `json:"symbolId"`
	NewQuotes     []DepthQuote `json:"newQuotes"`
	DeletedQuotes []int64      `json:"deletedQuotes"`
}
