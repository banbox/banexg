package ig

import (
	"strings"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type IG struct {
	*banexg.Exchange
	sessions utils.Cache[*session] // by credential account name

	streamLock sync.Mutex
	// dealKinds remembers what the deals created by this process were (dealReference and dealId), because a
	// confirmation alone does not say whether an OPEN deal was a position or a working order.
	dealKinds sync.Map

	epics      map[string]map[string]int // account: subscribed epic -> order book depth limit
	tradeWatch map[string]bool           // accounts whose deal confirmations are pushed
}

type UnitValue struct {
	Unit  string    `json:"unit"`
	Value utils.Num `json:"value"`
}

type Currency struct {
	Code      string `json:"code"`
	IsDefault bool   `json:"isDefault"`
}

type Instrument struct {
	Epic             string     `json:"epic"`
	Expiry           string     `json:"expiry"`
	Name             string     `json:"name"`
	Type             string     `json:"type"`
	Unit             string     `json:"unit"`
	LotSize          utils.Num  `json:"lotSize"`
	ContractSize     utils.Str  `json:"contractSize"`
	OnePipMeans      string     `json:"onePipMeans"`
	MarginFactor     utils.Num  `json:"marginFactor"`
	MarginFactorUnit string     `json:"marginFactorUnit"`
	ForceOpenAllowed bool       `json:"forceOpenAllowed"`
	Currencies       []Currency `json:"currencies"`
}

type DealingRules struct {
	MinDealSize UnitValue `json:"minDealSize"`
}

// Snapshot prices are scaled by ScalingFactor (EUR/USD 1.12178 is reported as 11217.8 with factor 10000).
type Snapshot struct {
	MarketStatus        string    `json:"marketStatus"`
	NetChange           utils.Num `json:"netChange"`
	PercentageChange    utils.Num `json:"percentageChange"`
	Bid                 utils.Num `json:"bid"`
	Offer               utils.Num `json:"offer"`
	High                utils.Num `json:"high"`
	Low                 utils.Num `json:"low"`
	DecimalPlacesFactor utils.Num `json:"decimalPlacesFactor"`
	ScalingFactor       utils.Num `json:"scalingFactor"`
}

type MarketDetail struct {
	Instrument   Instrument   `json:"instrument"`
	DealingRules DealingRules `json:"dealingRules"`
	Snapshot     Snapshot     `json:"snapshot"`
}

// PricePoint is one side-split price of a historical candle.
type PricePoint struct {
	Bid        *utils.Num `json:"bid"`
	Ask        *utils.Num `json:"ask"`
	LastTraded *utils.Num `json:"lastTraded"`
}

type PriceRow struct {
	SnapshotTimeUTC  string     `json:"snapshotTimeUTC"`
	OpenPrice        PricePoint `json:"openPrice"`
	ClosePrice       PricePoint `json:"closePrice"`
	HighPrice        PricePoint `json:"highPrice"`
	LowPrice         PricePoint `json:"lowPrice"`
	LastTradedVolume utils.Num  `json:"lastTradedVolume"`
}

type positionDeal struct {
	DealID         string    `json:"dealId"`
	DealReference  string    `json:"dealReference"`
	Direction      string    `json:"direction"`
	Size           utils.Num `json:"size"`
	Level          utils.Num `json:"level"`
	LimitLevel     utils.Num `json:"limitLevel"`
	StopLevel      utils.Num `json:"stopLevel"`
	ContractSize   utils.Num `json:"contractSize"`
	CreatedDateUTC string    `json:"createdDateUTC"`
	Currency       string    `json:"currency"`
}

type PositionRaw struct {
	Position positionDeal `json:"position"`
	Market   struct {
		Epic          string    `json:"epic"`
		Bid           utils.Num `json:"bid"`
		Offer         utils.Num `json:"offer"`
		ScalingFactor utils.Num `json:"scalingFactor"`
	} `json:"market"`
}

// Dir is the lower case side of the position direction.
func (p *positionDeal) Dir() string { return strings.ToLower(p.Direction) }

type WorkingRaw struct {
	WorkingOrderData struct {
		DealID          string    `json:"dealId"`
		Direction       string    `json:"direction"`
		Epic            string    `json:"epic"`
		OrderSize       utils.Num `json:"orderSize"`
		OrderLevel      utils.Num `json:"orderLevel"`
		OrderType       string    `json:"orderType"`
		TimeInForce     string    `json:"timeInForce"`
		GoodTillDateISO string    `json:"goodTillDateISO"`
		CreatedDateUTC  string    `json:"createdDateUTC"`
		CurrencyCode    string    `json:"currencyCode"`
		GuaranteedStop  bool      `json:"guaranteedStop"`
		StopDistance    utils.Num `json:"stopDistance"`
		LimitDistance   utils.Num `json:"limitDistance"`
	} `json:"workingOrderData"`
}

// Confirm is the deal confirmation of GET /confirms/{dealReference}.
type Confirm struct {
	DealID         string    `json:"dealId"`
	DealReference  string    `json:"dealReference"`
	DealStatus     string    `json:"dealStatus"`
	Reason         string    `json:"reason"`
	Status         string    `json:"status"`
	Direction      string    `json:"direction"`
	Epic           string    `json:"epic"`
	Date           string    `json:"date"`
	Level          utils.Num `json:"level"`
	Size           utils.Num `json:"size"`
	StopLevel      utils.Num `json:"stopLevel"`
	LimitLevel     utils.Num `json:"limitLevel"`
	Profit         utils.Num `json:"profit"`
	ProfitCurrency string    `json:"profitCurrency"`
	AffectedDeals  []struct {
		DealID string `json:"dealId"`
		Status string `json:"status"`
	} `json:"affectedDeals"`
}

type AccountRaw struct {
	AccountID   string `json:"accountId"`
	AccountName string `json:"accountName"`
	AccountType string `json:"accountType"`
	Status      string `json:"status"`
	Preferred   bool   `json:"preferred"`
	Currency    string `json:"currency"`
	Balance     struct {
		Balance    utils.Num `json:"balance"`
		Deposit    utils.Num `json:"deposit"`
		ProfitLoss utils.Num `json:"profitLoss"`
		Available  utils.Num `json:"available"`
	} `json:"balance"`
}
