package hyperliquid

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// userFields builds the common {user, dex} fields of account info queries.
func (e *Hyperliquid) userFields(args map[string]interface{}) (map[string]interface{}, *errs.Error) {
	addr, err := e.queryAddr(args)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"user": addr}, nil
}

func (e *Hyperliquid) fetchPerpState(args map[string]interface{}) (*clearinghouseState, *errs.Error) {
	fields, err := e.userFields(args)
	if err != nil {
		return nil, err
	}
	fields["dex"] = utils.GetMapVal(args, ParamDex, "")
	var st clearinghouseState
	if err := e.info("clearinghouseState", false, fields, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// FetchBalance returns perp margin account equity (USDC) for contract market types and spot token balances
// for spot. Under unified-account / portfolio-margin modes the perp summary is empty and collateral
// shows up in the spot balances.
func (e *Hyperliquid) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := paramsCopy(params)
	mt, err := e.marketTypeOf(args, nil)
	if err != nil {
		return nil, err
	}
	var bal *banexg.Balances
	if mt == banexg.MarketSpot || e.collateralInSpot(args) {
		fields, err := e.userFields(args)
		if err != nil {
			return nil, err
		}
		var st spotState
		if err := e.info("spotClearinghouseState", false, fields, &st); err != nil {
			return nil, err
		}
		bal = parseSpotBalances(&st, e.MilliSeconds())
	} else {
		st, err := e.fetchPerpState(args)
		if err != nil {
			return nil, err
		}
		bal = parsePerpBalance(st)
	}
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockBalance != nil {
		acc.LockBalance.Lock()
		acc.MarBalances[mt] = bal
		acc.LockBalance.Unlock()
	}
	return bal, nil
}

// collateralInSpot reports whether the account uses unified-account / portfolio-margin abstraction, where
// perp collateral lives in the spot balances and clearinghouseState shows no account value (as ccxt does).
// A failed query is treated as a standard account.
func (e *Hyperliquid) collateralInSpot(args map[string]interface{}) bool {
	if utils.GetMapVal(args, ParamDex, "") != "" {
		return false
	}
	fields, err := e.userFields(args)
	if err != nil {
		return false
	}
	var mode string
	if e.info("userAbstraction", false, fields, &mode) != nil {
		return false
	}
	return mode == "unifiedAccount" || mode == "portfolioMargin"
}

func parseSpotBalances(st *spotState, ts int64) *banexg.Balances {
	res := &banexg.Balances{TimeStamp: ts, Assets: map[string]*banexg.Asset{}}
	for _, b := range st.Balances {
		total, hold := pf(b.Total), pf(b.Hold)
		res.Assets[b.Coin] = &banexg.Asset{Code: b.Coin, Total: total, Used: hold, Free: total - hold}
	}
	return res.Init()
}

func parsePerpBalance(st *clearinghouseState) *banexg.Balances {
	total, used := pf(st.MarginSummary.AccountValue), pf(st.MarginSummary.TotalMarginUsed)
	upnl := 0.0
	for _, p := range st.AssetPositions {
		upnl += pf(p.Position.UnrealizedPnl)
	}
	res := &banexg.Balances{
		TimeStamp: st.Time, Info: banexg.InfoOf(map[string]interface{}{"withdrawable": st.Withdrawable, "totalNtlPos": st.MarginSummary.TotalNtlPos}),
		Assets: map[string]*banexg.Asset{usdc: {Code: usdc, Total: total, Used: used, Free: math.Max(total-used, 0), UPol: upnl}},
	}
	return res.Init()
}

// FetchPositions returns open perp positions of the account (or vault). params: ParamDex.
func (e *Hyperliquid) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	st, err := e.fetchPerpState(args)
	if err != nil {
		return nil, err
	}
	list := e.parsePositions(st)
	if len(symbols) > 0 {
		list = slices.DeleteFunc(list, func(p *banexg.Position) bool { return !slices.Contains(symbols, p.Symbol) })
	}
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockPos != nil {
		acc.LockPos.Lock()
		acc.MarPositions[banexg.MarketLinear] = list
		acc.LockPos.Unlock()
	}
	return list, nil
}

func (e *Hyperliquid) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

func (e *Hyperliquid) parsePositions(st *clearinghouseState) []*banexg.Position {
	res := make([]*banexg.Position, 0, len(st.AssetPositions))
	for _, ap := range st.AssetPositions {
		p := &ap.Position
		szi := pf(p.Szi)
		if szi == 0 {
			continue
		}
		symbol, market := p.Coin, e.MarketByID(p.Coin, "")
		if market != nil {
			symbol = market.Symbol
		}
		notional := math.Abs(pf(p.PositionValue))
		pos := &banexg.Position{
			ID: p.Coin, Symbol: symbol, TimeStamp: st.Time, Side: banexg.PosSideLong, Contracts: math.Abs(szi), ContractSize: 1,
			EntryPrice: pf(p.EntryPx), Notional: notional, Leverage: p.Leverage.Value, InitialMargin: pf(p.MarginUsed),
			Collateral: pf(p.MarginUsed) + pf(p.UnrealizedPnl), UnrealizedPnl: pf(p.UnrealizedPnl),
			LiquidationPrice: pf(p.LiquidationPx), Percentage: pf(p.ReturnOnEquity) * 100,
			MarginMode: p.Leverage.Type, Isolated: p.Leverage.Type == banexg.MarginIsolated,
		}
		if szi < 0 {
			pos.Side = banexg.PosSideShort
		}
		if pos.Contracts > 0 {
			pos.MarkPrice = notional / pos.Contracts
		}
		if market != nil {
			pos.MaintMargin = maintMargin(market, notional)
			if notional > 0 {
				pos.MaintMarginPct = pos.MaintMargin / notional
			}
		}
		pos.Info = banexg.InfoOf(p)
		res = append(res, pos)
	}
	return res
}

var orderTypeMap = map[string]string{
	"Limit": banexg.OdTypeLimit, "Market": banexg.OdTypeMarket,
	"Stop Market": banexg.OdTypeStopMarket, "Stop Limit": banexg.OdTypeStopLimit,
	"Take Profit Market": banexg.OdTypeTakeProfitMarket, "Take Profit Limit": banexg.OdTypeTakeProfitLimit,
}

// mapOrderStatus maps the Hyperliquid order status (open, filled, canceled, triggered, rejected and
// the many *Canceled / *Rejected reasons) to the unified status.
func mapOrderStatus(s string) string {
	switch {
	case s == "open" || s == "triggered": // a triggered tp/sl is still working, it is not filled yet
		return banexg.OdStatusOpen
	case s == "filled":
		return banexg.OdStatusFilled
	case strings.HasSuffix(s, "Rejected") || s == "rejected":
		return banexg.OdStatusRejected
	}
	return banexg.OdStatusCanceled
}

func (e *Hyperliquid) parseOrder(o *hlOrder, status string, statusTS int64) *banexg.Order {
	amount := pf(o.OrigSz)
	if amount == 0 {
		amount = pf(o.Sz)
	}
	res := &banexg.Order{
		ID: itoa(o.Oid), ClientOrderID: o.Cloid, Symbol: e.SymbolByID(o.Coin, ""), Side: sideFromWire(o.Side),
		Type: orderTypeMap[o.OrderType], Price: pf(o.LimitPx), Amount: amount, Timestamp: o.Timestamp, PositionSide: banexg.PosSideBoth,
		LastUpdateTimestamp: statusTS, ReduceOnly: o.ReduceOnly, PostOnly: o.Tif == "Alo",
		Status: mapOrderStatus(status), Info: banexg.InfoOf(o),
	}
	if res.Type == "" {
		res.Type = banexg.OdTypeLimit
	}
	switch o.Tif {
	case "Gtc", "Ioc":
		res.TimeInForce = strings.ToUpper(o.Tif)
	case "Alo":
		res.TimeInForce = "PO"
	}
	if o.IsTrigger {
		res.TriggerPrice = pf(o.TriggerPx)
		switch {
		case strings.HasPrefix(o.OrderType, "Stop"):
			res.StopLossPrice = res.TriggerPrice
		case strings.HasPrefix(o.OrderType, "Take Profit"):
			res.TakeProfitPrice = res.TriggerPrice
		}
	}
	res.Remaining = pf(o.Sz)
	if res.Status == banexg.OdStatusFilled {
		res.Remaining = 0
	}
	res.Filled = utils.RoundTo(math.Max(amount-res.Remaining, 0), 8)
	if res.Status == banexg.OdStatusOpen && res.Filled > 0 {
		res.Status = banexg.OdStatusPartFilled
	}
	return res
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}

func (e *Hyperliquid) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	fields, err := e.userFields(args)
	if err != nil {
		return nil, err
	}
	fields["dex"] = utils.GetMapVal(args, ParamDex, "")
	var rows []hlOrder
	if err := e.info("frontendOpenOrders", false, fields, &rows); err != nil {
		return nil, err
	}
	orders := make([]*banexg.Order, 0, len(rows))
	for i := range rows {
		orders = append(orders, e.parseOrder(&rows[i], "open", rows[i].Timestamp))
	}
	orders = filterOrders(orders, symbol, since)
	if limit > 0 && len(orders) > limit {
		if utils.GetMapVal(args, banexg.ParamFullSnapshot, false) {
			return nil, errs.NewMsg(errs.CodeInvalidData, "open orders exceed limit %d", limit)
		}
		orders = orders[:limit]
	}
	return orders, nil
}

func filterOrders(orders []*banexg.Order, symbol string, since int64) []*banexg.Order {
	return slices.DeleteFunc(orders, func(o *banexg.Order) bool {
		return symbol != "" && o.Symbol != symbol || since > 0 && o.Timestamp < since
	})
}

// FetchOrders reads the latest 2000 historical orders (any status) of the account, oldest first.
func (e *Hyperliquid) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	fields, err := e.userFields(args)
	if err != nil {
		return nil, err
	}
	var rows []hlOrderStatus
	if err := e.info("historicalOrders", true, fields, &rows); err != nil {
		return nil, err
	}
	// historicalOrders may list one entry per status change of an order: keep the latest of each oid
	latest := make(map[int64]int, len(rows))
	for i := range rows {
		if j, ok := latest[rows[i].Order.Oid]; !ok || rows[i].StatusTimestamp > rows[j].StatusTimestamp {
			latest[rows[i].Order.Oid] = i
		}
	}
	orders := make([]*banexg.Order, 0, len(latest))
	for i := range rows {
		if latest[rows[i].Order.Oid] == i {
			orders = append(orders, e.parseOrder(&rows[i].Order, rows[i].Status, rows[i].StatusTimestamp))
		}
	}
	orders = filterOrders(orders, symbol, since)
	slices.SortStableFunc(orders, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	if limit > 0 && len(orders) > limit {
		orders = orders[len(orders)-limit:]
	}
	return orders, nil
}

// fetchOrderRaw queries orderStatus by oid or by client order id (0x + 32 hex).
func (e *Hyperliquid) fetchOrderRaw(id string, args map[string]interface{}) (*hlOrderStatus, *errs.Error) {
	if id == "" {
		id = utils.GetMapVal(args, banexg.ParamClientOrderId, "")
	}
	fields, err := e.userFields(args)
	if err != nil {
		return nil, err
	}
	fields["oid"] = orderRef(id)
	var rsp struct {
		Status string        `json:"status"`
		Order  hlOrderStatus `json:"order"`
	}
	if err := e.info("orderStatus", false, fields, &rsp); err != nil {
		return nil, err
	}
	if rsp.Status != "order" {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found", id)
	}
	return &rsp.Order, nil
}

// FetchOrder queries one order by oid or client order id. Average price and fee are filled from the
// account's fills since the order time when the order has executed.
func (e *Hyperliquid) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	cur, err := e.fetchOrderRaw(id, args)
	if err != nil {
		return nil, err
	}
	od := e.parseOrder(&cur.Order, cur.Status, cur.StatusTimestamp)
	if od.Filled > 0 {
		fields, err := e.userFields(args)
		if err != nil {
			return nil, err
		}
		fields["startTime"] = od.Timestamp
		var fills []hlFill
		if err := e.info("userFillsByTime", true, fields, &fills); err == nil {
			applyFills(od, fills, cur.Order.Oid)
		}
	}
	return od, nil
}

// orderRef is the oid query value: numeric ids as numbers, client order ids as strings.
func orderRef(id string) interface{} {
	if validCloid(id) {
		return id
	}
	n, err := json.Number(id).Int64()
	if err != nil {
		return id
	}
	return n
}

// applyFills sets average price, cost, fee and last trade time of the order from its fills.
func applyFills(od *banexg.Order, fills []hlFill, oid int64) {
	var sz, cost, fee float64
	for _, f := range fills {
		if f.Oid != oid {
			continue
		}
		s := pf(f.Sz)
		sz, cost, fee = sz+s, cost+s*pf(f.Px), fee+pf(f.Fee)
		od.LastTradeTimestamp = max(od.LastTradeTimestamp, f.Time)
		od.Fee = &banexg.Fee{Currency: f.FeeToken, Cost: 0, IsMaker: !f.Crossed}
	}
	if sz > 0 {
		od.Average, od.Cost, od.Filled = cost/sz, cost, sz
		od.Fee.Cost = fee
	}
}

// FetchIncomeHistory returns funding payments (inType "funding" / "FUNDING_FEE"), realized pnl
// ("REALIZED_PNL") and commissions ("COMMISSION") from user funding and fills. Empty inType returns all.
func (e *Hyperliquid) FetchIncomeHistory(inType string, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Income, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	fields, err := e.userFields(args)
	if err != nil {
		return nil, err
	}
	if end := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); end > 0 {
		fields["endTime"] = end
	}
	inType = strings.ToUpper(inType)
	if inType == "FUNDING" {
		inType = "FUNDING_FEE"
	}
	var res []*banexg.Income
	// each source is read forward until it alone can fill the page (or, without since, to its end)
	add := func(list *[]*banexg.Income, symbolID string, it *banexg.Income) {
		if symbol == "" || symbolID == symbol {
			it.Symbol = symbolID
			*list = append(*list, it)
		}
	}
	full := func(list []*banexg.Income) bool { return since > 0 && limit > 0 && len(list) >= limit }
	if inType == "" || inType == "FUNDING_FEE" {
		var funds []*banexg.Income
		err = pageByTime(e, "userFunding", fields, since, maxFundingPerReq, func(r *hlFunding) (int64, string) {
			return r.Time, r.Delta.Coin
		}, func(r *hlFunding) bool {
			add(&funds, e.SymbolByID(r.Delta.Coin, ""), &banexg.Income{IncomeType: "FUNDING_FEE", Income: pf(r.Delta.Usdc),
				Asset: usdc, Time: r.Time, TranID: r.Hash, Info: r.Delta.FundingRate})
			return full(funds)
		})
		if err != nil {
			return nil, err
		}
		res = funds
	}
	if inType == "" || inType == "REALIZED_PNL" || inType == "COMMISSION" {
		var fills []*banexg.Income
		err = pageByTime(e, "userFillsByTime", fields, since, maxFillsPerReq, func(r *hlFill) (int64, string) {
			return r.Time, itoa(r.Tid)
		}, func(r *hlFill) bool {
			sym := e.SymbolByID(r.Coin, "")
			if pnl := pf(r.ClosedPnl); pnl != 0 && (inType == "" || inType == "REALIZED_PNL") {
				add(&fills, sym, &banexg.Income{IncomeType: "REALIZED_PNL", Income: pnl, Asset: usdc, Time: r.Time,
					TranID: r.Hash, TradeID: itoa(r.Tid)})
			}
			if fee := pf(r.Fee); fee != 0 && (inType == "" || inType == "COMMISSION") {
				add(&fills, sym, &banexg.Income{IncomeType: "COMMISSION", Income: -fee, Asset: r.FeeToken, Time: r.Time,
					TranID: r.Hash, TradeID: itoa(r.Tid)})
			}
			return full(fills)
		})
		if err != nil {
			return nil, err
		}
		res = append(res, fills...)
	}
	return banexg.PageIncomes(res, since, limit), nil
}

// pageByTime walks a time ranged info request forward from since: the venue returns at most pageSize rows from
// startTime, ascending, so the next request starts at the last time again and rows already seen (same key at the
// same time) are skipped. visit returns true once no later rows are needed.
func pageByTime[T any](e *Hyperliquid, typ string, fields map[string]interface{}, since int64, pageSize int,
	key func(*T) (int64, string), visit func(*T) bool) *errs.Error {
	req := utils.SafeParams(fields)
	start := max(since, 0)
	seen := map[string]bool{}
	for {
		req["startTime"] = start
		var rows []T
		if err := e.info(typ, true, req, &rows); err != nil {
			return err
		}
		fresh, done := 0, false
		for i := range rows {
			ts, id := key(&rows[i])
			id = strconv.FormatInt(ts, 10) + "|" + id
			if seen[id] {
				continue
			}
			seen[id] = true
			fresh++
			start = max(start, ts)
			done = visit(&rows[i]) || done
		}
		if done || len(rows) < pageSize || fresh == 0 {
			return nil
		}
	}
}

const maxFundingPerReq = 500

const maxFillsPerReq = 2000

var _ banexg.MyTradesFetcher = (*Hyperliquid)(nil)

// FetchMyTrades returns account fills (userFillsByTime) from since (params ParamUntil as end), ascending.
// Pages by time, 2000 fills per request; only the 10000 most recent fills are available. symbol is optional.
// Filled is the cumulative size of the order among the returned fills; State is left empty.
func (e *Hyperliquid) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := paramsCopy(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	fields, err := e.userFields(args)
	if err != nil {
		return nil, err
	}
	if end := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); end > 0 {
		fields["endTime"] = end
	}
	seen := map[int64]bool{}
	cums := map[int64]float64{}
	var res []*banexg.MyTrade
	start := max(since, 0)
	for limit <= 0 || len(res) < limit {
		fields["startTime"] = start
		var rows []hlFill
		if err := e.info("userFillsByTime", true, fields, &rows); err != nil {
			return nil, err
		}
		slices.SortStableFunc(rows, func(a, b hlFill) int { return int(a.Time - b.Time) })
		fresh := 0
		for i := range rows {
			f := &rows[i]
			if seen[f.Tid] {
				continue
			}
			seen[f.Tid] = true
			fresh++
			m := e.MarketByID(f.Coin, "")
			if m == nil || symbol != "" && m.Symbol != symbol {
				continue
			}
			cums[f.Oid] = utils.RoundTo(cums[f.Oid]+pf(f.Sz), 8)
			res = append(res, fillToMyTrade(f, m.Symbol, cums[f.Oid], ""))
		}
		if len(rows) < maxFillsPerReq || fresh == 0 {
			break
		}
		start = rows[len(rows)-1].Time // same-ms fills are deduped by tid
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}
