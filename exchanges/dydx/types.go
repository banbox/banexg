package dydx

import (
	"encoding/json"

	"github.com/banbox/banexg/utils"
)

// dYdX Indexer wire types. Prices and sizes are decimal strings, times are RFC3339, ids are strings.

type perpMarket struct {
	ClobPairID                utils.Str `json:"clobPairId"`
	Ticker                    string    `json:"ticker"`
	Status                    string    `json:"status"`
	OraclePrice               utils.Num `json:"oraclePrice"`
	PriceChange24H            utils.Num `json:"priceChange24H"`
	Volume24H                 utils.Num `json:"volume24H"`
	Trades24H                 int64     `json:"trades24H"`
	NextFundingRate           utils.Num `json:"nextFundingRate"`
	InitialMarginFraction     utils.Num `json:"initialMarginFraction"`
	MaintenanceMarginFraction utils.Num `json:"maintenanceMarginFraction"`
	OpenInterest              utils.Num `json:"openInterest"`
	AtomicResolution          int       `json:"atomicResolution"`
	QuantumConversionExponent int       `json:"quantumConversionExponent"`
	TickSize                  utils.Num `json:"tickSize"`
	StepSize                  utils.Num `json:"stepSize"`
	StepBaseQuantums          int64     `json:"stepBaseQuantums"`
	SubticksPerTick           int64     `json:"subticksPerTick"`
	MarketType                string    `json:"marketType"`
}

type level struct {
	Price utils.Num `json:"price"`
	Size  utils.Num `json:"size"`
}

type bookResp struct {
	Bids []level `json:"bids"`
	Asks []level `json:"asks"`
}

type candle struct {
	StartedAt       string    `json:"startedAt"`
	Ticker          string    `json:"ticker"`
	Resolution      string    `json:"resolution"`
	Low             utils.Num `json:"low"`
	High            utils.Num `json:"high"`
	Open            utils.Num `json:"open"`
	Close           utils.Num `json:"close"`
	BaseTokenVolume utils.Num `json:"baseTokenVolume"`
	UsdVolume       utils.Num `json:"usdVolume"`
	Trades          int64     `json:"trades"`
}

type fundingRow struct {
	Ticker      string    `json:"ticker"`
	Rate        utils.Num `json:"rate"`
	Price       utils.Num `json:"price"`
	EffectiveAt string    `json:"effectiveAt"`
}

type trade struct {
	ID        string    `json:"id"`
	Side      string    `json:"side"`
	Size      utils.Num `json:"size"`
	Price     utils.Num `json:"price"`
	Type      string    `json:"type"`
	CreatedAt string    `json:"createdAt"`
}

type order struct {
	ID                  string    `json:"id"`
	SubaccountID        string    `json:"subaccountId"`
	ClientID            utils.Str `json:"clientId"`
	ClobPairID          utils.Str `json:"clobPairId"`
	Side                string    `json:"side"`
	Size                utils.Num `json:"size"`
	TotalFilled         utils.Num `json:"totalFilled"`
	Price               utils.Num `json:"price"`
	TriggerPrice        utils.Num `json:"triggerPrice"`
	Type                string    `json:"type"`
	Status              string    `json:"status"`
	TimeInForce         string    `json:"timeInForce"`
	ReduceOnly          bool      `json:"reduceOnly"`
	PostOnly            bool      `json:"postOnly"`
	OrderFlags          utils.Str `json:"orderFlags"`
	GoodTilBlockTime    string    `json:"goodTilBlockTime"`
	GoodTilBlock        utils.Str `json:"goodTilBlock"`
	UpdatedAt           string    `json:"updatedAt"`
	CreatedAtHeight     utils.Str `json:"createdAtHeight"`
	Ticker              string    `json:"ticker"`
	SubaccountNumber    int       `json:"subaccountNumber"`
	RemovalReason       string    `json:"removalReason"`
	TotalOptimisticFill utils.Num `json:"totalOptimisticFilled"`
}

type fill struct {
	ID        string    `json:"id"`
	Side      string    `json:"side"`
	Liquidity string    `json:"liquidity"`
	Type      string    `json:"type"`
	Market    string    `json:"market"`
	Ticker    string    `json:"ticker"` // websocket fills name the market ticker
	Price     utils.Num `json:"price"`
	Size      utils.Num `json:"size"`
	Fee       utils.Num `json:"fee"`
	CreatedAt string    `json:"createdAt"`
	OrderID   string    `json:"orderId"`
}

type position struct {
	Market        string    `json:"market"`
	Status        string    `json:"status"`
	Side          string    `json:"side"`
	Size          utils.Num `json:"size"` // signed: negative for shorts
	EntryPrice    utils.Num `json:"entryPrice"`
	UnrealizedPnl utils.Num `json:"unrealizedPnl"`
	CreatedAt     string    `json:"createdAt"`
}

type subaccount struct {
	Address          string                `json:"address"`
	SubaccountNumber int                   `json:"subaccountNumber"`
	Equity           utils.Num             `json:"equity"`
	FreeCollateral   utils.Num             `json:"freeCollateral"`
	OpenPositions    map[string]*position  `json:"openPerpetualPositions"`
	AssetPositions   map[string]*assetPosn `json:"assetPositions"`
}

type assetPosn struct {
	Symbol string    `json:"symbol"`
	Side   string    `json:"side"`
	Size   utils.Num `json:"size"`
}

type accountInfo struct {
	Info struct {
		AccountNumber utils.Str `json:"account_number"`
		Sequence      utils.Str `json:"sequence"`
	} `json:"info"`
}

type latestBlock struct {
	Block struct {
		Header struct {
			Height utils.Str `json:"height"`
		} `json:"header"`
	} `json:"block"`
}

type broadcastResp struct {
	TxResponse struct {
		TxHash    string `json:"txhash"`
		Code      int    `json:"code"`
		Codespace string `json:"codespace"`
		RawLog    string `json:"raw_log"`
	} `json:"tx_response"`
}

// wsMsg is the envelope of every Indexer websocket message.
type wsMsg struct {
	Type      string          `json:"type"`
	Channel   string          `json:"channel"`
	ID        string          `json:"id"`
	MessageID int64           `json:"message_id"`
	Message   string          `json:"message"`
	Contents  json.RawMessage `json:"contents"`
}
