package extended

import (
	"encoding/json"
	"fmt"

	"github.com/banbox/banexg/utils"
)

// Extended wire types. Prices and sizes are decimal strings, times are unix milliseconds.

type envelope struct {
	Status     string          `json:"status"`
	Data       json.RawMessage `json:"data"`
	Error      *apiError       `json:"error"`
	Pagination *struct {
		Cursor utils.Str `json:"cursor"`
		Count  int       `json:"count"`
	} `json:"pagination"`
}

type apiError struct {
	Code    utils.Str `json:"code"`
	Message string    `json:"message"`
	Debug   string    `json:"debugInfo"`
}

type l2Config struct {
	CollateralID         string `json:"collateralId"`
	SyntheticID          string `json:"syntheticId"`
	SyntheticResolution  int64  `json:"syntheticResolution"`
	CollateralResolution int64  `json:"collateralResolution"`
}

type marketStats struct {
	DailyVolume        utils.Num `json:"dailyVolume"` // collateral (USD) volume
	DailyVolumeBase    utils.Num `json:"dailyVolumeBase"`
	DailyPriceChange   utils.Num `json:"dailyPriceChange"`
	DailyPriceChangePc utils.Num `json:"dailyPriceChangePercentage"` // fraction
	DailyLow           utils.Num `json:"dailyLow"`
	DailyHigh          utils.Num `json:"dailyHigh"`
	LastPrice          utils.Num `json:"lastPrice"`
	AskPrice           utils.Num `json:"askPrice"`
	BidPrice           utils.Num `json:"bidPrice"`
	MarkPrice          utils.Num `json:"markPrice"`
	IndexPrice         utils.Num `json:"indexPrice"`
	FundingRate        utils.Num `json:"fundingRate"`
	NextFundingRate    int64     `json:"nextFundingRate"` // time of the next funding payment
	OpenInterestBase   utils.Num `json:"openInterestBase"`
}

type tradingConfig struct {
	MinOrderSize       utils.Num `json:"minOrderSize"`
	MinOrderSizeChange utils.Num `json:"minOrderSizeChange"`
	MinPriceChange     utils.Num `json:"minPriceChange"`
	MaxMarketOrderVal  utils.Num `json:"maxMarketOrderValue"`
	MaxLimitOrderVal   utils.Num `json:"maxLimitOrderValue"`
	MaxLeverage        utils.Num `json:"maxLeverage"`
}

type Market struct {
	Name         string        `json:"name"`
	Type         string        `json:"type"` // PERPETUAL or SPOT
	Category     string        `json:"category"`
	AssetName    string        `json:"assetName"`
	CollateralAs string        `json:"collateralAssetName"`
	Active       bool          `json:"active"`
	IsRfq        bool          `json:"isRfq"`
	Status       string        `json:"status"`
	CreatedAt    int64         `json:"createdAt"`
	Stats        marketStats   `json:"marketStats"`
	Trading      tradingConfig `json:"tradingConfig"`
	L2           l2Config      `json:"l2Config"`
}

type bookLevel struct {
	Qty   utils.Num `json:"qty"`
	Price utils.Num `json:"price"`
}

type Book struct {
	Market string      `json:"market"`
	Bid    []bookLevel `json:"bid"`
	Ask    []bookLevel `json:"ask"`
}

// The public data messages use single letter keys that differ only by case (T/t, S/s, P/p ...). encoding/json
// matches member names case insensitively, so a key that is not a field would overwrite its upper or lower case
// sibling. These types are therefore decoded by exact key (see decodeExact).

// Trade is a public trade; Side is the taker side.
type Trade struct {
	ID     utils.Str // i
	Market string    // m
	Side   string    // S
	Type   string    // tT
	Time   int64     // T
	Price  utils.Num // p
	Qty    utils.Num // q
}

func (t *Trade) UnmarshalJSON(b []byte) error {
	return decodeExact(b, map[string]interface{}{"i": &t.ID, "m": &t.Market, "S": &t.Side, "tT": &t.Type, "T": &t.Time, "p": &t.Price, "q": &t.Qty})
}

type Candle struct {
	Open, Low, High, Close, Volume utils.Num // o l h c v
	Time                           int64     // T
}

func (c *Candle) UnmarshalJSON(b []byte) error {
	return decodeExact(b, map[string]interface{}{"o": &c.Open, "l": &c.Low, "h": &c.High, "c": &c.Close, "v": &c.Volume, "T": &c.Time})
}

type FundingRow struct {
	Market string    // m
	Rate   utils.Num // f
	Time   int64     // T
}

func (f *FundingRow) UnmarshalJSON(b []byte) error {
	return decodeExact(b, map[string]interface{}{"m": &f.Market, "f": &f.Rate, "T": &f.Time})
}

// decodeExact decodes the members of a JSON object whose keys equal (case sensitively) the keys of dst.
func decodeExact(b []byte, dst map[string]interface{}) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	for k, p := range dst {
		if v, ok := raw[k]; ok {
			if err := json.Unmarshal(v, p); err != nil {
				return fmt.Errorf("member %q: %w", k, err)
			}
		}
	}
	return nil
}

type AccountInfo struct {
	Status    string    `json:"status"`
	L2Key     string    `json:"l2Key"`
	L2Vault   utils.Str `json:"l2Vault"`
	AccountID utils.Str `json:"accountId"`
}

type Balance struct {
	CollateralName string    `json:"collateralName"`
	Balance        utils.Num `json:"balance"`
	Equity         utils.Num `json:"equity"`
	AvailForTrade  utils.Num `json:"availableForTrade"`
	UnrealisedPnl  utils.Num `json:"unrealisedPnl"`
	InitialMargin  utils.Num `json:"initialMargin"`
	UpdatedTime    int64     `json:"updatedTime"`
}

type Position struct {
	ID               utils.Str `json:"id"`
	Market           string    `json:"market"`
	Side             string    `json:"side"`
	Leverage         utils.Num `json:"leverage"`
	Size             utils.Num `json:"size"` // absolute
	Value            utils.Num `json:"value"`
	OpenPrice        utils.Num `json:"openPrice"`
	MarkPrice        utils.Num `json:"markPrice"`
	LiquidationPrice utils.Num `json:"liquidationPrice"`
	Margin           utils.Num `json:"margin"`
	UnrealisedPnl    utils.Num `json:"unrealisedPnl"`
	CreatedAt        int64     `json:"createdAt"`
	UpdatedAt        int64     `json:"updatedAt"`
}

type trigger struct {
	TriggerPrice utils.Num `json:"triggerPrice"`
	PriceType    string    `json:"triggerPriceType"`
	Direction    string    `json:"direction"`
	ExecType     string    `json:"executionPriceType"`
}

type Order struct {
	ID           utils.Str `json:"id"`
	ExternalID   utils.Str `json:"externalId"`
	Market       string    `json:"market"`
	Type         string    `json:"type"`
	Side         string    `json:"side"`
	Status       string    `json:"status"`
	StatusReason string    `json:"statusReason"`
	Price        utils.Num `json:"price"`
	AveragePrice utils.Num `json:"averagePrice"`
	Qty          utils.Num `json:"qty"`
	FilledQty    utils.Num `json:"filledQty"`
	CancelledQty utils.Num `json:"cancelledQty"`
	PayedFee     utils.Num `json:"payedFee"`
	ReduceOnly   bool      `json:"reduceOnly"`
	PostOnly     bool      `json:"postOnly"`
	CreatedTime  int64     `json:"createdTime"`
	UpdatedTime  int64     `json:"updatedTime"`
	ExpireTime   int64     `json:"expireTime"`
	ExpiryTime   int64     `json:"expiryTime"`
	TimeInForce  string    `json:"timeInForce"`
	Trigger      *trigger  `json:"trigger"`
}

type MyTrade struct {
	ID         utils.Str `json:"id"`
	Market     string    `json:"market"`
	OrderID    utils.Str `json:"orderId"`
	ExternalID utils.Str `json:"externalId"`
	ExtOrderID utils.Str `json:"externalOrderId"`
	Side       string    `json:"side"`
	Price      utils.Num `json:"price"`
	Qty        utils.Num `json:"qty"`
	Value      utils.Num `json:"value"`
	Fee        utils.Num `json:"fee"`
	TradeType  string    `json:"tradeType"`
	CreatedAt  int64     `json:"createdTime"`
	IsTaker    bool      `json:"isTaker"`
}

type placedOrder struct {
	ID         utils.Str `json:"id"`
	ExternalID utils.Str `json:"externalId"`
}
