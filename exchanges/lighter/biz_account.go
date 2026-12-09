package lighter

import (
	"encoding/json"
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Lighter) fetchAccount(a *acctCtx) (*account, *banexg.Info, *errs.Error) {
	raw, err := e.RequestData("FetchAccount", MethodAccount, map[string]interface{}{"by": "index", "value": a.index})
	if err != nil {
		return nil, nil, err
	}
	var rsp accountRsp
	if err = decode(raw, &rsp); err != nil {
		return nil, nil, err
	}
	if len(rsp.Accounts) == 0 {
		return nil, nil, errs.NewMsg(errs.CodeAccKeyError, "account %d not found", a.index)
	}
	var info struct {
		Accounts []json.RawMessage `json:"accounts"`
	}
	_ = json.Unmarshal(raw, &info)
	return &rsp.Accounts[0], banexg.NewInfo(info.Accounts[0]), nil
}

// FetchBalance returns the USDC margin account (linear, default) or the spot assets (ParamMarket spot).
func (e *Lighter) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	mt, err := e.marketTypeOf(args, nil)
	if err != nil {
		return nil, err
	}
	a, err := e.account(args, false)
	if err != nil {
		return nil, err
	}
	acc, info, err := e.fetchAccount(a)
	if err != nil {
		return nil, err
	}
	bal := parseBalance(acc, mt, e.MilliSeconds(), info)
	if ac, err := e.GetAccount(a.name); err == nil {
		ac.LockBalance.Lock()
		ac.MarBalances[mt] = bal
		ac.LockBalance.Unlock()
	}
	return bal, nil
}

func newBalances(ts int64, info *banexg.Info) *banexg.Balances {
	return &banexg.Balances{TimeStamp: ts, Free: map[string]float64{}, Used: map[string]float64{}, Total: map[string]float64{},
		Assets: map[string]*banexg.Asset{}, Info: info}
}

func putAsset(b *banexg.Balances, code string, total, free, upl float64) {
	b.Free[code], b.Total[code], b.Used[code] = free, total, total-free
	b.Assets[code] = &banexg.Asset{Code: code, Free: free, Used: total - free, Total: total, UPol: upl}
}

func parseBalance(acc *account, marketType string, ts int64, info *banexg.Info) *banexg.Balances {
	b := newBalances(ts, info)
	if marketType == banexg.MarketSpot {
		for _, as := range acc.Assets {
			putAsset(b, as.Symbol, fnum(as.Balance), fnum(as.Balance)-fnum(as.Locked), 0)
		}
		return b
	}
	upl := 0.0
	for _, p := range acc.Positions {
		upl += fnum(p.Unrealized)
	}
	putAsset(b, usdc, fnum(acc.Collateral), fnum(acc.Available), upl)
	return b
}

func (e *Lighter) parsePosition(p *position, info *banexg.Info, ts int64) *banexg.Position {
	m := e.marketByID(p.MarketID)
	size := math.Abs(fnum(p.Position))
	if m == nil || size == 0 {
		return nil
	}
	side := banexg.PosSideLong
	if p.Sign < 0 {
		side = banexg.PosSideShort
	}
	imf := fnum(p.IMF) // percent
	pos := &banexg.Position{
		ID: itoa(p.MarketID), Symbol: m.Symbol, TimeStamp: ts, Side: side, Contracts: size, ContractSize: 1,
		EntryPrice: fnum(p.AvgEntry), Notional: math.Abs(fnum(p.Value)), UnrealizedPnl: fnum(p.Unrealized),
		LiquidationPrice: fnum(p.Liquidation), MarginMode: banexg.MarginCross, Info: info,
	}
	pos.MarkPrice = pos.Notional / size
	if imf > 0 {
		pos.Leverage = int(math.Round(100 / imf))
		pos.InitialMarginPct = imf / 100
		pos.InitialMargin = pos.Notional * pos.InitialMarginPct
	}
	if mmf := float64(marketInfoInt(m, "mmf")); mmf > 0 {
		pos.MaintMarginPct = mmf / imfTick
		pos.MaintMargin = pos.Notional * pos.MaintMarginPct
	}
	if p.MarginMode == 1 {
		pos.MarginMode, pos.Isolated = banexg.MarginIsolated, true
		pos.Collateral = fnum(p.Allocated) + pos.UnrealizedPnl
	}
	if base := pos.EntryPrice * size; base > 0 {
		pos.Percentage = pos.UnrealizedPnl / base * 100
	}
	return pos
}

func (e *Lighter) cachePositions(a *acctCtx, list []*banexg.Position) {
	ac, err := e.GetAccount(a.name)
	if err != nil {
		return
	}
	ac.LockPos.Lock()
	ac.MarPositions[banexg.MarketLinear] = list
	ac.LockPos.Unlock()
	for _, p := range list {
		e.SetCurLeverage(a.name, p.Symbol, float64(p.Leverage))
	}
}

func (e *Lighter) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	a, err := e.account(args, false)
	if err != nil {
		return nil, err
	}
	acc, info, err := e.fetchAccount(a)
	if err != nil {
		return nil, err
	}
	var infos []*banexg.Info
	if rows, ok := info.Map()["positions"].([]interface{}); ok {
		for _, r := range rows {
			m, _ := r.(map[string]interface{})
			infos = append(infos, banexg.InfoOf(m))
		}
	}
	want := banexg.BuildSymbolSet(symbols)
	ts := e.MilliSeconds()
	res := make([]*banexg.Position, 0, len(acc.Positions))
	for i := range acc.Positions {
		var pinfo *banexg.Info
		if i < len(infos) {
			pinfo = infos[i]
		}
		p := e.parsePosition(&acc.Positions[i], pinfo, ts)
		if p == nil {
			continue
		}
		if _, ok := want[p.Symbol]; len(want) > 0 && !ok {
			continue
		}
		res = append(res, p)
	}
	if len(want) == 0 {
		e.cachePositions(a, res)
	}
	return res, nil
}

func (e *Lighter) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchAccountPositions(symbols, params)
}

// ---- orders ----

var statusMap = map[string]string{
	"in-progress": banexg.OdStatusOpen, "pending": banexg.OdStatusOpen, "open": banexg.OdStatusOpen,
	"filled": banexg.OdStatusFilled, "canceled": banexg.OdStatusCanceled, "canceled-expired": banexg.OdStatusExpired,
	"canceled-position-not-allowed": banexg.OdStatusRejected, "canceled-margin-not-allowed": banexg.OdStatusRejected,
	"canceled-invalid-balance": banexg.OdStatusRejected,
}

// mapStatus converts Lighter order status, as ccxt does: exchange-side cancellations (post-only cross, reduce-only,
// slippage, liquidity, self-trade, oco, child, liquidation) are "canceled"; position/margin/balance refusals are
// "rejected" (but "canceled" once something filled).
func mapStatus(status string, filled float64) string {
	st, ok := statusMap[status]
	if !ok {
		st = banexg.OdStatusCanceled
	}
	switch {
	case st == banexg.OdStatusRejected && filled > 0:
		return banexg.OdStatusCanceled
	case st == banexg.OdStatusOpen && filled > 0:
		return banexg.OdStatusPartFilled
	}
	return st
}

var orderTypeMap = map[string]string{
	"limit": banexg.OdTypeLimit, "market": banexg.OdTypeMarket, "stop-loss": banexg.OdTypeStopMarket,
	"stop-loss-limit": banexg.OdTypeStopLimit, "take-profit": banexg.OdTypeTakeProfitMarket,
	"take-profit-limit": banexg.OdTypeTakeProfitLimit,
}

var tifNames = map[string]string{"good-till-time": banexg.TimeInForceGTC, "immediate-or-cancel": banexg.TimeInForceIOC, "post-only": banexg.TimeInForcePO}

func (e *Lighter) parseOrder(o *order, info *banexg.Info) *banexg.Order {
	side := banexg.OdSideBuy
	if o.IsAsk {
		side = banexg.OdSideSell
	}
	odType := orderTypeMap[o.Type]
	if odType == "" {
		odType = o.Type
	}
	filled := fnum(o.Filled)
	od := &banexg.Order{
		Info: info, ID: string(o.OrderIndex), ClientOrderID: string(o.ClientIndex), Symbol: e.symbolOf(o.MarketIndex), Type: odType,
		Side: side, PositionSide: banexg.PosSideBoth, TimeInForce: tifNames[o.TimeInForce], Price: fnum(o.Price), Amount: fnum(o.InitialBase), Filled: filled,
		Remaining: fnum(o.Remaining), TriggerPrice: fnum(o.TriggerPrice), Cost: fnum(o.FilledQuote), ReduceOnly: o.ReduceOnly,
		PostOnly: o.TimeInForce == "post-only", Status: mapStatus(o.Status, filled),
		Timestamp: sec2ms(o.CreatedAt), LastUpdateTimestamp: sec2ms(firstNonZero(o.UpdatedAt, o.Timestamp)),
	}
	if filled > 0 {
		od.Average = od.Cost / filled
	}
	if od.Timestamp == 0 {
		od.Timestamp = od.LastUpdateTimestamp
	}
	if od.Timestamp > 0 {
		od.Datetime = utils.ISO8601(od.Timestamp)
	}
	if odType == banexg.OdTypeMarket {
		od.Price = od.Average
	}
	switch od.Type {
	case banexg.OdTypeStopMarket, banexg.OdTypeStopLimit:
		od.StopLossPrice = od.TriggerPrice
	case banexg.OdTypeTakeProfitMarket, banexg.OdTypeTakeProfitLimit:
		od.TakeProfitPrice = od.TriggerPrice
	}
	return od
}

func firstNonZero(a, b int64) int64 {
	if a != 0 {
		return a
	}
	return b
}

// sec2ms converts Lighter order times (unix seconds; some payloads already give ms) to ms.
func sec2ms(v int64) int64 {
	if v > 0 && v < 1e11 {
		return v * 1000
	}
	return v
}

// fetchOrderList reads one page-walk of accountActiveOrders (open=true) or accountInactiveOrders.
func (e *Lighter) fetchOrderList(args map[string]interface{}, a *acctCtx, marketID int64, open bool, since int64, limit int) ([]*banexg.Order, *errs.Error) {
	method := MethodInactiveOrders
	if open {
		method = MethodActiveOrders
	}
	res := make([]*banexg.Order, 0)
	cursor := ""
	for len(res) < limit || limit <= 0 {
		q := map[string]interface{}{"account_index": a.index, banexg.ParamAccount: a.name, ParamAccountIndex: a.index, ParamApiKeyIndex: a.keyIdx}
		if marketID >= 0 {
			q["market_id"] = marketID
		}
		if !open {
			q["limit"] = 100
			if cursor != "" {
				q["cursor"] = cursor
			}
		}
		raw, err := e.RequestData("FetchOrders", method, q)
		if err != nil {
			return nil, err
		}
		var rsp ordersRsp
		if err = decode(raw, &rsp); err != nil {
			return nil, err
		}
		items, infos, err := utils.DecodeRows[order](rsp.Orders)
		if err != nil {
			return nil, err
		}
		stop := false
		for i, o := range items {
			od := e.parseOrder(o, infos[i])
			if since > 0 && od.Timestamp < since {
				stop = true // inactive orders arrive newest first
				continue
			}
			res = append(res, od)
		}
		if open || stop || rsp.NextCursor == "" || rsp.NextCursor == cursor || len(rsp.Orders) == 0 {
			break
		}
		cursor = rsp.NextCursor
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

// orderScope resolves the account and the market id filter (-1 for all markets) of an order query.
func (e *Lighter) orderScope(symbol string, params map[string]interface{}) (map[string]interface{}, *acctCtx, int64, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, nil, 0, err
	}
	mid := int64(-1)
	if symbol != "" {
		m, err := e.GetArgsMarket(symbol, args)
		if err != nil {
			return nil, nil, 0, err
		}
		mid = marketIndex(m)
	}
	a, err := e.account(args, true)
	return args, a, mid, err
}

func (e *Lighter) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, a, mid, err := e.orderScope(symbol, params)
	if err != nil {
		return nil, err
	}
	if mid >= 0 {
		return e.fetchOrderList(args, a, mid, true, since, limit)
	}
	// the endpoint needs a market; with no symbol walk every market that is active
	return e.openOrdersAllMarkets(args, a, since, limit)
}

func (e *Lighter) openOrdersAllMarkets(args map[string]interface{}, a *acctCtx, since int64, limit int) ([]*banexg.Order, *errs.Error) {
	res := make([]*banexg.Order, 0)
	for _, m := range e.GetCurMarkets() {
		if !m.Active {
			continue
		}
		list, err := e.fetchOrderList(args, a, marketIndex(m), true, since, 0)
		if err != nil {
			return nil, err
		}
		res = append(res, list...)
		if limit > 0 && len(res) >= limit {
			return res[:limit], nil
		}
	}
	return res, nil
}

// FetchOrders returns finished orders (accountInactiveOrders, newest first) plus the open ones.
func (e *Lighter) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args, a, mid, err := e.orderScope(symbol, params)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	res, err := e.fetchOrderList(args, a, mid, false, since, limit)
	if err != nil {
		return nil, err
	}
	if mid >= 0 {
		open, err := e.fetchOrderList(args, a, mid, true, since, 0)
		if err != nil {
			return nil, err
		}
		res = append(open, res...)
	}
	return res, nil
}

// FetchOrder finds one order by order index or client order index among open then finished orders.
func (e *Lighter) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol required")
	}
	if id == "" {
		id = utils.GetMapVal(params, banexg.ParamClientOrderId, "")
	}
	args, a, mid, err := e.orderScope(symbol, params)
	if err != nil {
		return nil, err
	}
	for _, open := range []bool{true, false} {
		list, err := e.fetchOrderList(args, a, mid, open, 0, 100)
		if err != nil {
			return nil, err
		}
		for _, od := range list {
			if od.ID == id || od.ClientOrderID == id {
				return od, nil
			}
		}
	}
	return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found for %s", id, symbol)
}

// ---- my trades ----

// FetchMyTrades lists account fills (newest first walked, returned oldest first). Fee is the account's own side.
func (e *Lighter) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args, a, mid, err := e.orderScope(symbol, params)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	until := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	res := make([]*banexg.MyTrade, 0, limit)
	cursor := ""
	for len(res) < limit {
		q := map[string]interface{}{"account_index": a.index, "sort_by": "timestamp", "sort_dir": "desc", "limit": 100,
			banexg.ParamAccount: a.name, ParamAccountIndex: a.index, ParamApiKeyIndex: a.keyIdx}
		if mid >= 0 {
			q["market_id"] = mid
		}
		if cursor != "" {
			q["cursor"] = cursor
		}
		raw, err := e.RequestData(banexg.ApiFetchMyTrades, MethodTrades, q)
		if err != nil {
			return nil, err
		}
		var rsp tradesRsp
		if err = decode(raw, &rsp); err != nil {
			return nil, err
		}
		items, infos, err := utils.DecodeRows[tradeRow](rsp.Trades)
		if err != nil {
			return nil, err
		}
		stop := false
		for i, t := range items {
			if until > 0 && t.Timestamp > until {
				continue
			}
			if t.Timestamp < since {
				stop = true
				continue
			}
			if mt := e.parseMyTrade(t, a.index, infos[i]); mt != nil && len(res) < limit {
				res = append(res, mt)
			}
		}
		if stop || rsp.NextCursor == "" || rsp.NextCursor == cursor || len(rsp.Trades) == 0 {
			break
		}
		cursor = rsp.NextCursor
	}
	for i, j := 0, len(res)-1; i < j; i, j = i+1, j-1 {
		res[i], res[j] = res[j], res[i]
	}
	return res, nil
}

// parseMyTrade builds the account's side of a trade; fees are millionths of the notional.
func (e *Lighter) parseMyTrade(t *tradeRow, account int64, info *banexg.Info) *banexg.MyTrade {
	isAsk := t.AskAccount == account
	if !isAsk && t.BidAccount != account {
		return nil
	}
	maker := isAsk == t.IsMakerAsk
	rate := fnum(t.TakerFee)
	if maker {
		rate = fnum(t.MakerFee)
	}
	side, orderID, clientID := banexg.OdSideBuy, string(t.BidID), string(t.BidClient)
	if isAsk {
		side, orderID, clientID = banexg.OdSideSell, string(t.AskID), string(t.AskClient)
	}
	amount, price := fnum(t.Size), fnum(t.Price)
	cost := fnum(t.USD)
	if cost == 0 {
		cost = amount * price
	}
	fee := &banexg.Fee{IsMaker: maker, Currency: usdc, Cost: cost * rate / 1e6, Rate: rate / 1e6}
	fee.QuoteCost = fee.Cost
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: string(t.TradeID), Symbol: e.symbolOf(t.MarketID), Side: side, Amount: amount, Price: price, Cost: cost,
			Order: orderID, Timestamp: t.Timestamp, Maker: maker, Fee: fee, Info: info},
		ClientID: clientID, Average: price, PosSide: banexg.PosSideBoth, Info: info,
	}
}

// ---- helpers ----
