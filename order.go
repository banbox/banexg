package banexg

import (
	"fmt"
	"github.com/shopspring/decimal"
	"slices"
	"sort"
	"strings"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// DefaultTif is the time in force of an order that sets none: the option TimeInForce when configured, else DAY for
// stocks, ETFs and futures (their orders expire at the close) and GTC for everything else (crypto, forex, CFD, bonds).
func (e *Exchange) DefaultTif(m *Market) string {
	if _, set := e.Options[OptTimeInForce]; !set && m != nil {
		switch m.Asset {
		case AssetStock, AssetETF, AssetFuture:
			return TimeInForceDay
		}
	}
	return e.TimeInForce
}

// PopTif removes params[ParamTimeInForce] from args and returns it upper-cased, or DefaultTif(m) when absent.
func (e *Exchange) PopTif(args map[string]interface{}, m *Market) string {
	if tif := strings.ToUpper(utils.PopMapVal(args, ParamTimeInForce, "")); tif != "" {
		return tif
	}
	return e.DefaultTif(m)
}

// Order quantities and cost. Amount, Filled and Remaining (and Trade/MyTrade.Amount, Position.Contracts, order book
// sizes, ticker volumes) are in base-asset units for crypto spot and contract markets: the adapter converts to and
// from the venue's contracts with Market.ContractSize (SizeMul) on both the order and the response side; options
// follow this rule on every venue, coin-settled ones included, their price being the premium per base unit. Two
// exceptions keep the venue's unit, with Market.ContractSize telling what one unit is worth: inverse futures and
// swaps (Market.Inverse) count contracts whose face value is ContractSize in the quote currency, and lot-quoted
// instruments (Market.Asset set: futures, CFDs, shares, FX lots) count lots/shares/units, their notional being
// quantity x ContractSize x price. Cost is the quote-currency value of the fills, Filled x Average in
// that same unit: NO contract multiplier is added on top, so Cost/Filled is always the fill price and
// Cost-delta/Filled-delta the price of a partial fill (FillTracker relies on this). The notional of a lot-quoted
// market is Cost x SizeMul(market). Trade.Cost follows the same rule (Amount x Price). The exception is inverse
// futures and swaps: their Order/Trade/MyTrade Cost is the quote-currency face value of the fills,
// Filled x ContractSize (0 while nothing is filled), independent of the price; use banexg.FillCost. FillTracker
// therefore takes the price of an inverse fill from Average, not from Cost.
type Order struct {
	Info                *Info    `json:"info"`
	ID                  string   `json:"id"`
	ClientOrderID       string   `json:"clientOrderId"`
	Datetime            string   `json:"datetime"`
	Timestamp           int64    `json:"timestamp"`
	LastTradeTimestamp  int64    `json:"lastTradeTimestamp"`
	LastUpdateTimestamp int64    `json:"lastUpdateTimestamp"`
	Status              string   `json:"status"`
	Symbol              string   `json:"symbol"`
	Type                string   `json:"type"`
	TimeInForce         string   `json:"timeInForce"`
	PositionSide        string   `json:"positionSide"` // 双向持仓为PosSideLong/PosSideShort；单向（净持仓）模式统一为PosSideBoth
	Offset              string   `json:"offset"`       // 开平标志，OffsetOpen/OffsetClose/OffsetCloseToday/OffsetCloseYesterday，仅区分开平的期货场所填写
	Side                string   `json:"side"`
	Price               float64  `json:"price"`
	Average             float64  `json:"average"`
	Amount              float64  `json:"amount"`
	Filled              float64  `json:"filled"`
	Remaining           float64  `json:"remaining"`
	TriggerPrice        float64  `json:"triggerPrice"`
	StopPrice           float64  `json:"stopPrice"`
	TakeProfitPrice     float64  `json:"takeProfitPrice"`
	StopLossPrice       float64  `json:"stopLossPrice"`
	Cost                float64  `json:"cost"` // Filled x Average, see Order
	PostOnly            bool     `json:"postOnly"`
	ReduceOnly          bool     `json:"reduceOnly"`
	Session             string   `json:"session"`    // 订单可成交的时段范围，OrdSession*；空=只在常规时段
	ExpireTime          int64    `json:"expireTime"` // GTD订单的到期时间（UTC毫秒），0=无
	Trades              []*Trade `json:"trades"`
	Fee                 *Fee     `json:"fee"`
}

/*
MergeMyTrades
将WatchMyTrades收到的同Symbol+Order的交易，合并为Order
*/
func MergeMyTrades(trades []*MyTrade) (*Order, *errs.Error) {
	if len(trades) == 0 {
		return nil, nil
	}
	sort.Slice(trades, func(i, j int) bool {
		return trades[i].Timestamp < trades[j].Timestamp
	})
	first := trades[0]
	od := &Order{
		ID:                  first.Order,
		ClientOrderID:       first.ClientID,
		Datetime:            utils.ISO8601(first.Timestamp),
		Timestamp:           first.Timestamp,
		LastTradeTimestamp:  first.Timestamp,
		LastUpdateTimestamp: first.Timestamp,
		Status:              "",
		Symbol:              first.Symbol,
		Type:                first.Type,
		PositionSide:        first.PosSide,
		Side:                first.Side,
		Price:               first.Price,
		Average:             first.Average,
		Amount:              first.Amount,
		Filled:              first.Filled,
		Remaining:           0,
		Cost:                first.Cost,
		ReduceOnly:          first.ReduceOnly,
		Trades:              make([]*Trade, 0, len(trades)),
		Fee:                 &Fee{},
	}
	od.Trades = append(od.Trades, &first.Trade)
	var statusDone bool
	for _, trade := range trades[1:] {
		if trade.Amount == 0 {
			continue
		}
		if trade.Symbol != od.Symbol || trade.Order != od.ID || trade.Side != od.Side {
			msg := fmt.Sprintf("all trades to merge must be same pair, orderId, side, %s %s %s %s %s %s",
				trade.Symbol, od.Symbol, trade.Order, od.ID, trade.Side, od.Side)
			return nil, errs.NewMsg(errs.CodeParamInvalid, msg)
		}
		od.LastTradeTimestamp = trade.Timestamp
		od.LastUpdateTimestamp = trade.Timestamp
		od.Amount += trade.Amount
		od.Filled = trade.Filled
		od.Cost += trade.Cost
		od.Average = trade.Average
		od.Price = trade.Average
		od.ReduceOnly = od.ReduceOnly && trade.ReduceOnly
		od.Trades = append(od.Trades, &trade.Trade)
		if !statusDone {
			od.Status = trade.State
			statusDone = IsOrderDone(trade.State)
		}
	}

	fees := make([]*Fee, len(od.Trades))
	for i, trade := range od.Trades {
		fees[i] = trade.Fee
	}
	if fee := SumFees(fees); fee != nil {
		od.Fee = fee
	}
	if od.Average == 0 && od.Filled > 0 {
		od.Average = od.Cost / od.Filled
		od.Price = od.Average
	}
	return od, nil
}

// SumFees adds the fees of the executions of one order. A Fee holds one currency, so amounts of different
// currencies are never added: a mixed sum has an empty Currency and a zero Cost, and the caller reads the trades'
// own fees. QuoteCost is the total quote value, 0 when a charged execution has none. nil when there is no fee.
func SumFees(fees []*Fee) *Fee {
	var res *Fee
	var cost, quote decimal.Decimal
	currency, mixed, quoteKnown := "", false, true
	for _, fee := range fees {
		if fee == nil {
			continue
		}
		if res == nil {
			res = &Fee{Currency: fee.Currency}
		}
		res.IsMaker, res.Rate = fee.IsMaker, fee.Rate
		if fee.Cost == 0 {
			continue
		}
		if currency == "" {
			currency = fee.Currency
		}
		mixed = mixed || fee.Currency != currency
		quoteKnown = quoteKnown && fee.QuoteCost != 0
		cost = cost.Add(decimal.NewFromFloat(fee.Cost))
		quote = quote.Add(decimal.NewFromFloat(fee.QuoteCost))
	}
	if res == nil {
		return nil
	}
	if currency != "" {
		res.Currency = currency
	}
	if mixed {
		res.Currency = ""
	} else {
		res.Cost = cost.InexactFloat64()
	}
	if quoteKnown {
		res.QuoteCost = quote.InexactFloat64()
	}
	return res
}

func IsOrderDone(status string) bool {
	return status == OdStatusFilled || status == OdStatusCanceled || status == OdStatusExpired || status == OdStatusRejected
}

// ClipOrdersSince keeps the orders created at or after since (in place) and at most limit of them (limit <= 0: all).
func ClipOrdersSince(orders []*Order, since int64, limit int) []*Order {
	res := slices.DeleteFunc(orders, func(o *Order) bool { return o.Timestamp < since })
	return utils.Clip(res, false, limit)
}

// TifCode is the error code of a time in force a venue rejects: NotSupport for a TimeInForce* value, else ParamInvalid.
func TifCode(tif string) int {
	switch strings.ToUpper(tif) {
	case TimeInForceGTC, TimeInForceIOC, TimeInForceFOK, TimeInForceGTX, TimeInForceGTD, TimeInForcePO, TimeInForceDay:
		return errs.CodeNotSupport
	}
	return errs.CodeParamInvalid
}

// OrderNotFoundErr reclassifies the "data not found" answer (HTTP 404 or a venue's generic not-found code) of an
// order-scoped endpoint (fetch/cancel one order) as errs.CodeOrderNotFound, so every adapter reports a missing
// order with the same code. Other errors pass through unchanged.
func OrderNotFoundErr(err *errs.Error) *errs.Error {
	if err != nil && err.Code == errs.CodeDataNotFound {
		return errs.NewMsg(errs.CodeOrderNotFound, "%s", err.Message())
	}
	return err
}
