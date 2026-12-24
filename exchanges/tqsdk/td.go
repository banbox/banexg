package tqsdk

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	loginTimeout = 45 * time.Second
	orderTimeout = 10 * time.Second
	currency     = "CNY"
	chanTrade    = "#mytrade"
	chanBalance  = "#balance"
	chanPos      = "#position"
)

var orderSeq atomic.Int64

// loginPacks are the requests replayed after every connect of a trading connection. The CTP penetration
// supervision info of real accounts (client_app_id, client_system_info) is taken from the account Creds keys
// of the same name; it can only be produced by the closed source tqsdk-ctpse library.
func (e *TqSdk) loginPacks(accName string, tg *tdTarget) []tree {
	req := tree{"aid": "req_login", "bid": tg.broker, "user_name": tg.user, "password": tg.password}
	if tg.sim {
		return []tree{req}
	}
	if acc, err := e.GetAccount(accName); err == nil {
		for _, k := range []string{DataAppID, DataSystemInfo} {
			if v := utils.GetMapVal(acc.Data, k, ""); v != "" {
				req[k] = v
			}
		}
	}
	return []tree{req, {"aid": "confirm_settlement"}}
}

// openTd returns the trading session of a credential account once its first snapshot arrived.
func (e *TqSdk) openTd(params map[string]interface{}) (*session, *errs.Error) {
	s, err := e.open(urlTd, e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	err = s.waitFor("login (check broker_id, UID and Password)", loginTimeout, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.ready
	})
	return s, err
}

// userTree returns the trade subtree of the logged in user; nil before the login.
func (s *session) userTree(root tree) tree {
	s.mu.Lock()
	user := s.user
	s.mu.Unlock()
	return at(root, "trade", user)
}

// tdUpdate checks the login state and pushes changes to the watchers.
func (s *session) tdUpdate(patches []tree) {
	s.mu.Lock()
	user, ready := s.user, s.ready
	s.mu.Unlock()
	if !ready {
		s.st.read(func(root tree) {
			t := at(root, "trade", user)
			if more, ok := t["trade_more_data"].(bool); ok && !more && at(t, "session") != nil {
				s.mu.Lock()
				s.ready = true
				for id := range at(t, "trades") { // the history of the day is not new
					s.seen[id] = true
				}
				s.mu.Unlock()
			}
		})
		s.mu.Lock()
		ready = s.ready
		s.mu.Unlock()
		if !ready {
			s.checkLoginFail(patches)
			return
		}
	}
	e := s.e
	var trades []string
	accChanged, posChanged := false, false
	for _, p := range patches {
		t := at(p, "trade", user)
		accChanged = accChanged || len(at(t, "accounts")) > 0
		posChanged = posChanged || len(at(t, "positions")) > 0
		for id := range at(t, "trades") {
			trades = append(trades, id)
		}
	}
	s.mu.Lock()
	wBal, wPos, wTrade := s.watches[chanBalance], s.watches[chanPos], s.watches[chanTrade]
	s.mu.Unlock()
	if accChanged && wBal {
		if bal := s.balance(); bal != nil {
			banexg.WriteOutChan(e.Exchange, s.key+chanBalance, bal, true)
		}
	}
	if posChanged && wPos {
		banexg.WriteOutChan(e.Exchange, s.key+chanPos, s.positions(nil), true)
	}
	if len(trades) > 0 {
		sort.Strings(trades)
		for _, id := range trades {
			s.mu.Lock()
			dup := s.seen[id]
			s.seen[id] = true
			s.mu.Unlock()
			if mt := s.myTrade(id); mt != nil && !dup && wTrade {
				banexg.WriteOutChan(e.Exchange, s.key+chanTrade, mt, true)
			}
		}
	}
}

// checkLoginFail turns error notifies received before the snapshot completed into a login failure.
func (s *session) checkLoginFail(patches []tree) {
	for _, p := range patches {
		for _, n := range at(p, "notify") {
			if m, ok := n.(map[string]interface{}); ok && str(m, "level") == "ERROR" {
				s.setFail(errs.NewMsg(errs.CodeUnauthorized, "tqsdk trading login failed: %s", str(m, "content")))
			}
		}
	}
}

func (e *TqSdk) marketOfTq(exchange, instrument string) *banexg.Market {
	m, err := e.MapMarket(exchange+"."+instrument, 0)
	if err != nil {
		return nil
	}
	return m
}

// ---- conversions ----

func sideOf(direction string) string {
	if direction == "BUY" {
		return banexg.OdSideBuy
	}
	return banexg.OdSideSell
}

// posSideOf is the position side an order opens (open) or reduces (close).
func posSideOf(direction, offset string) string {
	if (direction == "BUY") == (offset == "OPEN") {
		return banexg.PosSideLong
	}
	return banexg.PosSideShort
}

// orderStatus maps ALIVE/FINISHED: finished without an exchange order id was rejected, finished with
// remaining volume was canceled.
func orderStatus(o tree) string {
	if str(o, "status") == "ALIVE" {
		return banexg.OdStatusOpen
	}
	switch {
	case numOr(o, "volume_left", 0) == 0:
		return banexg.OdStatusFilled
	case str(o, "exchange_order_id") == "":
		return banexg.OdStatusRejected
	}
	return banexg.OdStatusCanceled
}

// offsetOf maps the tianqin offset to banexg.Offset*: CLOSE closes yesterday positions where SHFE and INE
// distinguish them, and is the plain close elsewhere.
func offsetOf(o tree, m *banexg.Market) string {
	switch str(o, "offset") {
	case "OPEN":
		return banexg.OffsetOpen
	case "CLOSETODAY":
		return banexg.OffsetCloseToday
	}
	if exch := extOf(m).exchange; exch == "SHFE" || exch == "INE" {
		return banexg.OffsetCloseYesterday
	}
	return banexg.OffsetClose
}

func tifOf(o tree) string {
	if str(o, "time_condition") == "IOC" {
		if str(o, "volume_condition") == "ALL" {
			return banexg.TimeInForceFOK
		}
		return banexg.TimeInForceIOC
	}
	return banexg.TimeInForceDay // GFD: valid for the trading day; the exact value is in Info
}

// orderOf converts an order of the user tree; fills (for average price and fee) come from its trades.
func (s *session) orderOf(user tree, o tree) *banexg.Order {
	m := s.e.marketOfTq(str(o, "exchange_id"), str(o, "instrument_id"))
	if m == nil {
		return nil
	}
	orign, left := numOr(o, "volume_orign", 0), numOr(o, "volume_left", 0)
	id := str(o, "order_id")
	var filled, cost, fee float64
	var lastTrade int64
	for _, t := range at(user, "trades") {
		tm, _ := t.(map[string]interface{})
		if str(tm, "order_id") != id {
			continue
		}
		vol := numOr(tm, "volume", 0)
		filled += vol
		cost += vol * numOr(tm, "price", 0)
		fee += numOr(tm, "commission", 0)
		lastTrade = max(lastTrade, ms(tm, "trade_date_time"))
	}
	od := &banexg.Order{
		Info: banexg.InfoOf(copyTree(o)), ID: id, ClientOrderID: id, Timestamp: ms(o, "insert_date_time"), LastTradeTimestamp: lastTrade,
		Status: orderStatus(o), Symbol: m.Symbol, Type: banexg.OdTypeLimit, TimeInForce: tifOf(o),
		Side: sideOf(str(o, "direction")), PositionSide: posSideOf(str(o, "direction"), str(o, "offset")), Offset: offsetOf(o, m),
		Price: numOr(o, "limit_price", 0), Amount: orign, Filled: orign - left, Remaining: left,
		ReduceOnly: str(o, "offset") != "OPEN",
	}
	if str(o, "price_type") != "LIMIT" {
		od.Type = banexg.OdTypeMarket
	}
	if filled > 0 {
		od.Average, od.Cost = cost/filled, cost // Cost = Filled x Average, in lots: no contract multiplier
	}
	if fee > 0 {
		od.Fee = &banexg.Fee{Currency: currency, Cost: fee, QuoteCost: fee}
	}
	return od
}

// ordersOf returns the converted orders matching the filter, oldest first.
func (s *session) ordersOf(filter func(o tree) bool) []*banexg.Order {
	var res []*banexg.Order
	s.st.read(func(root tree) {
		user := s.userTree(root)
		for _, v := range at(user, "orders") {
			if o, ok := v.(map[string]interface{}); ok && filter(o) {
				if od := s.orderOf(user, o); od != nil {
					res = append(res, od)
				}
			}
		}
	})
	sort.Slice(res, func(i, j int) bool { return res[i].Timestamp < res[j].Timestamp })
	return res
}

func symbolFilter(e *TqSdk, symbol string) (func(o tree) bool, *errs.Error) {
	if symbol == "" {
		return func(tree) bool { return true }, nil
	}
	ms, err := e.symbolMarkets([]string{symbol})
	if err != nil {
		return nil, err
	}
	id := tqID(ms[0])
	return func(o tree) bool { return str(o, "exchange_id")+"."+str(o, "instrument_id") == id }, nil
}

func (e *TqSdk) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	s, err := e.openTd(params)
	if err != nil {
		return nil, err
	}
	list := s.ordersOf(func(o tree) bool { return str(o, "order_id") == id })
	if len(list) == 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found (only orders of the current trading day are kept)", id)
	}
	return list[0], nil
}

// FetchOrders returns the orders of the current trading day (the gateway keeps no older ones).
func (e *TqSdk) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.queryOrders(symbol, since, limit, params, false)
}

func (e *TqSdk) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.queryOrders(symbol, since, limit, params, true)
}

func (e *TqSdk) queryOrders(symbol string, since int64, limit int, params map[string]interface{}, openOnly bool) ([]*banexg.Order, *errs.Error) {
	s, err := e.openTd(params)
	if err != nil {
		return nil, err
	}
	flt, err := symbolFilter(e, symbol)
	if err != nil {
		return nil, err
	}
	list := s.ordersOf(func(o tree) bool { return flt(o) && (!openOnly || str(o, "status") == "ALIVE") })
	if since > 0 {
		list = list[sort.Search(len(list), func(i int) bool { return list[i].Timestamp >= since }):]
	}
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

// balance converts the account snapshot; nil before it exists.
func (s *session) balance() *banexg.Balances {
	var res *banexg.Balances
	s.st.read(func(root tree) {
		acc := at(s.userTree(root), "accounts", currency)
		if acc == nil {
			return
		}
		total, free := numOr(acc, "balance", 0), numOr(acc, "available", 0)
		res = &banexg.Balances{
			TimeStamp: time.Now().UnixMilli(),
			Free:      map[string]float64{currency: free}, Used: map[string]float64{currency: total - free},
			Total: map[string]float64{currency: total},
			Assets: map[string]*banexg.Asset{currency: {Code: currency, Free: free, Used: total - free, Total: total,
				Equity: total, Margin: numOr(acc, "margin", 0), MarginFree: free}},
			Info: banexg.InfoOf(copyTree(acc)),
		}
	})
	return res
}

func (e *TqSdk) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	s, err := e.openTd(params)
	if err != nil {
		return nil, err
	}
	bal := s.balance()
	if bal == nil {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no account snapshot")
	}
	return bal, nil
}

// positions converts the position snapshot into one Position per held side (Today is the today volume, yesterday is
// the rest). symbols filters by tianqin id (nil = all).
func (s *session) positions(ids map[string]bool) []*banexg.Position {
	var res []*banexg.Position
	s.st.read(func(root tree) {
		for key, v := range at(s.userTree(root), "positions") {
			p, ok := v.(map[string]interface{})
			if !ok || ids != nil && !ids[key] {
				continue
			}
			m := s.e.marketOfTq(str(p, "exchange_id"), str(p, "instrument_id"))
			if m == nil {
				continue
			}
			for _, side := range []string{"long", "short"} {
				vol := numOr(p, "volume_"+side, 0)
				if vol == 0 {
					continue
				}
				size, last, entry := banexg.SizeMul(m), numOr(p, "last_price", 0), numOr(p, "open_price_"+side, 0)
				info := copyTree(p)
				res = append(res, &banexg.Position{
					ID: key + "|" + side, Symbol: m.Symbol, TimeStamp: time.Now().UnixMilli(), Hedged: true, Side: side,
					Contracts: vol, Frozen: numOr(p, "volume_"+side+"_frozen", 0), Today: numOr(p, "volume_"+side+"_today", 0), ContractSize: size, EntryPrice: entry, MarkPrice: last, Notional: vol * size * last,
					InitialMargin: numOr(p, "margin_"+side, 0), UnrealizedPnl: numOr(p, "float_profit_"+side, 0),
					Info: banexg.InfoOf(info),
				})
			}
		}
	})
	sort.Slice(res, func(i, j int) bool { return res[i].ID < res[j].ID })
	return res
}

func (e *TqSdk) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	s, err := e.openTd(params)
	if err != nil {
		return nil, err
	}
	var ids map[string]bool
	if len(symbols) > 0 {
		ms, err := e.symbolMarkets(symbols)
		if err != nil {
			return nil, err
		}
		ids = map[string]bool{}
		for _, id := range marketIDs(ms) {
			ids[id] = true
		}
	}
	return s.positions(ids), nil
}

func (e *TqSdk) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

// myTrade converts a fill; nil when its market is unknown.
func (s *session) myTrade(id string) *banexg.MyTrade {
	var res *banexg.MyTrade
	s.st.read(func(root tree) {
		user := s.userTree(root)
		t := at(user, "trades", id)
		if t == nil {
			return
		}
		m := s.e.marketOfTq(str(t, "exchange_id"), str(t, "instrument_id"))
		if m == nil {
			return
		}
		amount, price := numOr(t, "volume", 0), numOr(t, "price", 0)
		res = &banexg.MyTrade{
			Trade: banexg.Trade{ID: id, Symbol: m.Symbol, Side: sideOf(str(t, "direction")), Type: banexg.OdTypeLimit,
				Amount: amount, Price: price, Cost: amount * price, Order: str(t, "order_id"),
				Timestamp: ms(t, "trade_date_time"), Info: banexg.InfoOf(copyTree(t))},
			PosSide: posSideOf(str(t, "direction"), str(t, "offset")), ReduceOnly: str(t, "offset") != "OPEN",
			ClientID: str(t, "order_id"), Info: banexg.InfoOf(copyTree(t)),
		}
		if fee := numOr(t, "commission", 0); fee > 0 {
			res.Fee = &banexg.Fee{Currency: currency, Cost: fee, QuoteCost: fee}
		}
		if o := at(user, "orders", str(t, "order_id")); o != nil {
			res.Filled = numOr(o, "volume_orign", 0) - numOr(o, "volume_left", 0)
			res.State = orderStatus(o)
			res.Type = banexg.OdTypeLimit
			if str(o, "price_type") != "LIMIT" {
				res.Type = banexg.OdTypeMarket
			}
		}
	})
	return res
}

// ---- trading ----

// watchTd opens the trading session for a watcher and returns the output channel key.
func (e *TqSdk) watchTd(kind string, params map[string]interface{}) (*session, string, *errs.Error) {
	s, err := e.openTd(params)
	if err != nil && !e.IsReplay() {
		return nil, "", err
	}
	s.mu.Lock()
	s.watches[kind] = true
	s.mu.Unlock()
	return s, s.key + kind, nil
}

func (e *TqSdk) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	s, key, err := e.watchTd(chanTrade, params)
	if err != nil {
		return nil, err
	}
	out := banexg.GetWsOutChan(e.Exchange, key, func(n int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(key, s.acc)
	e.DumpWS("WatchMyTrades", []string{s.acc})
	return out, nil
}

func (e *TqSdk) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	s, key, err := e.watchTd(chanBalance, params)
	if err != nil {
		return nil, err
	}
	out := banexg.GetWsOutChan(e.Exchange, key, func(n int) chan *banexg.Balances { return make(chan *banexg.Balances, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(key, s.acc)
	e.DumpWS("WatchBalance", []string{s.acc})
	return out, nil
}

// WatchPositions pushes the full position list whenever any position changes.
func (e *TqSdk) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	s, key, err := e.watchTd(chanPos, params)
	if err != nil {
		return nil, err
	}
	out := banexg.GetWsOutChan(e.Exchange, key, func(n int) chan []*banexg.Position { return make(chan []*banexg.Position, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(key, s.acc)
	e.DumpWS("WatchPositions", []string{s.acc})
	return out, nil
}

func closeSide(direction string) string {
	if direction == "BUY" {
		return "short" // buying closes a short position
	}
	return "long"
}

// orderOffset resolves the tianqin offset (OPEN, CLOSE, CLOSETODAY) from params offset / reduceOnly. SHFE and
// INE distinguish today and yesterday positions: the generic "close" is resolved from the held volumes and must
// not mix both kinds; other exchanges close by their own rules.
func (s *session) orderOffset(m *banexg.Market, direction string, volume float64, args map[string]interface{}) (string, *errs.Error) {
	off := utils.PopMapVal(args, banexg.ParamOffset, "")
	if utils.PopMapVal(args, banexg.ParamReduceOnly, false) {
		switch off {
		case "":
			off = banexg.OffsetClose
		case banexg.OffsetOpen:
			return "", errs.NewMsg(errs.CodeParamInvalid, "reduceOnly contradicts offset %q", off)
		}
	}
	exch := extOf(m).exchange
	split := exch == "SHFE" || exch == "INE"
	switch off {
	case "", banexg.OffsetOpen:
		return "OPEN", nil
	case banexg.OffsetCloseYesterday:
		return "CLOSE", nil
	case banexg.OffsetCloseToday:
		if !split {
			return "", errs.NewMsg(errs.CodeParamInvalid, "close_today is only valid on SHFE and INE, not %s", exch)
		}
		return "CLOSETODAY", nil
	case banexg.OffsetClose:
		if !split {
			return "CLOSE", nil
		}
		var his, today float64
		s.st.read(func(root tree) {
			p := at(s.userTree(root), "positions", tqID(m))
			side := closeSide(direction)
			his, today = numOr(p, "volume_"+side+"_his", 0), numOr(p, "volume_"+side+"_today", 0)
		})
		switch {
		case his >= volume:
			return "CLOSE", nil
		case his == 0 && today >= volume:
			return "CLOSETODAY", nil
		}
		return "", errs.NewMsg(errs.CodeReduceOnlyRejected,
			"cannot close %v lots of %s in one order: yesterday %v, today %v; split the order and set offset close_yesterday / close_today",
			volume, m.Symbol, his, today)
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "invalid offset %q", off)
}

// priceCond builds price_type, limit_price, time_condition and volume_condition of an order.
func priceCond(m *banexg.Market, odType string, price float64, tif string, args map[string]interface{}) (tree, *errs.Error) {
	exch := extOf(m).exchange
	if tif == banexg.TimeInForcePO || tif == banexg.TimeInForceGTX {
		return nil, errs.NewMsg(errs.CodeNotSupport, "post only orders are not supported by China futures")
	}
	pt := utils.PopMapVal(args, ParamOrderPriceType, "")
	res := tree{"time_condition": "GFD", "volume_condition": "ANY"}
	switch {
	case odType != banexg.OdTypeLimit && odType != banexg.OdTypeMarket:
		return nil, errs.NewMsg(errs.CodeNotSupport, "unsupported order type %q (limit, market)", odType)
	case pt != "" && pt != "BEST" && pt != "FIVELEVEL":
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid %s %q", ParamOrderPriceType, pt)
	case pt != "":
		if exch != "CFFEX" {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s orders are only supported on CFFEX", pt)
		}
		res["price_type"], res["time_condition"] = pt, "IOC"
	case odType == banexg.OdTypeMarket:
		if exch == "CFFEX" || exch == "SHFE" || exch == "INE" || exch == "DCE" && m.Option {
			return nil, errs.NewMsg(errs.CodeNotSupport, "%s does not accept market orders, use a limit price", exch)
		}
		res["price_type"], res["time_condition"] = "ANY", "IOC"
	case odType == banexg.OdTypeLimit:
		if price <= 0 {
			return nil, errs.NewMsg(errs.CodeParamRequired, "limit order needs a price")
		}
		res["price_type"], res["limit_price"] = "LIMIT", price
	}
	switch tif {
	case "", banexg.TimeInForceDay, banexg.TimeInForceGTC: // GFD
	case banexg.TimeInForceIOC:
		res["time_condition"] = "IOC"
	case banexg.TimeInForceFOK:
		if exch == "CZCE" && !m.Option {
			return nil, errs.NewMsg(errs.CodeNotSupport, "CZCE futures do not support FOK")
		}
		res["time_condition"], res["volume_condition"] = "IOC", "ALL"
	default:
		return nil, errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce %q (DAY or GTC = day order, IOC, FOK)", tif)
	}
	return res, nil
}

func newOrderID() string {
	return fmt.Sprintf("bx%d_%d", time.Now().UnixMilli(), orderSeq.Add(1))
}

// failureCodes maps the Chinese broker messages (last_msg) to neutral codes.
var failureCodes = []struct {
	text string
	code int
}{
	{"资金不足", errs.CodeInsufficientFunds}, {"保证金", errs.CodeInsufficientMargin},
	{"平仓", errs.CodeReduceOnlyRejected}, {"持仓", errs.CodeReduceOnlyRejected}, {"仓位", errs.CodeReduceOnlyRejected},
	{"不在交易时间", errs.CodeMarketUnavailable}, {"合约", errs.CodeSymbolInvalid},
	{"重复", errs.CodeDuplicateRequest}, {"限仓", errs.CodeRiskLimit}, {"超过", errs.CodeRiskLimit},
}

func rejectError(msg string) *errs.Error {
	for _, f := range failureCodes {
		if strings.Contains(msg, f.text) {
			return errs.NewMsg(f.code, "%s", msg)
		}
	}
	return errs.NewMsg(errs.CodeOrderRejected, "%s", msg)
}

// CreateOrder places a limit or market order (amount in lots). params: offset (banexg.OffsetOpen/Close/
// CloseToday/CloseYesterday; default open, or close with reduceOnly), timeInForce (DAY or GTC = day order, IOC, FOK),
// orderPriceType (BEST / FIVELEVEL on CFFEX), clientOrderId (the order id, unique per trading user).
// It returns once the broker accepted the order, or an error carrying the broker message.
func (e *TqSdk) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	volume := math.Round(amount)
	if volume < 1 || math.Abs(amount-volume) > 1e-9 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount must be a whole number of lots, got %v", amount)
	}
	if !market.Active || market.Combined {
		return nil, errs.NewMsg(errs.CodeMarketUnavailable, "%s is not tradable", market.Symbol)
	}
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid side %q", side)
	}
	if odType == banexg.OdTypeLimit {
		if price, err = e.PrecPrice(market, price); err != nil {
			return nil, err
		}
	}
	for old, now := range map[string]string{"priceType": ParamOrderPriceType, "closeToday": banexg.ParamOffset} {
		if _, ok := args[old]; ok {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "params[%s] is now params[%s]", old, now)
		}
	}
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTif|banexg.OrdReduceOnly|banexg.OrdOffset)
	if err != nil {
		return nil, err
	}
	s, err := e.openTd(args)
	if err != nil {
		return nil, err
	}
	if acc, err := e.GetAccount(s.acc); err != nil {
		return nil, err
	} else if acc.NoTrade {
		return nil, errs.NewMsg(errs.CodeNoTrade, "account %s is read only", acc.Name)
	}
	direction := strings.ToUpper(side)
	offset, err := s.orderOffset(market, direction, volume, tree{banexg.ParamOffset: opts.Offset, banexg.ParamReduceOnly: opts.ReduceOnly})
	if err != nil {
		return nil, err
	}
	id := opts.ClientOrderID
	if id == "" {
		id = newOrderID()
	}
	cond, err := priceCond(market, odType, price, opts.TimeInForce, args)
	if err != nil {
		return nil, err
	}
	exch, inst, _ := strings.Cut(tqID(market), ".")
	user := s.currentUser()
	pack := tree{"aid": "insert_order", "user_id": user, "order_id": id, "exchange_id": exch, "instrument_id": inst,
		"direction": direction, "offset": offset, "volume": int64(volume)}
	for k, v := range cond {
		pack[k] = v
	}
	send.Mark(id)
	s.send(pack)
	od, err := s.waitOrder(id, orderTimeout, func(o tree) bool {
		return str(o, "exchange_order_id") != "" || str(o, "status") == "FINISHED"
	})
	if err != nil {
		return nil, errs.NewMsg(errs.CodeExecutionUnknown, "order %s was sent but not confirmed in time (%s); query it with FetchOrder", id, err.Short())
	}
	if od.Status == banexg.OdStatusRejected {
		msg, _ := od.Info.Map()["last_msg"].(string)
		return nil, rejectError(msg)
	}
	return od, nil
}

func (s *session) currentUser() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.user
}

// waitOrder waits until the order exists and cond holds, then returns it.
func (s *session) waitOrder(id string, timeout time.Duration, cond func(o tree) bool) (*banexg.Order, *errs.Error) {
	var res *banexg.Order
	err := s.waitFor("order "+id, timeout, func() bool {
		s.st.read(func(root tree) {
			user := s.userTree(root)
			if o := at(user, "orders", id); o != nil && cond(o) {
				res = s.orderOf(user, o)
			}
		})
		return res != nil
	})
	return res, err
}

// CancelOrder cancels an order of the current trading day. It waits for the cancellation result and returns the
// order; an order still pending after the wait is returned as canceling.
func (e *TqSdk) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	s, err := e.openTd(params)
	if err != nil {
		return nil, err
	}
	cur, err := e.FetchOrder(symbol, id, params)
	if err != nil {
		return nil, err
	}
	if cur.Status != banexg.OdStatusOpen {
		return nil, errs.NewMsg(errs.CodeOrderNotCancelable, "order %s is already %s", id, cur.Status)
	}
	s.send(tree{"aid": "cancel_order", "user_id": s.currentUser(), "order_id": id})
	od, err := s.waitOrder(id, orderTimeout, func(o tree) bool { return str(o, "status") == "FINISHED" })
	if err != nil {
		cur.Status = banexg.OdStatusCanceling
		return cur, nil
	}
	return od, nil
}
