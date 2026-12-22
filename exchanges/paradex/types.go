package paradex

import (
	"encoding/json"

	"github.com/banbox/banexg/utils"
)

// Paradex wire types. Prices and sizes are decimal strings, times are unix milliseconds.

type feeRate struct {
	Fee utils.Num `json:"fee"`
}

type Market struct {
	Symbol             string    `json:"symbol"`
	BaseCurrency       string    `json:"base_currency"`
	QuoteCurrency      string    `json:"quote_currency"`
	SettlementCurrency string    `json:"settlement_currency"`
	OrderSizeIncrement utils.Num `json:"order_size_increment"`
	PriceTickSize      utils.Num `json:"price_tick_size"`
	MinNotional        utils.Num `json:"min_notional"`
	MaxOrderSize       utils.Num `json:"max_order_size"`
	PositionLimit      utils.Num `json:"position_limit"`
	OpenAt             int64     `json:"open_at"`
	ExpiryAt           int64     `json:"expiry_at"`
	AssetKind          string    `json:"asset_kind"`
	TradingMode        string    `json:"trading_mode"`
	FundingPeriodHours float64   `json:"funding_period_hours"`
	FeeConfig          struct {
		ApiFee struct {
			Maker feeRate `json:"maker_fee"`
			Taker feeRate `json:"taker_fee"`
		} `json:"api_fee"`
	} `json:"fee_config"`
	Delta1 struct {
		ImfBase utils.Num `json:"imf_base"`
	} `json:"delta1_cross_margin_params"`
}

// Summary is the dynamic part of a market (GET /markets/summary).
type Summary struct {
	Symbol            string    `json:"symbol"`
	MarkPrice         utils.Num `json:"mark_price"`
	LastPrice         utils.Num `json:"last_traded_price"`
	Bid               utils.Num `json:"bid"`
	BidSize           utils.Num `json:"bid_size"`
	Ask               utils.Num `json:"ask"`
	AskSize           utils.Num `json:"ask_size"`
	Volume24h         utils.Num `json:"volume_24h"` // quote (USD) volume
	UnderlyingPrice   utils.Num `json:"underlying_price"`
	OpenInterest      utils.Num `json:"open_interest"`
	FundingRate       utils.Num `json:"funding_rate"`
	PriceChangeRate   utils.Num `json:"price_change_rate_24h"` // fraction
	CreatedAt         int64     `json:"created_at"`
	FundingIntervalMi float64   `json:"funding_interval_minutes"`
}

type FundingRow struct {
	Market         string    `json:"market"`
	FundingRate    utils.Num `json:"funding_rate"`
	FundingIndex   utils.Num `json:"funding_index"` // cumulative USDC paid by one long unit
	FundingPremium utils.Num `json:"funding_premium"`
	PeriodHours    float64   `json:"funding_period_hours"`
	CreatedAt      int64     `json:"created_at"`
}

type Trade struct {
	ID        string    `json:"id"`
	Market    string    `json:"market"`
	Side      string    `json:"side"` // taker side
	Size      utils.Num `json:"size"`
	Price     utils.Num `json:"price"`
	CreatedAt int64     `json:"created_at"`
	TradeType string    `json:"trade_type"`
}

type Order struct {
	ID            string    `json:"id"`
	ClientID      string    `json:"client_id"`
	Market        string    `json:"market"`
	Side          string    `json:"side"`
	Type          string    `json:"type"`
	Status        string    `json:"status"`
	Instruction   string    `json:"instruction"`
	Size          utils.Num `json:"size"`
	RemainingSize utils.Num `json:"remaining_size"`
	Price         utils.Num `json:"price"`
	TriggerPrice  utils.Num `json:"trigger_price"`
	AvgFillPrice  utils.Num `json:"avg_fill_price"`
	CancelReason  string    `json:"cancel_reason"`
	Flags         []string  `json:"flags"`
	CreatedAt     int64     `json:"created_at"`
	LastUpdatedAt int64     `json:"last_updated_at"`
}

type Fill struct {
	ID          string    `json:"id"`
	OrderID     string    `json:"order_id"`
	ClientID    string    `json:"client_id"`
	Market      string    `json:"market"`
	Side        string    `json:"side"`
	Liquidity   string    `json:"liquidity"`
	Size        utils.Num `json:"size"`
	Price       utils.Num `json:"price"`
	Fee         utils.Num `json:"fee"`
	FeeCurrency string    `json:"fee_currency"`
	CreatedAt   int64     `json:"created_at"`
}

type Position struct {
	ID               string    `json:"id"`
	Market           string    `json:"market"`
	Side             string    `json:"side"`
	Status           string    `json:"status"`
	Size             utils.Num `json:"size"` // signed
	AvgEntryPrice    utils.Num `json:"average_entry_price"`
	Cost             utils.Num `json:"cost"`
	UnrealizedPnl    utils.Num `json:"unrealized_pnl"`
	Leverage         utils.Num `json:"leverage"`
	LiquidationPrice utils.Num `json:"liquidation_price"`
	LastUpdatedAt    int64     `json:"last_updated_at"`
}

type Balance struct {
	Token         string    `json:"token"`
	Size          utils.Num `json:"size"`
	LastUpdatedAt int64     `json:"last_updated_at"`
}

type AccountSummary struct {
	Account                      string    `json:"account"`
	AccountValue                 utils.Num `json:"account_value"`
	FreeCollateral               utils.Num `json:"free_collateral"`
	InitialMarginRequirement     utils.Num `json:"initial_margin_requirement"`
	MaintenanceMarginRequirement utils.Num `json:"maintenance_margin_requirement"`
	TotalCollateral              utils.Num `json:"total_collateral"`
	SettlementAsset              string    `json:"settlement_asset"`
	UpdatedAt                    int64     `json:"updated_at"`
}

type SystemConfig struct {
	StarknetChainID string `json:"starknet_chain_id"`
}

type Onboarding struct {
	Address string `json:"address"`
	Exists  bool   `json:"exists"`
}

// page is the envelope of list endpoints.
type page struct {
	Results json.RawMessage `json:"results"`
	Next    string          `json:"next"`
}

type errBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}
