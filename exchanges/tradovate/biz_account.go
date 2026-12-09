package tradovate

import (
	"math"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func sideOf(action string) string {
	if strings.EqualFold(action, "Sell") {
		return banexg.OdSideSell
	}
	return banexg.OdSideBuy
}

// currencyCode returns the code of a currency id (loading the currency list when it is not known yet).
func (a *acct) currencyCode(id int64) string {
	a.e.lock.Lock()
	code, ok := a.e.curs[id]
	a.e.lock.Unlock()
	if ok {
		return code
	}
	var list []Currency
	if a.call(MethodCurrencyList, nil, &list) == nil {
		a.e.lock.Lock()
		for _, c := range list {
			a.e.curs[c.ID] = strings.ToUpper(c.Name)
		}
		code, ok = a.e.curs[id]
		a.e.lock.Unlock()
	}
	if !ok {
		return "USD"
	}
	return code
}

// FetchBalance maps the cash balance snapshot of the trading account: Total is the net liquidation value,
// Used the initial margin, Free the rest.
func (e *Tradovate) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	acc, err := a.tradingAccount()
	if err != nil {
		return nil, err
	}
	var snap Snapshot
	if err = a.call(MethodCashSnapshot, map[string]interface{}{"accountId": acc.ID}, &snap); err != nil {
		return nil, err
	}
	var cash []CashBalance
	ccy := "USD"
	if err = a.call(MethodCashLDeps, map[string]interface{}{"masterids": str(acc.ID)}, &cash); err == nil && len(cash) > 0 {
		ccy = a.currencyCode(cash[0].CurrencyID)
	}
	total, used := snap.NetLiq, snap.InitialMargin
	free := total - used
	info := map[string]interface{}{"account": acc.Name, "totalCashValue": snap.TotalCashValue, "openPnL": snap.OpenPnL,
		"realizedPnL": snap.RealizedPnL, "maintenanceMargin": snap.MaintenanceMargin}
	return &banexg.Balances{TimeStamp: e.MilliSeconds(), Free: map[string]float64{ccy: free}, Used: map[string]float64{ccy: used},
		Total: map[string]float64{ccy: total}, Info: banexg.InfoOf(info),
		Assets: map[string]*banexg.Asset{ccy: {Code: ccy, Free: free, Used: used, Total: total, UPol: snap.OpenPnL,
			Equity: total, Margin: used}}}, nil
}

func (e *Tradovate) FetchAccountAccess(params map[string]interface{}) (*banexg.AccountAccess, *errs.Error) {
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	acc, err := a.tradingAccount()
	if err != nil {
		return nil, err
	}
	return &banexg.AccountAccess{TradeAllowed: acc.Active && !acc.Closed && !acc.Readonly, TradeKnown: true}, nil
}

// FetchPositions returns the open positions of the trading account. The unrealized pnl needs live prices and
// is not computed.
func (e *Tradovate) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	acc, err := a.tradingAccount()
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var rows []Position
	if err = a.call(MethodPositionLDeps, map[string]interface{}{"masterids": str(acc.ID)}, &rows); err != nil {
		return nil, err
	}
	res := make([]*banexg.Position, 0, len(rows))
	for i := range rows {
		p := &rows[i]
		if p.NetPos == 0 {
			continue
		}
		sym := e.symbolOf(p.ContractID)
		if len(symbols) > 0 && !slices.Contains(symbols, sym) {
			continue
		}
		cs := 1.0
		if m, err := e.GetMarket(sym); err == nil {
			cs = m.ContractSize
		}
		side := banexg.PosSideLong
		if p.NetPos < 0 {
			side = banexg.PosSideShort
		}
		n := math.Abs(p.NetPos)
		res = append(res, &banexg.Position{ID: str(p.ID), Symbol: sym, TimeStamp: ts(p.Timestamp), Side: side, Contracts: n,
			ContractSize: cs, EntryPrice: p.NetPrice, Notional: n * p.NetPrice * cs, MarginMode: "cross",
			Info: banexg.InfoOf(map[string]interface{}{"netPos": p.NetPos, "netPrice": p.NetPrice, "prevPos": p.PrevPos, "prevPrice": p.PrevPrice,
				"contractId": p.ContractID, "account": acc.Name})})
	}
	return res, nil
}

func (e *Tradovate) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

// orderData is an order with its latest version and fills.
type orderData struct {
	o     *Order
	v     *OrderVersion
	fills []Fill
}

// loadOrders reads the orders of the trading account with versions and fills. since filters by order time.
func (a *acct) loadOrders(since int64, orders []Order) ([]*orderData, *errs.Error) {
	if orders == nil {
		acc, err := a.tradingAccount()
		if err != nil {
			return nil, err
		}
		if err = a.call(MethodOrderLDeps, map[string]interface{}{"masterids": str(acc.ID)}, &orders); err != nil {
			return nil, err
		}
	}
	var res []*orderData
	var oids []int64
	byID := map[int64]*orderData{}
	for i := range orders {
		if ts(orders[i].Timestamp) < since {
			continue
		}
		d := &orderData{o: &orders[i]}
		res, oids, byID[orders[i].ID] = append(res, d), append(oids, orders[i].ID), d
	}
	for _, part := range chunk(oids, 100) {
		var vers []OrderVersion
		if err := a.call(MethodVersionLDeps, map[string]interface{}{"masterids": ids(part)}, &vers); err != nil {
			return nil, err
		}
		for i := range vers {
			if d := byID[vers[i].OrderID]; d != nil && (d.v == nil || vers[i].ID > d.v.ID) {
				d.v = &vers[i]
			}
		}
		var fills []Fill
		if err := a.call(MethodFillLDeps, map[string]interface{}{"masterids": ids(part)}, &fills); err != nil {
			return nil, err
		}
		for _, f := range fills {
			if d := byID[f.OrderID]; d != nil && f.Active {
				d.fills = append(d.fills, f)
			}
		}
	}
	return res, nil
}

func (e *Tradovate) orderOf(d *orderData) *banexg.Order {
	o, v := d.o, d.v
	if v == nil {
		v = &OrderVersion{}
	}
	sym := e.symbolOf(o.ContractID)
	var filled, cost float64
	var last int64
	for _, f := range d.fills {
		filled += f.Qty
		cost += f.Qty * f.Price
		last = max(last, ts(f.Timestamp))
	}
	status, ok := statusOut[o.OrdStatus]
	if !ok {
		status = banexg.OdStatusOpen
	}
	if status == banexg.OdStatusOpen && filled > 0 {
		status = banexg.OdStatusPartFilled
	}
	odType := typeOut[v.OrderType]
	if odType == "" {
		odType = strings.ToLower(v.OrderType)
	}
	avg := 0.0
	if filled > 0 {
		avg = cost / filled
	}
	t := ts(o.Timestamp)
	return &banexg.Order{ID: str(o.ID), ClientOrderID: o.ClOrdID, Timestamp: t, Datetime: fmtTime(t), LastTradeTimestamp: last,
		LastUpdateTimestamp: max(last, t), Status: status, Symbol: sym, Type: odType, TimeInForce: tifOut[v.TimeInForce], ExpireTime: ts(v.ExpireTime),
		Side: sideOf(o.Action), PositionSide: banexg.PosSideBoth, Price: v.Price, Average: avg, Amount: v.OrderQty, Filled: filled, Remaining: max(0, v.OrderQty-filled),
		TriggerPrice: v.StopPrice, StopPrice: v.StopPrice, Cost: cost, ReduceOnly: o.ReduceOnly,
		Info: banexg.InfoOf(map[string]interface{}{"order": o, "version": v})}
}

func (e *Tradovate) fetchOrderList(symbol string, since int64, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	list, err := a.loadOrders(since, nil)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for _, d := range list {
		if od := e.orderOf(d); symbol == "" || od.Symbol == symbol {
			res = append(res, od)
		}
	}
	return res, nil
}

// FetchOrders lists the orders of the account (symbol required), newest last.
func (e *Tradovate) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	res, err := e.fetchOrderList(symbol, since, params)
	if err != nil || limit <= 0 || len(res) <= limit {
		return res, err
	}
	return res[len(res)-limit:], nil
}

// FetchOpenOrders lists the working orders of one or all symbols.
func (e *Tradovate) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	all, err := e.fetchOrderList(symbol, since, params)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Order
	for _, o := range all {
		if o.Status == banexg.OdStatusOpen || o.Status == banexg.OdStatusPartFilled || o.Status == banexg.OdStatusCanceling {
			res = append(res, o)
		}
	}
	if limit > 0 && len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}

// FetchOrder reads one order by id.
func (e *Tradovate) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var o Order
	if err = a.call(MethodOrderItem, map[string]interface{}{"id": id}, &o); err != nil {
		return nil, err
	}
	list, err := a.loadOrders(0, []Order{o})
	if err != nil {
		return nil, err
	}
	return e.orderOf(list[0]), nil
}

func (e *Tradovate) fillToMyTrade(f *Fill, od *Order, cum cumFill) *banexg.MyTrade {
	sym := e.symbolOf(f.ContractID)
	t := ts(f.Timestamp)
	mt := &banexg.MyTrade{Trade: banexg.Trade{ID: str(f.ID), Symbol: sym, Side: sideOf(f.Action), Amount: f.Qty, Price: f.Price,
		Cost: f.Qty * f.Price, Order: str(f.OrderID), Timestamp: t}, Filled: cum.qty, State: "filled", PosSide: banexg.PosSideBoth,
		Info: banexg.InfoOf(map[string]interface{}{"fill": f})}
	if cum.qty > 0 {
		mt.Average = cum.cost / cum.qty
	}
	if od != nil {
		mt.ClientID, mt.ReduceOnly = od.ClOrdID, od.ReduceOnly
	}
	mt.Trade.Info = mt.Info
	return mt
}

// FetchMyTrades lists the fills of the account since the given time, ascending (limit counts from the oldest).
func (e *Tradovate) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	list, err := a.loadOrders(0, nil)
	if err != nil {
		return nil, err
	}
	var res []*banexg.MyTrade
	for _, d := range list {
		var cum cumFill
		for _, f := range d.fills { // fills of an order are in id order
			cum.qty, cum.cost = cum.qty+f.Qty, cum.cost+f.Qty*f.Price
			if ts(f.Timestamp) < since {
				continue
			}
			if mt := e.fillToMyTrade(&f, d.o, cum); symbol == "" || mt.Symbol == symbol {
				res = append(res, mt)
			}
		}
	}
	sortTrades(res)
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

func sortTrades(list []*banexg.MyTrade) {
	slices.SortStableFunc(list, func(x, y *banexg.MyTrade) int { return int(x.Timestamp - y.Timestamp) })
}
