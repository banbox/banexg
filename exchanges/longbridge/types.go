package longbridge

import (
	"encoding/json"
	"sync"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
)

// Longbridge is the Longbridge OpenAPI adapter (HK / US / A-share quotes, HK / US stock trading).
type Longbridge struct {
	*banexg.Exchange
	tokLock  sync.Mutex // serializes token refresh
	connLock sync.Mutex
	conns    map[string]*lbConn // "quote|acc" / "trade|acc"
	quoteSub *subBook
	pushLock sync.Mutex
	tplLock  sync.Mutex
	periods  map[string]map[string][]pbMsg // account -> market -> daily session template (qcmdTradePeriod)
	fills    map[string]float64            // order id -> cumulative filled quantity seen on the trade push
}

// Order is an item of order/today, order/history, order detail and the trade push `data`.
type Order struct {
	OrderID          string    `json:"order_id"`
	Status           string    `json:"status"`
	StockName        string    `json:"stock_name"`
	Quantity         utils.Num `json:"quantity"`
	SubmittedQty     utils.Num `json:"submitted_quantity"` // push
	ExecutedQuantity utils.Num `json:"executed_quantity"`
	Price            utils.Num `json:"price"`
	SubmittedPrice   utils.Num `json:"submitted_price"` // push
	ExecutedPrice    utils.Num `json:"executed_price"`
	SubmittedAt      utils.Num `json:"submitted_at"`
	Side             string    `json:"side"`
	Symbol           string    `json:"symbol"`
	OrderType        string    `json:"order_type"`
	LastDone         utils.Num `json:"last_done"`
	LastPrice        utils.Num `json:"last_price"` // push
	TriggerPrice     utils.Num `json:"trigger_price"`
	Msg              string    `json:"msg"`
	TimeInForce      string    `json:"time_in_force"`
	UpdatedAt        utils.Num `json:"updated_at"`
	Currency         string    `json:"currency"`
	Remark           string    `json:"remark"`
	OutsideRth       string    `json:"outside_rth"`
	ExpireDate       string    `json:"expire_date"` // YYYY-MM-DD of a GTD order
}

func (o *Order) qty() float64 {
	if o.Quantity != 0 {
		return float64(o.Quantity)
	}
	return float64(o.SubmittedQty)
}

func (o *Order) price() float64 {
	if o.Price != 0 {
		return float64(o.Price)
	}
	return float64(o.SubmittedPrice)
}

type orderList struct {
	Orders  []json.RawMessage `json:"orders"`
	HasMore bool              `json:"has_more"`
}

type execution struct {
	OrderID    string    `json:"order_id"`
	TradeID    string    `json:"trade_id"`
	Symbol     string    `json:"symbol"`
	TradeDone  utils.Num `json:"trade_done_at"`
	Quantity   utils.Num `json:"quantity"`
	Price      utils.Num `json:"price"`
	Side       string    `json:"side"`
	TradesInfo json.RawMessage
}

type execList struct {
	Trades  []json.RawMessage `json:"trades"`
	HasMore bool              `json:"has_more"`
}

type accountList struct {
	List []struct {
		Currency  string    `json:"currency"` // the account currency of NetAssets and BuyPower
		NetAssets utils.Num `json:"net_assets"`
		BuyPower  utils.Num `json:"buy_power"`
		CashInfos []struct {
			Currency      string    `json:"currency"`
			AvailableCash utils.Num `json:"available_cash"`
			FrozenCash    utils.Num `json:"frozen_cash"`
		} `json:"cash_infos"`
	} `json:"list"`
}

type stockList struct {
	List []struct {
		StockInfo []json.RawMessage `json:"stock_info"`
	} `json:"list"`
}

type stockPos struct {
	Symbol    string    `json:"symbol"`
	Currency  string    `json:"currency"`
	Quantity  utils.Num `json:"quantity"`
	Available utils.Num `json:"available_quantity"` // can be negative
	CostPrice utils.Num `json:"cost_price"`
}
