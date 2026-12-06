package hyperliquid

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/banbox/banexg"
	"github.com/sasha-s/go-deadlock"
)

type Hyperliquid struct {
	*banexg.Exchange
	lastNonce atomic.Int64
	// marginModes remembers the mode chosen by SetMarginMode per account and symbol.
	marginModes    map[string]string
	marginModeLock deadlock.Mutex
	wallets        sync.Map // private key -> *onchain.Wallet
	// wsOrderSz / wsFilled track live order sizes and executed sizes to flag the last fill of an order.
	wsOrderLock deadlock.Mutex
	wsOrderSz   map[int64]float64
	wsFilled    map[int64]float64
}

type perpAsset struct {
	Name          string `json:"name"`
	SzDecimals    int    `json:"szDecimals"`
	MaxLeverage   int    `json:"maxLeverage"`
	MarginTableID int    `json:"marginTableId"`
	OnlyIsolated  bool   `json:"onlyIsolated"`
	IsDelisted    bool   `json:"isDelisted"`
	MarginMode    string `json:"marginMode"`
}

type marginTier struct {
	LowerBound  string `json:"lowerBound"`
	MaxLeverage int    `json:"maxLeverage"`
}

// marginTable is one entry of meta.marginTables, which the API sends as [id, {description, marginTiers}].
type marginTable struct {
	ID    int
	Tiers []marginTier
}

func (m *marginTable) UnmarshalJSON(b []byte) error {
	var parts [2]json.RawMessage
	if err := json.Unmarshal(b, &parts); err != nil {
		return err
	}
	var body struct {
		MarginTiers []marginTier `json:"marginTiers"`
	}
	if err := json.Unmarshal(parts[0], &m.ID); err != nil {
		return err
	}
	if err := json.Unmarshal(parts[1], &body); err != nil {
		return err
	}
	m.Tiers = body.MarginTiers
	return nil
}

type perpMeta struct {
	Universe     []perpAsset   `json:"universe"`
	MarginTables []marginTable `json:"marginTables"`
}

type spotToken struct {
	Name       string `json:"name"`
	SzDecimals int    `json:"szDecimals"`
	WeiDecimal int    `json:"weiDecimals"`
	Index      int    `json:"index"`
	TokenID    string `json:"tokenId"`
}

type spotPair struct {
	Name        string `json:"name"`
	Tokens      [2]int `json:"tokens"`
	Index       int    `json:"index"`
	IsCanonical bool   `json:"isCanonical"`
}

type spotMeta struct {
	Universe []spotPair  `json:"universe"`
	Tokens   []spotToken `json:"tokens"`
}

// assetCtx is the per-asset market data of metaAndAssetCtxs / spotMetaAndAssetCtxs.
type assetCtx struct {
	Coin         string   `json:"coin"` // spot only
	DayNtlVlm    string   `json:"dayNtlVlm"`
	DayBaseVlm   string   `json:"dayBaseVlm"`
	Funding      string   `json:"funding"`
	ImpactPxs    []string `json:"impactPxs"`
	MarkPx       string   `json:"markPx"`
	MidPx        string   `json:"midPx"`
	OpenInterest string   `json:"openInterest"`
	OraclePx     string   `json:"oraclePx"`
	Premium      string   `json:"premium"`
	PrevDayPx    string   `json:"prevDayPx"`
}

type l2Level struct {
	Px string `json:"px"`
	Sz string `json:"sz"`
	N  int    `json:"n"`
}

type l2Book struct {
	Coin   string       `json:"coin"`
	Time   int64        `json:"time"`
	Levels [2][]l2Level `json:"levels"` // bids, asks
}

type candle struct {
	T int64 `json:"t"`
	// CloseT must be declared: encoding/json matches keys case-insensitively, so "T" would overwrite "t"
	CloseT int64  `json:"T"`
	S      string `json:"s"`
	I      string `json:"i"`
	O      string `json:"o"`
	C      string `json:"c"`
	H      string `json:"h"`
	L      string `json:"l"`
	V      string `json:"v"`
	N      int64  `json:"n"`
}

type leverageInfo struct {
	Type   string          `json:"type"`
	Value  int             `json:"value"`
	RawUsd json.RawMessage `json:"rawUsd"`
}

type hlPosition struct {
	Coin           string       `json:"coin"`
	Szi            string       `json:"szi"`
	EntryPx        string       `json:"entryPx"`
	Leverage       leverageInfo `json:"leverage"`
	LiquidationPx  string       `json:"liquidationPx"`
	MarginUsed     string       `json:"marginUsed"`
	PositionValue  string       `json:"positionValue"`
	ReturnOnEquity string       `json:"returnOnEquity"`
	UnrealizedPnl  string       `json:"unrealizedPnl"`
}

type marginSummary struct {
	AccountValue    string `json:"accountValue"`
	TotalMarginUsed string `json:"totalMarginUsed"`
	TotalNtlPos     string `json:"totalNtlPos"`
	TotalRawUsd     string `json:"totalRawUsd"`
}

type clearinghouseState struct {
	MarginSummary  marginSummary `json:"marginSummary"`
	CrossMarginSum marginSummary `json:"crossMarginSummary"`
	Withdrawable   string        `json:"withdrawable"`
	Time           int64         `json:"time"`
	AssetPositions []struct {
		Type     string     `json:"type"`
		Position hlPosition `json:"position"`
	} `json:"assetPositions"`
}

type spotBalance struct {
	Coin  string `json:"coin"`
	Total string `json:"total"`
	Hold  string `json:"hold"`
}

type spotState struct {
	Balances []spotBalance `json:"balances"`
}

// hlOrder is the order body of frontendOpenOrders, orderStatus, historicalOrders and orderUpdates.
type hlOrder struct {
	Coin           string `json:"coin"`
	Side           string `json:"side"` // B or A
	LimitPx        string `json:"limitPx"`
	Sz             string `json:"sz"` // remaining size
	OrigSz         string `json:"origSz"`
	Oid            int64  `json:"oid"`
	Timestamp      int64  `json:"timestamp"`
	IsTrigger      bool   `json:"isTrigger"`
	TriggerPx      string `json:"triggerPx"`
	IsPositionTpsl bool   `json:"isPositionTpsl"`
	ReduceOnly     bool   `json:"reduceOnly"`
	OrderType      string `json:"orderType"`
	Tif            string `json:"tif"`
	Cloid          string `json:"cloid"`
}

// hlOrderStatus wraps an order with its lifecycle status (historicalOrders, orderUpdates).
type hlOrderStatus struct {
	Order           hlOrder `json:"order"`
	Status          string  `json:"status"`
	StatusTimestamp int64   `json:"statusTimestamp"`
}

type hlFill struct {
	Coin      string `json:"coin"`
	Px        string `json:"px"`
	Sz        string `json:"sz"`
	Side      string `json:"side"`
	Time      int64  `json:"time"`
	Dir       string `json:"dir"`
	ClosedPnl string `json:"closedPnl"`
	Hash      string `json:"hash"`
	Oid       int64  `json:"oid"`
	Crossed   bool   `json:"crossed"`
	Fee       string `json:"fee"`
	Tid       int64  `json:"tid"`
	Cloid     string `json:"cloid"`
	FeeToken  string `json:"feeToken"`
}

type hlFunding struct {
	Time  int64  `json:"time"`
	Hash  string `json:"hash"`
	Delta struct {
		Coin        string `json:"coin"`
		Usdc        string `json:"usdc"`
		FundingRate string `json:"fundingRate"`
		Szi         string `json:"szi"`
	} `json:"delta"`
}

// orderResult is one entry of response.data.statuses of an order/modify/cancel action.
type orderResult struct {
	Resting *struct {
		Oid   int64  `json:"oid"`
		Cloid string `json:"cloid"`
	} `json:"resting"`
	Filled *struct {
		TotalSz string `json:"totalSz"`
		AvgPx   string `json:"avgPx"`
		Oid     int64  `json:"oid"`
		Cloid   string `json:"cloid"`
	} `json:"filled"`
	Error string `json:"error"`
	// Plain is set for bare string statuses such as "success".
	Plain string `json:"-"`
}

func (r *orderResult) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &r.Plain)
	}
	type alias orderResult
	return json.Unmarshal(b, (*alias)(r))
}
