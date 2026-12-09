package databento

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// Databento is the read-only Historical API adapter.
type Databento struct {
	*banexg.Exchange
	defDataset string
	products   []string
}

// DatasetRange is the time range a dataset (and each of its schemas) is available for, in unix ms; End is exclusive.
type DatasetRange struct {
	Dataset string
	Start   int64
	End     int64
	Schemas map[string][2]int64
}

// The record types below follow the JSON encoding of DBN: 64 bit integers (prices in 1e-9 units, nanosecond
// timestamps, volumes) arrive as strings, so they are read as utils.Str and parsed with the helpers of common.go.

type recHeader struct {
	TsEvent      utils.Str `json:"ts_event"`
	InstrumentID utils.Str `json:"instrument_id"`
}

type ohlcvRec struct {
	Hd     recHeader `json:"hd"`
	Open   utils.Str `json:"open"`
	High   utils.Str `json:"high"`
	Low    utils.Str `json:"low"`
	Close  utils.Str `json:"close"`
	Volume utils.Str `json:"volume"`
}

type statRec struct {
	Hd           recHeader `json:"hd"`
	TsRecv       utils.Str `json:"ts_recv"`
	TsRef        utils.Str `json:"ts_ref"`
	Price        utils.Str `json:"price"`
	Quantity     utils.Str `json:"quantity"`
	StatType     utils.Num `json:"stat_type"`
	UpdateAction utils.Num `json:"update_action"`
}

type defRec struct {
	Hd                    recHeader `json:"hd"`
	TsRecv                utils.Str `json:"ts_recv"`
	MinPriceIncrement     utils.Str `json:"min_price_increment"`
	MinPriceIncrementAmt  utils.Str `json:"min_price_increment_amount"`
	UnitOfMeasureQty      utils.Str `json:"unit_of_measure_qty"`
	Expiration            utils.Str `json:"expiration"`
	HighLimitPrice        utils.Str `json:"high_limit_price"`
	LowLimitPrice         utils.Str `json:"low_limit_price"`
	MinLotSize            utils.Num `json:"min_lot_size"`
	MaturityYear          utils.Num `json:"maturity_year"`
	MaturityMonth         utils.Num `json:"maturity_month"`
	Currency              utils.Str `json:"currency"`
	RawSymbol             utils.Str `json:"raw_symbol"`
	Asset                 utils.Str `json:"asset"`
	Exchange              utils.Str `json:"exchange"`
	Group                 utils.Str `json:"group"`
	SecurityType          utils.Str `json:"security_type"`
	InstrumentClass       utils.Str `json:"instrument_class"`
	SecurityUpdateAction  utils.Str `json:"security_update_action"`
	UserDefinedInstrument utils.Str `json:"user_defined_instrument"`
}

type rangeRsp struct {
	Start  string                       `json:"start"`
	End    string                       `json:"end"`
	Schema map[string]map[string]string `json:"schema"`
}

type resolveRsp struct {
	Result map[string][]struct {
		D0 string    `json:"d0"`
		D1 string    `json:"d1"`
		S  utils.Str `json:"s"`
	} `json:"result"`
}
