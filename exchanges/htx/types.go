package htx

import (
	"sync"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
)

type HTX struct {
	*banexg.Exchange
	lockAcc sync.Mutex
	spotIDs map[string]string // credential account name -> spot account-id

	fills    banexg.FillTracker
	progress banexg.FillProgress // cumulative fill of the spot orders seen on trade.clearing
}

// SpotSymbol is an item of /v1/settings/common/market-symbols.
type SpotSymbol struct {
	Symbol  string    `json:"symbol"`
	State   string    `json:"state"`
	Base    string    `json:"bc"`
	Quote   string    `json:"qc"`
	PricePr int       `json:"pp"`
	AmtPr   int       `json:"ap"`
	MinAmt  utils.Num `json:"minoa"`
	MaxAmt  utils.Num `json:"maxoa"`
	MinVal  utils.Num `json:"minov"`
	LimMin  utils.Num `json:"lominoa"`
	LimMax  utils.Num `json:"lomaxoa"`
}

// LinContract is an item of /linear-swap-api/v1/swap_contract_info.
type LinContract struct {
	Symbol       string    `json:"symbol"`
	ContractCode string    `json:"contract_code"`
	ContractSize utils.Num `json:"contract_size"`
	PriceTick    utils.Num `json:"price_tick"`
	Status       int       `json:"contract_status"`
	CreateDate   string    `json:"create_date"`
	ContractType string    `json:"contract_type"`
}

type spotTicker struct {
	Symbol  string    `json:"symbol"`
	Open    utils.Num `json:"open"`
	High    utils.Num `json:"high"`
	Low     utils.Num `json:"low"`
	Close   utils.Num `json:"close"`
	Amount  utils.Num `json:"amount"`
	Vol     utils.Num `json:"vol"`
	Bid     utils.Num `json:"bid"`
	BidSize utils.Num `json:"bidSize"`
	Ask     utils.Num `json:"ask"`
	AskSize utils.Num `json:"askSize"`
}

type linTicker struct {
	Code    string      `json:"contract_code"`
	Ts      int64       `json:"ts"`
	Ask     []utils.Num `json:"ask"`
	Bid     []utils.Num `json:"bid"`
	Open    utils.Num   `json:"open"`
	Close   utils.Num   `json:"close"`
	High    utils.Num   `json:"high"`
	Low     utils.Num   `json:"low"`
	Amount  utils.Num   `json:"amount"` // 24h volume in base coin
	Vol     utils.Num   `json:"vol"`    // 24h turnover in quote currency
	NumCont utils.Num   `json:"number_of"`
}

type kline struct {
	Id     int64     `json:"id"`
	Open   utils.Num `json:"open"`
	Close  utils.Num `json:"close"`
	High   utils.Num `json:"high"`
	Low    utils.Num `json:"low"`
	Amount utils.Num `json:"amount"`
	Vol    utils.Num `json:"vol"`
	Count  utils.Num `json:"count"`
	Turn   utils.Num `json:"trade_turnover"` // contracts only: quote turnover
}

type depthTick struct {
	Ts   int64        `json:"ts"`
	Id   int64        `json:"id"`
	Ver  int64        `json:"version"`
	Bids [][2]float64 `json:"bids"`
	Asks [][2]float64 `json:"asks"`
}

type fundingItem struct {
	Code     string    `json:"contract_code"`
	Rate     utils.Num `json:"funding_rate"`
	Time     utils.Num `json:"funding_time"`
	NextTime utils.Num `json:"next_funding_time"`
}

type spotAccount struct {
	Id    utils.Str `json:"id"`
	Type  string    `json:"type"`
	State string    `json:"state"`
}

type spotBalance struct {
	List []struct {
		Currency string    `json:"currency"`
		Type     string    `json:"type"` // trade | frozen | loan | interest ...
		Balance  utils.Num `json:"balance"`
	} `json:"list"`
}

type linBalance struct {
	Details []struct {
		Currency  string    `json:"currency"`
		Equity    utils.Num `json:"equity"`
		Available utils.Num `json:"available"`
		IsoEquity utils.Num `json:"isolated_equity"`
		IsoAvail  utils.Num `json:"isolated_available"`
		ProfitUn  utils.Num `json:"profit_unreal"`
		IsoProfit utils.Num `json:"isolated_profit_unreal"`
		Updated   utils.Num `json:"updated_time"`
	} `json:"details"`
}

type linPosition struct {
	Code       string    `json:"contract_code"`
	PosSide    string    `json:"position_side"`
	Direction  string    `json:"direction"`
	MarginMode string    `json:"margin_mode"`
	OpenPrice  utils.Num `json:"open_avg_price"`
	Volume     utils.Num `json:"volume"`
	Lever      utils.Num `json:"lever_rate"`
	LiqPrice   utils.Num `json:"liquidation_price"`
	InitMargin utils.Num `json:"initial_margin"`
	MaintMar   utils.Num `json:"maintenance_margin"`
	Margin     utils.Num `json:"margin"`
	ProfitUn   utils.Num `json:"profit_unreal"`
	ProfitRate utils.Num `json:"profit_rate"`
	MarginRate utils.Num `json:"margin_rate"`
	MarkPrice  utils.Num `json:"mark_price"`
	LastPrice  utils.Num `json:"last_price"`
	Created    utils.Num `json:"created_time"`
	Updated    utils.Num `json:"updated_time"`
}

// spotOrder is a /v1/order/orders item (id is numeric, amounts are strings).
type spotOrder struct {
	Id         utils.Str `json:"id"`
	ClientId   string    `json:"client-order-id"`
	Symbol     string    `json:"symbol"`
	Type       string    `json:"type"`
	State      string    `json:"state"`
	Price      utils.Num `json:"price"`
	Amount     utils.Num `json:"amount"`
	FilledAmt  utils.Num `json:"filled-amount"`
	FilledCash utils.Num `json:"filled-cash-amount"`
	FilledFees utils.Num `json:"filled-fees"`
	Created    int64     `json:"created-at"`
	Finished   int64     `json:"finished-at"`
	Canceled   int64     `json:"canceled-at"`
	StopPrice  utils.Num `json:"stop-price"` // trigger (stop-limit) orders
	Operator   string    `json:"operator"`
}

type spotMatch struct {
	Id         utils.Str `json:"id"`
	OrderId    utils.Str `json:"order-id"`
	TradeId    utils.Str `json:"trade-id"`
	ClientId   string    `json:"client-order-id"`
	Symbol     string    `json:"symbol"`
	Type       string    `json:"type"`
	Price      utils.Num `json:"price"`
	FilledAmt  utils.Num `json:"filled-amount"`
	FilledFees utils.Num `json:"filled-fees"`
	FeeCurr    string    `json:"fee-currency"`
	Role       string    `json:"role"`
	Created    int64     `json:"created-at"`
}

// linOrder is a V5 order record. state is documented as a string but returned as a number by some builds.
type linOrder struct {
	Id         utils.Str `json:"order_id"`
	ClientId   utils.Str `json:"client_order_id"`
	Code       string    `json:"contract_code"`
	Side       string    `json:"side"`
	PosSide    string    `json:"position_side"`
	Type       string    `json:"type"`
	MarginMode string    `json:"margin_mode"`
	Price      utils.Num `json:"price"`
	Volume     utils.Num `json:"volume"`
	State      utils.Str `json:"state"`
	ReduceOnly utils.Str `json:"reduce_only"`
	Tif        string    `json:"time_in_force"`
	AvgPrice   utils.Num `json:"trade_avg_price"`
	TradeVol   utils.Num `json:"trade_volume"`
	TradeTurn  utils.Num `json:"trade_turnover"`
	FeeCurr    string    `json:"fee_currency"`
	Fee        utils.Num `json:"fee"`
	Created    utils.Num `json:"created_time"`
	Updated    utils.Num `json:"updated_time"`
}

// linAlgo is a V5 algo (trigger) order record; the trigger and order prices sit in type specific fields.
type linAlgo struct {
	Id           utils.Str `json:"id"`
	AlgoId       utils.Str `json:"algo_id"`
	ClientId     utils.Str `json:"algo_client_order_id"`
	Code         string    `json:"contract_code"`
	Side         string    `json:"side"`
	PosSide      string    `json:"position_side"`
	Type         string    `json:"type"` // trigger | tp | sl
	State        utils.Str `json:"state"`
	Volume       utils.Num `json:"volume"`
	Price        utils.Num `json:"price"`
	Tif          string    `json:"time_in_force"`
	ReduceOnly   utils.Str `json:"reduce_only"`
	TriggerPrice utils.Num `json:"trigger_price"`
	TpTrigger    utils.Num `json:"tp_trigger_price"`
	TpPrice      utils.Num `json:"tp_order_price"`
	SlTrigger    utils.Num `json:"sl_trigger_price"`
	SlPrice      utils.Num `json:"sl_order_price"`
	Created      utils.Num `json:"created_time"`
	Updated      utils.Num `json:"updated_time"`
}

// linFill is an item of /v5/trade/order/details.
type linFill struct {
	Id      utils.Str `json:"id"`
	TradeId utils.Str `json:"trade_id"`
	OrderId utils.Str `json:"order_id"`
	Client  utils.Str `json:"client_order_id"`
	Code    string    `json:"contract_code"`
	Side    string    `json:"side"`
	PosSide string    `json:"position_side"`
	Type    string    `json:"type"`
	Price   utils.Num `json:"trade_price"`
	Volume  utils.Num `json:"trade_volume"`
	Fee     utils.Num `json:"trade_fee"`
	FeeCurr string    `json:"fee_currency"`
	Role    string    `json:"role"`
	Created utils.Num `json:"created_time"`
}
