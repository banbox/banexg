package lighter

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

type Lighter struct {
	*banexg.Exchange
	signers  utils.Cache[keySigner]  // secret -> keySigner
	l1Index  sync.Map                // lower case L1 address -> master account index
	nonces   sync.Map                // "account:keyIndex" -> *nonceState
	tokens   utils.Cache[*authEntry] // "account:keyIndex" -> *authEntry
	clientNo atomic.Uint64           // client order index counter
	fills    banexg.FillTracker
	books    bookStore
}

// nonceState caches the next nonce of one API key. Sends of one key are serialised by mu.
type nonceState struct {
	mu    sync.Mutex
	next  int64
	valid bool
}

type authEntry struct {
	token string
	exp   int64 // unix seconds
}

// market is an element of order_book_details / spot_order_book_details.
type market struct {
	Symbol           string    `json:"symbol"`
	MarketID         int64     `json:"market_id"`
	MarketType       string    `json:"market_type"`
	Status           string    `json:"status"`
	MinBaseAmount    utils.Num `json:"min_base_amount"`
	MinQuoteAmount   utils.Num `json:"min_quote_amount"`
	SizeDecimals     int       `json:"size_decimals"`
	PriceDecimals    int       `json:"price_decimals"`
	MinInitialMargin utils.Num `json:"min_initial_margin_fraction"`
	DefInitialMargin utils.Num `json:"default_initial_margin_fraction"`
	MaintMargin      utils.Num `json:"maintenance_margin_fraction"`
	MarkPrice        utils.Num `json:"mark_price"`
	IndexPrice       utils.Num `json:"index_price"`
	LastPrice        utils.Num `json:"last_trade_price"`
	DailyBaseVolume  utils.Num `json:"daily_base_token_volume"`
	DailyQuoteVolume utils.Num `json:"daily_quote_token_volume"`
	DailyLow         utils.Num `json:"daily_price_low"`
	DailyHigh        utils.Num `json:"daily_price_high"`
	DailyChange      utils.Num `json:"daily_price_change"`
	OpenInterest     utils.Num `json:"open_interest"`
}

type marketsRsp struct {
	Perps []*market `json:"order_book_details"`
	Spots []*market `json:"spot_order_book_details"`
}

type bookOrder struct {
	Price     utils.Num `json:"price"`
	Remaining utils.Num `json:"remaining_base_amount"`
}

type bookOrdersRsp struct {
	Asks []bookOrder `json:"asks"`
	Bids []bookOrder `json:"bids"`
}

type candle struct {
	T int64     `json:"t"`
	O utils.Num `json:"o"`
	H utils.Num `json:"h"`
	L utils.Num `json:"l"`
	C utils.Num `json:"c"`
	V utils.Num `json:"v"`
	Q utils.Num `json:"V"`
}

type fundingRateRow struct {
	MarketID int64     `json:"market_id"`
	Exchange string    `json:"exchange"`
	Rate     utils.Num `json:"rate"`
}

type fundingRow struct {
	Timestamp int64     `json:"timestamp"` // seconds
	Rate      utils.Num `json:"rate"`      // percent per hour, unsigned
	Direction string    `json:"direction"` // who pays: long or short
}

// position is an element of account.positions and of the account_all ws channel.
type position struct {
	MarketID    int64     `json:"market_id"`
	Sign        int       `json:"sign"`
	Position    utils.Num `json:"position"`
	AvgEntry    utils.Num `json:"avg_entry_price"`
	Value       utils.Num `json:"position_value"`
	Unrealized  utils.Num `json:"unrealized_pnl"`
	Liquidation utils.Num `json:"liquidation_price"`
	IMF         utils.Num `json:"initial_margin_fraction"` // percent
	MarginMode  int       `json:"margin_mode"`
	Allocated   utils.Num `json:"allocated_margin"`
}

type asset struct {
	Symbol  string    `json:"symbol"`
	Balance utils.Num `json:"balance"`
	Locked  utils.Num `json:"locked_balance"`
}

type account struct {
	Index        int64      `json:"index"`
	L1Address    string     `json:"l1_address"`
	Collateral   utils.Num  `json:"collateral"`
	Available    utils.Num  `json:"available_balance"`
	Positions    []position `json:"positions"`
	Assets       []asset    `json:"assets"`
	TransactionT int64      `json:"transaction_time"`
}

type accountRsp struct {
	Accounts []account `json:"accounts"`
}

// order is an element of accountActiveOrders / accountInactiveOrders and of account_all_orders.
type order struct {
	OrderIndex   utils.Str `json:"order_index"`
	ClientIndex  utils.Str `json:"client_order_index"`
	MarketIndex  int64     `json:"market_index"`
	InitialBase  utils.Num `json:"initial_base_amount"`
	Remaining    utils.Num `json:"remaining_base_amount"`
	Filled       utils.Num `json:"filled_base_amount"`
	FilledQuote  utils.Num `json:"filled_quote_amount"`
	Price        utils.Num `json:"price"`
	IsAsk        bool      `json:"is_ask"`
	Type         string    `json:"type"`
	TimeInForce  string    `json:"time_in_force"`
	ReduceOnly   bool      `json:"reduce_only"`
	TriggerPrice utils.Num `json:"trigger_price"`
	Status       string    `json:"status"`
	CreatedAt    int64     `json:"created_at"`
	UpdatedAt    int64     `json:"updated_at"`
	Timestamp    int64     `json:"timestamp"`
}

type ordersRsp struct {
	Orders     []json.RawMessage `json:"orders"`
	NextCursor string            `json:"next_cursor"`
}

type tradeRow struct {
	TradeID    utils.Str `json:"trade_id_str"`
	MarketID   int64     `json:"market_id"`
	Size       utils.Num `json:"size"`
	Price      utils.Num `json:"price"`
	USD        utils.Num `json:"usd_amount"`
	AskID      utils.Str `json:"ask_id_str"`
	BidID      utils.Str `json:"bid_id_str"`
	AskClient  utils.Str `json:"ask_client_id_str"`
	BidClient  utils.Str `json:"bid_client_id_str"`
	AskAccount int64     `json:"ask_account_id"`
	BidAccount int64     `json:"bid_account_id"`
	IsMakerAsk bool      `json:"is_maker_ask"`
	Timestamp  int64     `json:"timestamp"` // ms
	TakerFee   utils.Num `json:"taker_fee"` // millionths of the usd amount
	MakerFee   utils.Num `json:"maker_fee"`
	Type       string    `json:"type"`
}

type tradesRsp struct {
	Trades     []json.RawMessage `json:"trades"`
	NextCursor string            `json:"next_cursor"`
}

type sendTxRsp struct {
	Code   int    `json:"code"`
	TxHash string `json:"tx_hash"`
}

type nonceRsp struct {
	Nonce int64 `json:"nonce"`
}
