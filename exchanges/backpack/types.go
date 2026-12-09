package backpack

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type Backpack struct {
	*banexg.Exchange
	// books holds the websocket order book state of each symbol id.
	books     map[string]*bookState
	booksLock sync.Mutex
}

// timeMs decodes a timestamp that is either unix milliseconds or a UTC date-time string.
type timeMs int64

func (t *timeMs) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*t = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*t = timeMs(parseTime(s))
		return nil
	}
	var n utils.Num
	if err := n.UnmarshalJSON(b); err != nil {
		return err
	}
	*t = timeMs(n)
	return nil
}

// clientId decodes the uint32 client order id (number, numeric string or null) into text.
type clientId string

func (c *clientId) UnmarshalJSON(b []byte) error {
	var s utils.Str
	if err := s.UnmarshalJSON(b); err != nil {
		return err
	}
	*c = clientId(strings.TrimSpace(string(s)))
	return nil
}

type marginFn struct {
	Type   string    `json:"type"`
	Base   utils.Num `json:"base"`
	Factor utils.Num `json:"factor"`
}

// Market is an item of GET /api/v1/markets.
type Market struct {
	Symbol      string `json:"symbol"`
	BaseSymbol  string `json:"baseSymbol"`
	QuoteSymbol string `json:"quoteSymbol"`
	MarketType  string `json:"marketType"`
	Filters     struct {
		Price struct {
			MinPrice utils.Num `json:"minPrice"`
			MaxPrice utils.Num `json:"maxPrice"`
			TickSize utils.Num `json:"tickSize"`
		} `json:"price"`
		Quantity struct {
			MinQuantity utils.Num `json:"minQuantity"`
			MaxQuantity utils.Num `json:"maxQuantity"`
			StepSize    utils.Num `json:"stepSize"`
		} `json:"quantity"`
	} `json:"filters"`
	ImfFunction     *marginFn `json:"imfFunction"`
	MmfFunction     *marginFn `json:"mmfFunction"`
	FundingInterval utils.Num `json:"fundingInterval"` // ms
	OrderBookState  string    `json:"orderBookState"`
	CreatedAt       timeMs    `json:"createdAt"`
	Visible         bool      `json:"visible"`
}

// Ticker is an item of GET /api/v1/tickers.
type Ticker struct {
	Symbol             string    `json:"symbol"`
	FirstPrice         utils.Num `json:"firstPrice"`
	LastPrice          utils.Num `json:"lastPrice"`
	PriceChange        utils.Num `json:"priceChange"`
	PriceChangePercent utils.Num `json:"priceChangePercent"` // fraction
	High               utils.Num `json:"high"`
	Low                utils.Num `json:"low"`
	Volume             utils.Num `json:"volume"`
	QuoteVolume        utils.Num `json:"quoteVolume"`
}

// MarkPrice is an item of GET /api/v1/markPrices.
type MarkPrice struct {
	Symbol               string    `json:"symbol"`
	MarkPrice            utils.Num `json:"markPrice"`
	IndexPrice           utils.Num `json:"indexPrice"`
	FundingRate          utils.Num `json:"fundingRate"`
	NextFundingTimestamp utils.Num `json:"nextFundingTimestamp"`
}

// Kline is an item of GET /api/v1/klines; start/end are UTC date-time strings.
type Kline struct {
	Start       string    `json:"start"`
	Open        utils.Num `json:"open"`
	High        utils.Num `json:"high"`
	Low         utils.Num `json:"low"`
	Close       utils.Num `json:"close"`
	Volume      utils.Num `json:"volume"`
	QuoteVolume utils.Num `json:"quoteVolume"`
	Trades      utils.Num `json:"trades"`
}

// Depth is the response of GET /api/v1/depth.
type Depth struct {
	Asks         [][]string `json:"asks"`
	Bids         [][]string `json:"bids"`
	LastUpdateId utils.Str  `json:"lastUpdateId"`
	Timestamp    int64      `json:"timestamp"` // microseconds
}

type FundingRate struct {
	Symbol          string    `json:"symbol"`
	IntervalEndTime string    `json:"intervalEndTimestamp"`
	FundingRate     utils.Num `json:"fundingRate"`
}

type FundingPayment struct {
	Symbol          string    `json:"symbol"`
	Quantity        utils.Num `json:"quantity"`
	IntervalEndTime string    `json:"intervalEndTimestamp"`
	FundingRate     utils.Num `json:"fundingRate"`
}

// Balance is a value of GET /api/v1/capital (keyed by asset).
type Balance struct {
	Available utils.Num `json:"available"`
	Locked    utils.Num `json:"locked"`
	Staked    utils.Num `json:"staked"`
}

// Position is an item of GET /api/v1/position.
type Position struct {
	Symbol              string    `json:"symbol"`
	PositionId          string    `json:"positionId"`
	EntryPrice          utils.Num `json:"entryPrice"`
	MarkPrice           utils.Num `json:"markPrice"`
	EstLiquidationPrice utils.Num `json:"estLiquidationPrice"`
	Imf                 utils.Num `json:"imf"`
	Mmf                 utils.Num `json:"mmf"`
	NetQuantity         utils.Num `json:"netQuantity"`
	NetExposureNotional utils.Num `json:"netExposureNotional"`
	PnlUnrealized       utils.Num `json:"pnlUnrealized"`
}

// Order is an order of the REST endpoints.
type Order struct {
	Id                     utils.Str `json:"id"`
	CreatedAt              timeMs    `json:"createdAt"`
	ExecutedQuantity       utils.Num `json:"executedQuantity"`
	ExecutedQuoteQuantity  utils.Num `json:"executedQuoteQuantity"`
	OrderType              string    `json:"orderType"`
	PostOnly               bool      `json:"postOnly"`
	ReduceOnly             bool      `json:"reduceOnly"`
	Price                  utils.Num `json:"price"`
	Quantity               utils.Num `json:"quantity"`
	QuoteQuantity          utils.Num `json:"quoteQuantity"`
	Status                 string    `json:"status"`
	Side                   string    `json:"side"`
	Symbol                 string    `json:"symbol"`
	TimeInForce            string    `json:"timeInForce"`
	TriggerPrice           utils.Num `json:"triggerPrice"`
	TriggerQuantity        utils.Num `json:"triggerQuantity"`
	StopLossTriggerPrice   utils.Num `json:"stopLossTriggerPrice"`
	TakeProfitTriggerPrice utils.Num `json:"takeProfitTriggerPrice"`
	ClientId               clientId  `json:"clientId"`
}

// Fill is an item of GET /wapi/v1/history/fills.
type Fill struct {
	ClientId  clientId  `json:"clientId"`
	Fee       utils.Num `json:"fee"`
	FeeSymbol string    `json:"feeSymbol"`
	IsMaker   bool      `json:"isMaker"`
	OrderId   utils.Str `json:"orderId"`
	Price     utils.Num `json:"price"`
	Quantity  utils.Num `json:"quantity"`
	Side      string    `json:"side"`
	Symbol    string    `json:"symbol"`
	Timestamp timeMs    `json:"timestamp"`
	TradeId   utils.Str `json:"tradeId"`
}
