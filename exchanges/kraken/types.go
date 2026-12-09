package kraken

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
)

// Kraken is the Spot + Futures adapter: Spot REST/WS v2 for MarketSpot, Futures REST/WS v1 for MarketLinear.
type Kraken struct {
	*banexg.Exchange
	nonce int64 // last nonce, strictly increasing
	// wsSeq is the last futures book sequence per product, to detect gaps.
	wsSeq     map[string]int64
	wsSeqLock sync.Mutex
	// LeverageBrackets caches the margin tiers by banexg symbol.
	banexg.LeverageTiers
	// stream is the state of the private futures websocket feeds.
	stream futStream
	// bookResubs counts order book resubscriptions caused by checksum mismatches or sequence gaps.
	bookResubs atomic.Int64
}

type spotEnvelope struct {
	Error  []string        `json:"error"`
	Result json.RawMessage `json:"result"`
}

type futEnvelope struct {
	Result string `json:"result"`
	Error  string `json:"error"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// AssetPair is an item of Spot /0/public/AssetPairs.
type AssetPair struct {
	Altname      string        `json:"altname"`
	Wsname       string        `json:"wsname"`
	Base         string        `json:"base"`
	Quote        string        `json:"quote"`
	LotDecimals  int           `json:"lot_decimals"`
	CostDecimals int           `json:"cost_decimals"`
	PairDecimals int           `json:"pair_decimals"`
	Ordermin     utils.Num     `json:"ordermin"`
	Costmin      utils.Num     `json:"costmin"`
	TickSize     utils.Num     `json:"tick_size"`
	Status       string        `json:"status"`
	Fees         [][]utils.Num `json:"fees"`
	FeesMaker    [][]utils.Num `json:"fees_maker"`
	LeverageBuy  []utils.Num   `json:"leverage_buy"`
}

// SpotTicker is a Spot ticker: [price, wholeLotVolume, lotVolume] ask/bid, [last, lotVolume], and
// [today, last 24 hours] volume, vwap, low, high.
type SpotTicker struct {
	A []utils.Num `json:"a"`
	B []utils.Num `json:"b"`
	C []utils.Num `json:"c"`
	V []utils.Num `json:"v"`
	P []utils.Num `json:"p"`
	L []utils.Num `json:"l"`
	H []utils.Num `json:"h"`
	O utils.Num   `json:"o"`
}

type SpotBook struct {
	Asks [][]utils.Num `json:"asks"`
	Bids [][]utils.Num `json:"bids"`
}

type SpotBalance struct {
	Balance   utils.Num `json:"balance"`
	HoldTrade utils.Num `json:"hold_trade"`
	Credit    utils.Num `json:"credit"`
	CreditUse utils.Num `json:"credit_used"`
}

// SpotOrder is an order of OpenOrders/ClosedOrders/QueryOrders (the txid is the key of the map).
type SpotOrder struct {
	Status  string    `json:"status"`
	Opentm  utils.Num `json:"opentm"`
	Closetm utils.Num `json:"closetm"`
	Descr   struct {
		Pair      string    `json:"pair"`
		Type      string    `json:"type"`
		Ordertype string    `json:"ordertype"`
		Price     utils.Num `json:"price"`
		Price2    utils.Num `json:"price2"`
	} `json:"descr"`
	Vol       utils.Num `json:"vol"`
	VolExec   utils.Num `json:"vol_exec"`
	Cost      utils.Num `json:"cost"`
	Fee       utils.Num `json:"fee"`
	Price     utils.Num `json:"price"`
	Stopprice utils.Num `json:"stopprice"`
	Oflags    string    `json:"oflags"`
	ClOrdId   string    `json:"cl_ord_id"`
	Reason    string    `json:"reason"`
}

// Instrument is an item of futures /instruments.
type Instrument struct {
	Symbol                      string    `json:"symbol"`
	Type                        string    `json:"type"`
	Tradeable                   bool      `json:"tradeable"`
	TickSize                    utils.Num `json:"tickSize"`
	ContractSize                utils.Num `json:"contractSize"`
	ContractValueTradePrecision utils.Num `json:"contractValueTradePrecision"`
	Base                        string    `json:"base"`
	Quote                       string    `json:"quote"`
	OpeningDate                 string    `json:"openingDate"`
	LastTradingTime             string    `json:"lastTradingTime"`
	Suspended                   bool      `json:"suspended"`
	IsExpired                   bool      `json:"isExpired"`
}

type FutTicker struct {
	Symbol                       string    `json:"symbol"`
	Last                         utils.Num `json:"last"`
	LastTime                     string    `json:"lastTime"`
	Bid                          utils.Num `json:"bid"`
	BidSize                      utils.Num `json:"bidSize"`
	Ask                          utils.Num `json:"ask"`
	AskSize                      utils.Num `json:"askSize"`
	Vol24h                       utils.Num `json:"vol24h"`
	VolumeQuote                  utils.Num `json:"volumeQuote"`
	Open24h                      utils.Num `json:"open24h"`
	High24h                      utils.Num `json:"high24h"`
	Low24h                       utils.Num `json:"low24h"`
	Vwap24h                      utils.Num `json:"vwap24h"`
	MarkPrice                    utils.Num `json:"markPrice"`
	IndexPrice                   utils.Num `json:"indexPrice"`
	Change24h                    utils.Num `json:"change24h"`
	RelativeFundingRate          utils.Num `json:"relativeFundingRate"`
	RelativeFundingRatePredicted utils.Num `json:"relativeFundingRatePrediction"`
}

type FutCandle struct {
	Time   int64     `json:"time"`
	Open   utils.Num `json:"open"`
	High   utils.Num `json:"high"`
	Low    utils.Num `json:"low"`
	Close  utils.Num `json:"close"`
	Volume utils.Num `json:"volume"`
}

type FutFundingRate struct {
	Timestamp           string    `json:"timestamp"`
	RelativeFundingRate utils.Num `json:"relativeFundingRate"`
}

// FutOrder is the order object of orders/status and order events.
type FutOrder struct {
	OrderId             string    `json:"orderId"`
	CliOrdId            string    `json:"cliOrdId"`
	Type                string    `json:"type"`
	Symbol              string    `json:"symbol"`
	Side                string    `json:"side"`
	Quantity            utils.Num `json:"quantity"`
	Filled              utils.Num `json:"filled"`
	LimitPrice          utils.Num `json:"limitPrice"`
	StopPrice           utils.Num `json:"stopPrice"`
	ReduceOnly          bool      `json:"reduceOnly"`
	Timestamp           string    `json:"timestamp"`
	LastUpdateTimestamp string    `json:"lastUpdateTimestamp"`
}

type FutOpenOrder struct {
	OrderId        string    `json:"order_id"`
	CliOrdId       string    `json:"cliOrdId"`
	Symbol         string    `json:"symbol"`
	Side           string    `json:"side"`
	OrderType      string    `json:"orderType"`
	LimitPrice     utils.Num `json:"limitPrice"`
	StopPrice      utils.Num `json:"stopPrice"`
	UnfilledSize   utils.Num `json:"unfilledSize"`
	FilledSize     utils.Num `json:"filledSize"`
	ReceivedTime   string    `json:"receivedTime"`
	LastUpdateTime string    `json:"lastUpdateTime"`
	Status         string    `json:"status"`
	ReduceOnly     bool      `json:"reduceOnly"`
}

type FutOrderStatus struct {
	Order  FutOrder `json:"order"`
	Status string   `json:"status"`
	Error  string   `json:"error"`
}

// FutPosition is an item of openpositions. The WebSocket open_positions feed is converted into it (wsPosition.toFut),
// so MarkPrice, LiquidationPrice, InitialMargin and MaintMargin are only filled by the WebSocket.
type FutPosition struct {
	Side             string    `json:"side"`
	Symbol           string    `json:"symbol"`
	Price            utils.Num `json:"price"`
	FillTime         string    `json:"fillTime"`
	Size             utils.Num `json:"size"`
	UnrealizedPnl    utils.Num `json:"unrealizedPnl"`
	MaxFixedLeverage utils.Num `json:"maxFixedLeverage"` // isolated position: the selected max leverage
	CrossMaxLeverage utils.Num `json:"crossMaxLeverage"` // cross position: its initial margin is floored at 1/this
	MarkPrice        utils.Num `json:"-"`
	LiquidationPrice utils.Num `json:"-"`
	InitialMargin    utils.Num `json:"-"`
	MaintMargin      utils.Num `json:"-"`
}

// FutFill is a fill of the REST fills endpoint and of the WebSocket fills feed (REST names first, WS names after).
type FutFill struct {
	FillId       string    `json:"fill_id"`
	OrderId      string    `json:"order_id"`
	CliOrdId     string    `json:"cliOrdId"`
	CliOrdIdWs   string    `json:"cli_ord_id"`
	Symbol       string    `json:"symbol"`
	Instrument   string    `json:"instrument"`
	Side         string    `json:"side"`
	Buy          bool      `json:"buy"`
	Size         utils.Num `json:"size"`
	Qty          utils.Num `json:"qty"`
	Price        utils.Num `json:"price"`
	FillTime     string    `json:"fillTime"`
	Time         int64     `json:"time"`
	FillType     string    `json:"fillType"`
	FillTypeWs   string    `json:"fill_type"`
	FeePaid      utils.Num `json:"fee_paid"`
	FeeCurrency  string    `json:"fee_currency"`
	RemainingQty utils.Num `json:"remaining_order_qty"`
	OrderType    string    `json:"order_type"`
}

// MarginLevel is a tier of the margin schedule: rates apply from numNonContractUnits (quote units) upwards.
type MarginLevel struct {
	NumNonContractUnits utils.Num `json:"numNonContractUnits"`
	InitialMargin       utils.Num `json:"initialMargin"`
	MaintenanceMargin   utils.Num `json:"maintenanceMargin"`
}

// TradingInstrument is an item of the authenticated trading/instruments endpoint.
type TradingInstrument struct {
	Symbol       string        `json:"symbol"`
	Type         string        `json:"type"`
	MarginLevels []MarginLevel `json:"marginLevels"`
}

type FutLeveragePref struct {
	Symbol      string    `json:"symbol"`
	MaxLeverage utils.Num `json:"maxLeverage"`
	MarginMode  string    `json:"marginMode"`
}

// FutCurrency is an entry of accounts.flex.currencies.
type FutCurrency struct {
	Quantity  utils.Num `json:"quantity"`
	Available utils.Num `json:"available"`
}
