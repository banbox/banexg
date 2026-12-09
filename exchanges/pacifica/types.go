package pacifica

import (
	"crypto/ed25519"
	"encoding/json"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type Pacifica struct {
	*banexg.Exchange
	keys utils.Cache[ed25519.PrivateKey] // base58 secret -> ed25519.PrivateKey

	marginLock  sync.Mutex
	marginModes map[string]string // account|symbol -> cross/isolated chosen by SetMarginMode

	markLock sync.Mutex
	markSyms map[string]bool     // symbols whose mark price is streamed (the prices channel carries all symbols)
	wsFills  banexg.FillProgress // live order sizes and executed amounts, to flag the last fill of an order
}

// envelope is the common response shape. Snapshot lists carry a cursor; POST answers carry order_id.
type envelope struct {
	Data       json.RawMessage `json:"data"`
	NextCursor utils.Str       `json:"next_cursor"`
	HasMore    bool            `json:"has_more"`
	OrderID    utils.Str       `json:"order_id"`
}

// apiMarket is one row of GET /info.
type apiMarket struct {
	Symbol          string    `json:"symbol"`
	TickSize        utils.Num `json:"tick_size"`
	MinTick         utils.Num `json:"min_tick"`
	MaxTick         utils.Num `json:"max_tick"`
	LotSize         utils.Num `json:"lot_size"`
	MaxLeverage     int       `json:"max_leverage"`
	IsolatedOnly    bool      `json:"isolated_only"`
	MinOrderSize    utils.Num `json:"min_order_size"`
	MaxOrderSize    utils.Num `json:"max_order_size"`
	FundingRate     utils.Num `json:"funding_rate"`
	NextFundingRate utils.Num `json:"next_funding_rate"`
	CreatedAt       int64     `json:"created_at"`
	InstrumentType  string    `json:"instrument_type"`
	BaseAsset       string    `json:"base_asset"`
}

// price is one row of GET /info/prices and of the prices stream.
type price struct {
	Symbol         string    `json:"symbol"`
	Funding        utils.Num `json:"funding"`
	NextFunding    utils.Num `json:"next_funding"`
	Mark           utils.Num `json:"mark"`
	Mid            utils.Num `json:"mid"`
	Oracle         utils.Num `json:"oracle"`
	OpenInterest   utils.Num `json:"open_interest"`
	Volume24h      utils.Num `json:"volume_24h"`
	YesterdayPrice utils.Num `json:"yesterday_price"`
	Timestamp      int64     `json:"timestamp"`
}

// candle is a REST or stream candle. "t" and "T" differ only in case: both are declared so that the
// case-insensitive fallback of encoding/json never overwrites one with the other.
type candle struct {
	Start    int64     `json:"t"`
	End      int64     `json:"T"`
	Symbol   string    `json:"s"`
	Interval string    `json:"i"`
	Open     utils.Num `json:"o"`
	Close    utils.Num `json:"c"`
	High     utils.Num `json:"h"`
	Low      utils.Num `json:"l"`
	Volume   utils.Num `json:"v"`
	Trades   int64     `json:"n"`
}

type bookLevel struct {
	P utils.Num `json:"p"`
	A utils.Num `json:"a"`
	N int       `json:"n"`
}

// book is the REST book (data) and the stream book (data); l is [bids, asks].
type book struct {
	Symbol string         `json:"s"`
	Levels [2][]bookLevel `json:"l"`
	Time   int64          `json:"t"`
	LI     int64          `json:"li"`
}

type fundingHist struct {
	OraclePrice     utils.Num `json:"oracle_price"`
	FundingRate     utils.Num `json:"funding_rate"`
	NextFundingRate utils.Num `json:"next_funding_rate"`
	CreatedAt       int64     `json:"created_at"`
}

type spotBalance struct {
	Symbol              string    `json:"symbol"`
	Amount              utils.Num `json:"amount"`
	AvailableToWithdraw utils.Num `json:"available_to_withdraw"`
	PendingBalance      utils.Num `json:"pending_balance"`
}

type accountInfo struct {
	Balance             utils.Num     `json:"balance"`
	FeeLevel            int           `json:"fee_level"`
	MakerFee            utils.Num     `json:"maker_fee"`
	TakerFee            utils.Num     `json:"taker_fee"`
	AccountEquity       utils.Num     `json:"account_equity"`
	AvailableToSpend    utils.Num     `json:"available_to_spend"`
	AvailableToWithdraw utils.Num     `json:"available_to_withdraw"`
	SpotMarketValue     utils.Num     `json:"spot_market_value"`
	TotalMarginUsed     utils.Num     `json:"total_margin_used"`
	UpdatedAt           int64         `json:"updated_at"`
	SpotBalances        []spotBalance `json:"spot_balances"`
}

type marginSetting struct {
	Symbol   string `json:"symbol"`
	Isolated bool   `json:"isolated"`
	Leverage int    `json:"leverage"`
}

type accountSettings struct {
	MarginSettings []marginSetting `json:"margin_settings"`
}

type position struct {
	Symbol           string    `json:"symbol"`
	Side             string    `json:"side"`
	Amount           utils.Num `json:"amount"`
	EntryPrice       utils.Num `json:"entry_price"`
	Margin           utils.Num `json:"margin"`
	Funding          utils.Num `json:"funding"`
	Isolated         bool      `json:"isolated"`
	LiquidationPrice utils.Num `json:"liquidation_price"`
	CreatedAt        int64     `json:"created_at"`
	UpdatedAt        int64     `json:"updated_at"`
	ID               string    `json:"id"`
}

// openOrder is a row of GET /orders; histOrder a row of GET /orders/history; orderEvent a row of
// GET /orders/history_by_id (one per state change of the order).
type openOrder struct {
	OrderID         utils.Str `json:"order_id"`
	ClientOrderID   utils.Str `json:"client_order_id"`
	Symbol          string    `json:"symbol"`
	Side            string    `json:"side"`
	Price           utils.Num `json:"price"`
	InitialAmount   utils.Num `json:"initial_amount"`
	FilledAmount    utils.Num `json:"filled_amount"`
	CancelledAmount utils.Num `json:"cancelled_amount"`
	StopPrice       utils.Num `json:"stop_price"`
	OrderType       string    `json:"order_type"`
	ReduceOnly      bool      `json:"reduce_only"`
	OrderExpiry     int64     `json:"order_expiry"`
	CreatedAt       int64     `json:"created_at"`
	UpdatedAt       int64     `json:"updated_at"`
}

type histOrder struct {
	OrderID       utils.Str `json:"order_id"`
	ClientOrderID utils.Str `json:"client_order_id"`
	Symbol        string    `json:"symbol"`
	Side          string    `json:"side"`
	InitialPrice  utils.Num `json:"initial_price"`
	AveragePrice  utils.Num `json:"average_filled_price"`
	Amount        utils.Num `json:"amount"`
	FilledAmount  utils.Num `json:"filled_amount"`
	OrderStatus   string    `json:"order_status"`
	OrderType     string    `json:"order_type"`
	StopPrice     utils.Num `json:"stop_price"`
	ReduceOnly    bool      `json:"reduce_only"`
	Reason        utils.Str `json:"reason"`
	CreatedAt     int64     `json:"created_at"`
	UpdatedAt     int64     `json:"updated_at"`
}

type orderEvent struct {
	HistoryID       int64     `json:"history_id"`
	OrderID         utils.Str `json:"order_id"`
	ClientOrderID   utils.Str `json:"client_order_id"`
	Symbol          string    `json:"symbol"`
	Side            string    `json:"side"`
	Price           utils.Num `json:"price"`
	InitialAmount   utils.Num `json:"initial_amount"`
	FilledAmount    utils.Num `json:"filled_amount"`
	CancelledAmount utils.Num `json:"cancelled_amount"`
	EventType       string    `json:"event_type"`
	OrderType       string    `json:"order_type"`
	OrderStatus     string    `json:"order_status"`
	StopPrice       utils.Num `json:"stop_price"`
	ReduceOnly      bool      `json:"reduce_only"`
	CreatedAt       int64     `json:"created_at"`
}

type fill struct {
	HistoryID     int64     `json:"history_id"`
	OrderID       utils.Str `json:"order_id"`
	ClientOrderID utils.Str `json:"client_order_id"`
	Symbol        string    `json:"symbol"`
	Amount        utils.Num `json:"amount"`
	Price         utils.Num `json:"price"`
	EntryPrice    utils.Num `json:"entry_price"`
	Fee           utils.Num `json:"fee"`
	Pnl           utils.Num `json:"pnl"`
	EventType     string    `json:"event_type"`
	Side          string    `json:"side"`
	CreatedAt     int64     `json:"created_at"`
	Cause         string    `json:"cause"`
}

type fundingPaid struct {
	HistoryID int64     `json:"history_id"`
	Symbol    string    `json:"symbol"`
	Side      string    `json:"side"`
	Amount    utils.Num `json:"amount"`
	Payout    utils.Num `json:"payout"`
	Rate      utils.Num `json:"rate"`
	CreatedAt int64     `json:"created_at"`
}

// Stream payloads. Several single letter keys exist in both cases (t/T, i/I, b/B, a/A): every case that the
// exchange sends is declared, see candle.

type wsBBO struct {
	Symbol string    `json:"s"`
	ID     int64     `json:"i"`
	LI     int64     `json:"li"`
	Time   int64     `json:"t"`
	Bid    utils.Num `json:"b"`
	BidAmt utils.Num `json:"B"`
	Ask    utils.Num `json:"a"`
	AskAmt utils.Num `json:"A"`
}

type wsTrade struct {
	History int64     `json:"h"`
	Symbol  string    `json:"s"`
	Amount  utils.Num `json:"a"`
	Price   utils.Num `json:"p"`
	Side    string    `json:"d"`
	Cause   string    `json:"tc"`
	Time    int64     `json:"t"`
	LI      int64     `json:"li"`
}

type wsAccInfo struct {
	Equity   utils.Num `json:"ae"`
	Spend    utils.Num `json:"as"`
	Withdraw utils.Num `json:"aw"`
	Balance  utils.Num `json:"b"`
	Margin   utils.Num `json:"mu"`
	Time     int64     `json:"t"`
	Spot     []struct {
		Symbol   string    `json:"s"`
		Amount   utils.Num `json:"a"`
		Withdraw utils.Num `json:"aw"`
		Pending  utils.Num `json:"pb"`
	} `json:"sb"`
	// the stream reports a failure of the `full` mode in the data object
	Code int `json:"code"`
}

type wsPosition struct {
	Symbol    string    `json:"s"`
	Side      string    `json:"d"`
	Amount    utils.Num `json:"a"`
	Price     utils.Num `json:"p"`
	Margin    utils.Num `json:"m"`
	Funding   utils.Num `json:"f"`
	Isolated  bool      `json:"i"`
	Liq       utils.Num `json:"l"`
	Time      int64     `json:"t"`
	PositionD utils.Str `json:"I"`
	LI        int64     `json:"li"`
}

type wsOrder struct {
	ID          utils.Str `json:"i"`
	ClientID    utils.Str `json:"I"`
	Account     string    `json:"u"`
	Symbol      string    `json:"s"`
	Side        string    `json:"d"`
	AvgPrice    utils.Num `json:"p"`
	InitPrice   utils.Num `json:"ip"`
	LastPrice   utils.Num `json:"lp"`
	Amount      utils.Num `json:"a"`
	Filled      utils.Num `json:"f"`
	Event       string    `json:"oe"`
	Status      string    `json:"os"`
	Type        string    `json:"ot"`
	StopPrice   utils.Num `json:"sp"`
	TriggerType string    `json:"tp"`
	ReduceOnly  bool      `json:"r"`
	Created     int64     `json:"ct"`
	Updated     int64     `json:"ut"`
	LI          int64     `json:"li"`
}

type wsFill struct {
	History  int64     `json:"h"`
	OrderID  utils.Str `json:"i"`
	ClientID utils.Str `json:"I"`
	Symbol   string    `json:"s"`
	Price    utils.Num `json:"p"`
	Entry    utils.Num `json:"o"`
	Amount   utils.Num `json:"a"`
	Event    string    `json:"te"`
	Side     string    `json:"ts"`
	Cause    string    `json:"tc"`
	Fee      utils.Num `json:"f"`
	Pnl      utils.Num `json:"n"`
	Time     int64     `json:"t"`
	LI       int64     `json:"li"`
}
