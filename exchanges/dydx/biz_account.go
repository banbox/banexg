package dydx

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// ident is the on-chain identity of an account: the address, and the signing key unless the account is read-only.
type ident struct {
	name    string
	address string
	key     *key // nil: read-only
}

// identity resolves the credentials of an account: Secret signs (and defines the address), ApiKey (the address) alone
// gives read access.
func (e *Dydx) identity(accName string) (*ident, *errs.Error) {
	acc, err := e.GetAccount(accName)
	if err != nil {
		return nil, err
	}
	if v, ok := e.idents.Load(acc.Name); ok {
		return v.(*ident), nil
	}
	if acc.Creds == nil || acc.Creds.Secret == "" && acc.Creds.ApiKey == "" {
		return nil, errs.NewMsg(errs.CodeCredsRequired, "dydx needs the Secret (private key or mnemonic) or the ApiKey (dydx address) of the account")
	}
	if _, perr := strconv.ParseUint(cmp.Or(acc.Creds.UID, "0"), 10, 32); perr != nil {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "dydx UID is the subaccount number (the address goes into ApiKey), got %q", acc.Creds.UID)
	}
	id := &ident{name: acc.Name, address: acc.Creds.ApiKey}
	if acc.Creds.Secret != "" {
		k, perr := parseKey(acc.Creds.Secret)
		if perr != nil {
			return nil, errs.NewMsg(errs.CodeAccKeyError, "dydx Secret: %v", perr)
		}
		if id.address != "" && id.address != k.address {
			return nil, errs.NewMsg(errs.CodeAccKeyError, "dydx ApiKey %s is not the address %s of the Secret (permissioned keys are not supported)", id.address, k.address)
		}
		id.key, id.address = k, k.address
	} else if !validAddress(id.address) {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "dydx ApiKey is not a valid dydx address: %s", id.address)
	}
	e.idents.Store(acc.Name, id)
	return id, nil
}

// subnum reads the subaccount number of a call: ParamSubaccount, else the credential UID, else 0.
func (e *Dydx) subnum(args map[string]interface{}) (int, *errs.Error) {
	def := 0
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.Creds != nil && acc.Creds.UID != "" {
		num, err := strconv.Atoi(acc.Creds.UID)
		if err != nil {
			return 0, errs.NewMsg(errs.CodeParamInvalid, "UID should be a subaccount number, got %q", acc.Creds.UID)
		}
		def = num
	}
	return utils.StrictMapVal(args, ParamSubaccount, def)
}

// acctQuery is the identity and subaccount a call addresses.
func (e *Dydx) acctQuery(args map[string]interface{}) (*ident, int, *errs.Error) {
	id, err := e.identity(e.GetAccName(args))
	if err != nil {
		return nil, 0, err
	}
	num, err := e.subnum(args)
	return id, num, err
}

// parseBalance maps the subaccount to the USDC balance: total is the equity (including unrealized pnl), free the free collateral.
func parseBalance(sa *subaccount, info *banexg.Info, now int64) *banexg.Balances {
	equity, free := float64(sa.Equity), math.Max(float64(sa.FreeCollateral), 0)
	upnl := 0.0
	for _, p := range sa.OpenPositions {
		upnl += float64(p.UnrealizedPnl)
	}
	res := &banexg.Balances{TimeStamp: now, Info: info, Assets: map[string]*banexg.Asset{
		usdc: {Code: usdc, Total: equity, Free: free, Used: math.Max(equity-free, 0), UPol: upnl}}}
	return res.Init()
}

func (e *Dydx) fetchSubaccount(args map[string]interface{}) (*subaccount, *banexg.Info, *errs.Error) {
	id, num, err := e.acctQuery(args)
	if err != nil {
		return nil, nil, err
	}
	text, err := e.CallApi(MethodSubaccount, MethodSubaccount, map[string]interface{}{"address": id.address, "subaccount": num})
	if err != nil {
		if err.Code == errs.CodeDataNotFound { // the Indexer has no row before the first deposit: the subaccount is empty
			return &subaccount{}, nil, nil
		}
		return nil, nil, err
	}
	var rsp struct {
		Subaccount *subaccount `json:"subaccount"`
	}
	if err = utils.UnmarshalTo([]byte(text), &rsp); err != nil || rsp.Subaccount == nil {
		return nil, nil, errs.NewMsg(errs.CodeInvalidResponse, "dydx subaccount response has no subaccount")
	}
	return rsp.Subaccount, banexg.NewInfo([]byte(text)), nil
}

// FetchBalance reads the USDC equity and free collateral of a subaccount (params: ParamSubaccount).
func (e *Dydx) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	sa, info, err := e.fetchSubaccount(args)
	if err != nil {
		return nil, err
	}
	bal := parseBalance(sa, info, e.MilliSeconds())
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockBalance != nil {
		acc.LockBalance.Lock()
		acc.MarBalances[banexg.MarketLinear] = bal
		acc.LockBalance.Unlock()
	}
	return bal, nil
}

// FetchAccountAccess reports whether the credentials resolve and the subaccount can be read. Trading needs the Secret.
func (e *Dydx) FetchAccountAccess(params map[string]interface{}) (*banexg.AccountAccess, *errs.Error) {
	args := utils.SafeParams(params)
	_, info, err := e.fetchSubaccount(args)
	if err != nil {
		return nil, err
	}
	return &banexg.AccountAccess{MarginMode: banexg.MarginCross, Info: info}, nil
}

// parsePosition converts an Indexer position; size is signed. Isolated markets use isolated margin.
func (e *Dydx) parsePosition(p *position, info *banexg.Info, oracle float64) *banexg.Position {
	size := float64(p.Size)
	if size == 0 || p.Status != "" && p.Status != "OPEN" {
		return nil
	}
	if p.Side == "SHORT" { // the size is signed on the wire; do not rely on it
		size = -math.Abs(size)
	}
	m := e.MarketByID(p.Market, "")
	pos := &banexg.Position{
		ID: p.Market, Symbol: e.SymbolByID(p.Market, ""), TimeStamp: utils.ParseTimeMs(p.CreatedAt), Side: banexg.PosSideLong,
		Contracts: math.Abs(size), ContractSize: 1, EntryPrice: float64(p.EntryPrice), MarkPrice: oracle,
		Notional: math.Abs(size) * cmp.Or(oracle, float64(p.EntryPrice)), UnrealizedPnl: float64(p.UnrealizedPnl), MarginMode: banexg.MarginCross, Info: info,
	}
	if size < 0 {
		pos.Side = banexg.PosSideShort
	}
	if m != nil {
		pos.Isolated = m.Info.Map()["marketType"] == "ISOLATED"
		if pos.Isolated {
			pos.MarginMode = banexg.MarginIsolated
		}
		pos.InitialMarginPct = infoNum(m, "initialMarginFraction")
		pos.MaintMarginPct = infoNum(m, "maintenanceMarginFraction")
		pos.InitialMargin = pos.Notional * pos.InitialMarginPct
		pos.MaintMargin = pos.Notional * pos.MaintMarginPct
	}
	pos.Collateral = pos.InitialMargin + pos.UnrealizedPnl
	if pos.EntryPrice > 0 && pos.Contracts > 0 {
		pos.Percentage = pos.UnrealizedPnl / (pos.EntryPrice * pos.Contracts) * 100
	}
	return pos
}

// FetchPositions returns the open positions of a subaccount (params: ParamSubaccount). The Indexer reports no
// liquidation price or leverage; the notional uses the oracle price.
func (e *Dydx) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	id, num, err := e.acctQuery(args)
	if err != nil {
		return nil, err
	}
	req := map[string]interface{}{"address": id.address, "subaccountNumber": num, "status": "OPEN"}
	rows, infos, err := getList[position](e, MethodPositions, "positions", req)
	if err != nil {
		return nil, err
	}
	var prices map[string]float64
	if len(rows) > 0 {
		if prices, err = e.oraclePrices(); err != nil {
			return nil, err
		}
	}
	res := make([]*banexg.Position, 0, len(rows))
	for i, r := range rows {
		if pos := e.parsePosition(r, infos[i], prices[r.Market]); pos != nil && (len(symbols) == 0 || slices.Contains(symbols, pos.Symbol)) {
			res = append(res, pos)
		}
	}
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockPos != nil {
		acc.LockPos.Lock()
		acc.MarPositions[banexg.MarketLinear] = res
		acc.LockPos.Unlock()
	}
	return res, nil
}

func (e *Dydx) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

// oraclePrices maps ticker -> oracle price from the markets endpoint.
func (e *Dydx) oraclePrices() (map[string]float64, *errs.Error) {
	rows, err := e.fetchPerpMarkets("")
	if err != nil {
		return nil, err
	}
	res := make(map[string]float64, len(rows))
	for _, r := range rows {
		res[r.item.Ticker] = float64(r.item.OraclePrice)
	}
	return res, nil
}

// orderStatus maps the Indexer status. BEST_EFFORT_OPENED is a short-term order seen by one node but not yet on chain,
// BEST_EFFORT_CANCELED a cancel not yet confirmed on chain.
func orderStatus(o *order) string {
	switch o.Status {
	case "FILLED":
		return banexg.OdStatusFilled
	case "CANCELED":
		return banexg.OdStatusCanceled
	case "BEST_EFFORT_CANCELED":
		return banexg.OdStatusCanceling
	}
	if float64(o.TotalFilled) > 0 { // OPEN, UNTRIGGERED, BEST_EFFORT_OPENED
		return banexg.OdStatusPartFilled
	}
	return banexg.OdStatusOpen
}

var typeNames = map[string]string{
	"LIMIT": banexg.OdTypeLimit, "MARKET": banexg.OdTypeMarket, "STOP_LIMIT": banexg.OdTypeStopLimit, "STOP_MARKET": banexg.OdTypeStopMarket,
	"TAKE_PROFIT": banexg.OdTypeTakeProfitLimit, "TAKE_PROFIT_MARKET": banexg.OdTypeTakeProfitMarket,
	"TRAILING_STOP": banexg.OdTypeTrailingStopMarket,
}

func (e *Dydx) parseOrder(o *order, info *banexg.Info) *banexg.Order {
	size, filled := float64(o.Size), float64(o.TotalFilled)
	ts := utils.ParseTimeMs(o.UpdatedAt)
	res := &banexg.Order{
		Info: info, ID: o.ID, ClientOrderID: string(o.ClientID), Symbol: e.SymbolByID(o.Ticker, ""), Side: sideOf(o.Side),
		Type: typeNames[o.Type], Status: orderStatus(o), PositionSide: banexg.PosSideBoth, Price: float64(o.Price),
		Amount: size, Filled: filled, Remaining: math.Max(size-filled, 0), ReduceOnly: o.ReduceOnly, PostOnly: o.PostOnly,
		Timestamp: ts, LastUpdateTimestamp: ts, TriggerPrice: float64(o.TriggerPrice),
	}
	if res.Type == "" {
		res.Type = strings.ToLower(o.Type)
	}
	switch {
	case o.PostOnly:
		res.TimeInForce = banexg.TimeInForcePO
	case o.TimeInForce == "IOC":
		res.TimeInForce = banexg.TimeInForceIOC
	case o.TimeInForce == "FOK":
		res.TimeInForce = banexg.TimeInForceFOK
	default:
		res.TimeInForce = banexg.TimeInForceGTC
	}
	return res
}

// FetchOrder reads one order by its Indexer uuid.
func (e *Dydx) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	o, info, err := e.fetchOrderRaw(id)
	if err != nil {
		return nil, err
	}
	return e.parseOrder(o, info), nil
}

func (e *Dydx) fetchOrderRaw(id string) (*order, *banexg.Info, *errs.Error) {
	text, err := e.CallApi(MethodOrder, MethodOrder, map[string]interface{}{"orderId": id})
	if err != nil {
		return nil, nil, err
	}
	return utils.DecodeItem[order]([]byte(text))
}

// FetchOrders reads orders newest first from the Indexer (at most 500 per call) and returns them ascending by update
// time. Without limit 100 are read. params: ParamSubaccount, "status" (comma separated Indexer statuses).
func (e *Dydx) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.queryOrders(symbol, since, limit, "", params)
}

// FetchOpenOrders returns the OPEN, UNTRIGGERED and BEST_EFFORT_OPENED orders; symbol may be empty.
func (e *Dydx) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.queryOrders(symbol, since, limit, "OPEN,UNTRIGGERED,BEST_EFFORT_OPENED", params)
}

func (e *Dydx) queryOrders(symbol string, since int64, limit int, status string, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	id, num, err := e.acctQuery(args)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	req := map[string]interface{}{"address": id.address, "subaccountNumber": num, "limit": min(limit, orderCap)}
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		req["ticker"] = m.ID
	}
	if st := cmp.Or(utils.PopMapVal(args, "status", ""), status); st != "" {
		req["status"] = st
	}
	rows, infos, err := getList[order](e, MethodOrders, "", req)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, 0, len(rows))
	for i, r := range rows {
		if od := e.parseOrder(r, infos[i]); od.Timestamp >= since {
			res = append(res, od)
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	return res, nil
}

func (e *Dydx) parseFill(f *fill, info *banexg.Info) *banexg.MyTrade {
	price, size := float64(f.Price), float64(f.Size)
	maker := f.Liquidity == "MAKER"
	ticker := f.Market
	if ticker == "" {
		ticker = f.Ticker
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{
			ID: f.ID, Symbol: e.SymbolByID(ticker, ""), Side: sideOf(f.Side), Type: typeNames[f.Type], Amount: size, Price: price,
			Cost: size * price, Order: f.OrderID, Timestamp: utils.ParseTimeMs(f.CreatedAt), Maker: maker,
			Fee: &banexg.Fee{IsMaker: maker, Currency: usdc, Cost: float64(f.Fee)}, Info: info,
		},
		Average: price, PosSide: banexg.PosSideBoth, Info: info,
	}
}

// FetchMyTrades reads fills ascending; without limit the latest 100. params: ParamSubaccount, banexg.ParamUntil (ms).
func (e *Dydx) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	id, num, err := e.acctQuery(args)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = fillCap
	}
	base := map[string]interface{}{"address": id.address, "subaccountNumber": num}
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		base["market"], base["marketType"] = m.ID, "PERPETUAL" // the Indexer wants both or neither
	}
	cursor := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	var res []*banexg.MyTrade
	seen := map[string]bool{}
	for len(res) < limit {
		req := map[string]interface{}{"limit": fillCap}
		for k, v := range base {
			req[k] = v
		}
		if cursor > 0 {
			req["createdBeforeOrAt"] = isoOf(cursor)
		}
		rows, infos, err := getList[fill](e, MethodFills, "fills", req)
		if err != nil {
			return nil, err
		}
		added, done := 0, len(rows) < req["limit"].(int)
		for i, r := range rows {
			t := e.parseFill(r, infos[i])
			cursor = t.Timestamp
			if since > 0 && t.Timestamp < since {
				done = true
				continue
			}
			if !seen[t.ID] {
				seen[t.ID] = true
				res = append(res, t)
				added++
			}
		}
		if done || added == 0 {
			break
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}
