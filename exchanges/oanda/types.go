package oanda

import (
	"sync"

	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
)

type Oanda struct {
	*banexg.Exchange
	priceSyms  map[string]map[string]int // account name: subscribed instrument id -> order book depth limit
	balWatch   map[string]bool           // accounts whose balance is pushed after transactions
	streamLock sync.Mutex                // guards priceSyms and balWatch
	uidLock    sync.Mutex
}

// Time decodes an OANDA DateTime (RFC3339 or the UNIX "seconds.nanos" format) to unix milliseconds.
type Time int64

func (t *Time) UnmarshalJSON(b []byte) error {
	s := string(bytes.Trim(bytes.TrimSpace(b), `"`))
	*t = 0
	if s == "" || s == "null" {
		return nil
	}
	if strings.ContainsAny(s, "T-") {
		ts, err := time.Parse(time.RFC3339Nano, s)
		*t = Time(ts.UnixMilli())
		return err
	}
	sec, frac, _ := strings.Cut(s, ".") // split to keep ms exact, floats lose digits at 1e9 seconds
	n, err := strconv.ParseInt(sec, 10, 64)
	if err != nil {
		return err
	}
	frac = (frac + "000")[:3]
	ms, err := strconv.ParseInt(frac, 10, 64)
	*t = Time(n*1000 + ms)
	return err
}

type Instrument struct {
	Name                string    `json:"name"`
	Type                string    `json:"type"` // CURRENCY | CFD | METAL
	DisplayName         string    `json:"displayName"`
	PipLocation         int       `json:"pipLocation"`
	DisplayPrecision    int       `json:"displayPrecision"`
	TradeUnitsPrecision int       `json:"tradeUnitsPrecision"`
	MinimumTradeSize    utils.Num `json:"minimumTradeSize"`
	MaximumOrderUnits   utils.Num `json:"maximumOrderUnits"`
	MarginRate          utils.Num `json:"marginRate"`
	Financing           struct {
		LongRate  utils.Num `json:"longRate"`
		ShortRate utils.Num `json:"shortRate"`
	} `json:"financing"`
}

type PriceBucket struct {
	Price     utils.Num `json:"price"`
	Liquidity utils.Num `json:"liquidity"`
}

// ClientPrice is a pricing snapshot (REST) or a pricing stream message.
type ClientPrice struct {
	Type        string        `json:"type"` // PRICE | HEARTBEAT (stream only)
	Instrument  string        `json:"instrument"`
	Time        Time          `json:"time"`
	Status      string        `json:"status"`
	Tradeable   bool          `json:"tradeable"`
	Bids        []PriceBucket `json:"bids"`
	Asks        []PriceBucket `json:"asks"`
	CloseoutBid utils.Num     `json:"closeoutBid"`
	CloseoutAsk utils.Num     `json:"closeoutAsk"`
}

type CandleData struct {
	O utils.Num `json:"o"`
	H utils.Num `json:"h"`
	L utils.Num `json:"l"`
	C utils.Num `json:"c"`
}

type Candle struct {
	Time   Time        `json:"time"`
	Volume int64       `json:"volume"`
	Bid    *CandleData `json:"bid"`
	Ask    *CandleData `json:"ask"`
	Mid    *CandleData `json:"mid"`
}

type ClientExt struct {
	ID      string `json:"id"`
	Tag     string `json:"tag"`
	Comment string `json:"comment"`
}

type OnFill struct {
	Price    utils.Num `json:"price"`
	Distance utils.Num `json:"distance"`
}

// OrderRaw is an OANDA Order (REST) or the *OrderTransaction that created it (the id equals the order id).
type OrderRaw struct {
	ID                     string    `json:"id"`
	CreateTime             Time      `json:"createTime"`
	Time                   Time      `json:"time"`
	State                  string    `json:"state"`
	Type                   string    `json:"type"`
	Instrument             string    `json:"instrument"`
	Units                  utils.Num `json:"units"`
	Price                  utils.Num `json:"price"`
	PriceBound             utils.Num `json:"priceBound"`
	Distance               utils.Num `json:"distance"`
	TradeID                string    `json:"tradeID"`
	TimeInForce            string    `json:"timeInForce"`
	GtdTime                Time      `json:"gtdTime"`
	PositionFill           string    `json:"positionFill"`
	TriggerCondition       string    `json:"triggerCondition"`
	ClientExtensions       ClientExt `json:"clientExtensions"`
	TakeProfitOnFill       *OnFill   `json:"takeProfitOnFill"`
	StopLossOnFill         *OnFill   `json:"stopLossOnFill"`
	TrailingStopLossOnFill *OnFill   `json:"trailingStopLossOnFill"`
	FilledTime             Time      `json:"filledTime"`
	CancelledTime          Time      `json:"cancelledTime"`
	FillingTransactionID   string    `json:"fillingTransactionID"`
	Reason                 string    `json:"reason"`
}

type TradeRef struct {
	TradeID    string    `json:"tradeID"`
	Units      utils.Num `json:"units"`
	Price      utils.Num `json:"price"`
	RealizedPL utils.Num `json:"realizedPL"`
}

// Tx is the union of the OANDA transaction fields this adapter reads.
type Tx struct {
	ID                string     `json:"id"`
	Type              string     `json:"type"`
	Time              Time       `json:"time"`
	Instrument        string     `json:"instrument"`
	Units             utils.Num  `json:"units"`
	OrderID           string     `json:"orderID"`
	ClientOrderID     string     `json:"clientOrderID"`
	Price             utils.Num  `json:"price"`
	FullVWAP          utils.Num  `json:"fullVWAP"`
	Reason            string     `json:"reason"`
	PL                utils.Num  `json:"pl"`
	Financing         utils.Num  `json:"financing"`
	Commission        utils.Num  `json:"commission"`
	AccountBalance    utils.Num  `json:"accountBalance"`
	Amount            utils.Num  `json:"amount"`
	FundingReason     string     `json:"fundingReason"`
	TradeOpened       *TradeRef  `json:"tradeOpened"`
	TradesClosed      []TradeRef `json:"tradesClosed"`
	TradeReduced      *TradeRef  `json:"tradeReduced"`
	PositionFinancing []struct {
		Instrument string    `json:"instrument"`
		Financing  utils.Num `json:"financing"`
	} `json:"positionFinancings"`
}

// fillPrice is the volume weighted fill price of an ORDER_FILL.
func (t *Tx) fillPrice() float64 {
	if t.FullVWAP > 0 {
		return float64(t.FullVWAP)
	}
	return float64(t.Price)
}

type PositionSide struct {
	Units        utils.Num `json:"units"`
	AveragePrice utils.Num `json:"averagePrice"`
	TradeIDs     []string  `json:"tradeIDs"`
	UnrealizedPL utils.Num `json:"unrealizedPL"`
}

type PositionRaw struct {
	Instrument   string       `json:"instrument"`
	MarginUsed   utils.Num    `json:"marginUsed"`
	UnrealizedPL utils.Num    `json:"unrealizedPL"`
	Long         PositionSide `json:"long"`
	Short        PositionSide `json:"short"`
}

type AccountSummary struct {
	Currency        string    `json:"currency"`
	HedgingEnabled  bool      `json:"hedgingEnabled"`
	Balance         utils.Num `json:"balance"`
	NAV             utils.Num `json:"NAV"`
	UnrealizedPL    utils.Num `json:"unrealizedPL"`
	MarginUsed      utils.Num `json:"marginUsed"`
	MarginAvailable utils.Num `json:"marginAvailable"`
	LastTxID        string    `json:"lastTransactionID"`
}

// rawList decodes the array under key of a response body into typed items plus their generic maps (Info).
type rawList = map[string]json.RawMessage
