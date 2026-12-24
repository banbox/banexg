package edgex

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/shopspring/decimal"
)

// BuildClientOrderID implements banexg.ClientOrderCapability: edgeX accepts any string as client order id.
func (e *Edgex) BuildClientOrderID(namespace string, orderID int64, clientID string, randomize bool) string {
	return banexg.BuildHashedClientOrderID("", namespace, orderID, randomize)
}

// ParseClientOrderID returns the order id of a client id built by BuildClientOrderID (0 when the namespace differs).
func (e *Edgex) ParseClientOrderID(botName, clientID string) int64 {
	return banexg.ParseHashedClientOrderID(botName, clientID)
}

// orderTif maps the standard time in force to edgeX; market orders must be IOC.
func orderTif(odType string, opts *banexg.OrderOpts) (string, *errs.Error) {
	switch opts.TimeInForce {
	case "", banexg.TimeInForceGTC:
		if opts.PostOnly {
			return "POST_ONLY", nil
		}
		if odType == banexg.OdTypeMarket {
			return "IMMEDIATE_OR_CANCEL", nil
		}
		return "GOOD_TIL_CANCEL", nil
	case banexg.TimeInForceIOC:
		return "IMMEDIATE_OR_CANCEL", nil
	case banexg.TimeInForceFOK:
		return "FILL_OR_KILL", nil
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "unsupported timeInForce for edgex (GTC/IOC/FOK/PO)")
}

// marketBound is the worst acceptable price signed for a market order (SDK rule): buy = oracle price * 10
// rounded up to the tick, sell = one tick.
func marketBound(isBuy bool, oracle, tick decimal.Decimal) (decimal.Decimal, error) {
	if !tick.IsPositive() {
		return decimal.Zero, errs.NewMsg(errs.CodeInvalidData, "invalid tick size")
	}
	if !isBuy {
		return tick, nil
	}
	if !oracle.IsPositive() {
		return decimal.Zero, errs.NewMsg(errs.CodeInvalidData, "invalid oracle price")
	}
	return oracle.Mul(decimal.NewFromInt(10)).Div(tick).Ceil().Mul(tick), nil
}

// orderBody is the createOrder request body (every number a string, like the SDKs).
func orderBody(accountID, contractID, side, odType, tif, price, size, clientID, l2Sig string, reduceOnly bool, o *l2Order) map[string]interface{} {
	return map[string]interface{}{
		"accountId": accountID, "contractId": contractID, "price": price, "size": size, "type": odType, "side": side,
		"timeInForce": tif, "clientOrderId": clientID, "expireTime": strconv.FormatInt(o.ExpireMs, 10),
		"l2Nonce": strconv.FormatInt(o.Nonce, 10), "l2Signature": l2Sig, "l2ExpireTime": strconv.FormatInt(o.L2ExpireMs, 10),
		"l2Value": o.L2Value.String(), "l2Size": size, "l2LimitFee": o.L2LimitFee.String(), "reduceOnly": reduceOnly,
	}
}

// CreateOrder places a signed limit or market order. Trigger (stop/take profit) orders are not
// supported. params: clientOrderId, postOnly, reduceOnly, timeInForce (GTC/IOC/FOK/PO), goodTillDate (ms).
// A market order is sent as IOC with the worst price bound signed (oracle price * 10 for buys).
func (e *Edgex) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	side = strings.ToLower(side)
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	isMarket := odType == banexg.OdTypeMarket
	if !isMarket && odType != banexg.OdTypeLimit {
		return nil, errs.NewMsg(errs.CodeNotSupport, "edgex supports market/limit orders, got: %s", odType)
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly|banexg.OrdGTD)
	if err != nil {
		return nil, err
	}
	tif, err := orderTif(odType, opts)
	if err != nil {
		return nil, err
	}
	if isMarket && tif != "IMMEDIATE_OR_CANCEL" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "market order must be IOC")
	}
	clientID, reduceOnly := opts.ClientOrderID, opts.ReduceOnly
	if clientID == "" {
		clientID = strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	expireMs := opts.GoodTillDate
	if expireMs <= 0 {
		expireMs = e.VenueMilliSeconds() + signerTTLMs - l1OffsetMs
	}
	amt, err := e.PrecAmount(m, amount)
	if err != nil {
		return nil, err
	}
	if amt <= 0 || amt < m.Limits.Amount.Min {
		return nil, errs.NewMsg(errs.CodePrecisionViolation, "amount %v below the min size %v of %s", amount, m.Limits.Amount.Min, m.Symbol)
	}
	accName := e.PopAccName(args)
	req, err := e.acctParams(map[string]interface{}{banexg.ParamAccount: accName})
	if err != nil {
		return nil, err
	}
	wallet, err := e.wallet(accName)
	if err != nil {
		return nil, err
	}
	meta, err := e.loadMeta(false)
	if err != nil {
		return nil, err
	}
	contract := meta.contract(m.ID)
	var quote *Coin
	if contract != nil {
		quote = meta.coin(contract.QuoteCoinID)
	}
	if contract == nil || quote == nil {
		return nil, errs.NewMsg(errs.CodeSymbolInvalid, "no metadata for %s", m.Symbol)
	}
	size := decimal.NewFromFloat(amt)
	reqPrice, l2Price := "0", decimal.Zero
	if isMarket {
		t, _, terr := e.fetchTicker(m)
		if terr != nil {
			return nil, terr
		}
		var berr error
		if l2Price, berr = marketBound(side == banexg.OdSideBuy, decimal.NewFromFloat(float64(t.OraclePrice)), decimal.NewFromFloat(float64(contract.TickSize))); berr != nil {
			return nil, errs.New(errs.CodeInvalidData, berr)
		}
	} else {
		p, perr := e.PrecPrice(m, price)
		if perr != nil {
			return nil, perr
		}
		if p <= 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "limit order requires a positive price")
		}
		reqPrice = utils.FmtFloat(p)
		l2Price = decimal.NewFromFloat(p)
	}
	l2, cerr := calcL2Order(contract, quote, size, l2Price, clientID, expireMs)
	if cerr != nil {
		return nil, errs.New(errs.CodeInvalidData, cerr)
	}
	isBuy := side == banexg.OdSideBuy
	td, cerr := orderTypedData(&meta.Global, wallet.Address(), req["accountId"].(string), contract, quote, isBuy, l2)
	if cerr != nil {
		return nil, errs.New(errs.CodeInvalidData, cerr)
	}
	sig, cerr := signOrder(wallet, td)
	if cerr != nil {
		return nil, errs.New(errs.CodeSignFail, cerr)
	}
	edgeType := "LIMIT"
	if isMarket {
		edgeType = "MARKET"
	}
	edgeSide := "SELL"
	if isBuy {
		edgeSide = "BUY"
	}
	body := orderBody(req["accountId"].(string), m.ID, edgeSide, edgeType, tif, reqPrice, utils.FmtFloat(amt), clientID, sig, reduceOnly, l2)
	if v, ok := req[banexg.ParamAccount]; ok {
		body[banexg.ParamAccount] = v
	}
	send.Mark(clientID)
	raw, err := e.request(MethodCreateOrder, body)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		OrderID utils.Str `json:"orderId"`
	}
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	now := e.MilliSeconds()
	res := &banexg.Order{
		ID: string(rsp.OrderID), ClientOrderID: clientID, Symbol: m.Symbol, Side: side, Type: odType,
		TimeInForce: tifOf(tif), PostOnly: tif == "POST_ONLY", ReduceOnly: reduceOnly, PositionSide: banexg.PosSideBoth,
		Status: banexg.OdStatusOpen, Amount: amt, Remaining: amt, Price: price, Timestamp: now, LastUpdateTimestamp: now,
		Datetime: utils.ISO8601(now),
	}
	if !isMarket {
		res.Price, _ = strconv.ParseFloat(reqPrice, 64)
	}
	return res, nil
}

// CancelOrder cancels by order id; with an empty id the clientOrderId param is used.
func (e *Edgex) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	cid := utils.GetMapVal(args, banexg.ParamClientOrderId, "")
	var method string
	var req map[string]interface{}
	switch {
	case id != "":
		method = MethodCancelByID
		req, err = e.acctParams(args, "orderIdList", []string{id})
	case cid != "":
		method = MethodCancelByCid
		req, err = e.acctParams(args, "clientOrderIdList", []string{cid})
	default:
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	if err != nil {
		return nil, err
	}
	if _, err = e.request(method, req); err != nil {
		return nil, err
	}
	// the final state arrives on the private stream
	return &banexg.Order{ID: id, ClientOrderID: cid, Symbol: m.Symbol, Status: banexg.OdStatusCanceling}, nil
}

func tifOf(tif string) string {
	switch tif {
	case "IMMEDIATE_OR_CANCEL":
		return banexg.TimeInForceIOC
	case "FILL_OR_KILL":
		return banexg.TimeInForceFOK
	case "POST_ONLY":
		return banexg.TimeInForcePO
	}
	return banexg.TimeInForceGTC
}

func typeOf(t string, postOnly bool) string {
	switch t {
	case "MARKET":
		return banexg.OdTypeMarket
	case "STOP_LIMIT":
		return banexg.OdTypeStopLimit
	case "STOP_MARKET":
		return banexg.OdTypeStopMarket
	case "TAKE_PROFIT_LIMIT":
		return banexg.OdTypeTakeProfitLimit
	case "TAKE_PROFIT_MARKET":
		return banexg.OdTypeTakeProfitMarket
	}
	return banexg.OdTypeLimit
}

func mapStatus(status string, filled float64) string {
	up := strings.ToUpper(status)
	switch {
	case up == "FILLED":
		return banexg.OdStatusFilled
	case up == "CANCELING":
		return banexg.OdStatusCanceling
	case strings.HasPrefix(up, "CANCEL"):
		return banexg.OdStatusCanceled
	case strings.Contains(up, "REJECT"):
		return banexg.OdStatusRejected
	case strings.Contains(up, "EXPIRE"):
		return banexg.OdStatusExpired
	}
	if filled > 0 {
		return banexg.OdStatusPartFilled
	}
	return banexg.OdStatusOpen // PENDING, OPEN, UNTRIGGERED
}

// filledOf returns the filled size and value of an order: settled (REST cumFill*) or matched (stream cumMatch*),
// whichever is larger.
func filledOf(o *Order) (size, value, fee float64) {
	return math.Max(float64(o.CumFillSize), float64(o.CumMatchSize)), math.Max(float64(o.CumFillValue), float64(o.CumMatchValue)),
		math.Max(float64(o.CumFillFee), float64(o.CumMatchFee))
}

func (e *Edgex) parseOrder(o *Order, info *banexg.Info) *banexg.Order {
	filled, value, fee := filledOf(o)
	amount := float64(o.Size)
	res := &banexg.Order{
		Info: info, ID: o.ID, ClientOrderID: o.ClientOrderID, Symbol: e.SymbolByID(o.ContractID, ""), Side: sideOf(o.Side),
		Type: typeOf(o.Type, o.TimeInForce == "POST_ONLY"), TimeInForce: tifOf(o.TimeInForce), PostOnly: o.TimeInForce == "POST_ONLY",
		ReduceOnly: o.ReduceOnly, PositionSide: banexg.PosSideBoth, Status: mapStatus(o.Status, filled),
		Price: float64(o.Price), TriggerPrice: float64(o.TriggerPrice), Amount: amount, Filled: filled, Cost: value,
		Remaining: math.Max(amount-filled, 0), Timestamp: msOf(o.CreatedTime), LastUpdateTimestamp: msOf(o.UpdatedTime),
	}
	if filled > 0 {
		res.Average = value / filled
	}
	if fee != 0 {
		res.Fee = &banexg.Fee{Currency: e.quoteOf(o.ContractID), Cost: fee}
	}
	if res.LastUpdateTimestamp == 0 {
		res.LastUpdateTimestamp = res.Timestamp
	}
	res.Datetime = utils.ISO8601(res.Timestamp)
	return res
}

func (e *Edgex) quoteOf(contractID string) string {
	if m := e.MarketByID(contractID, ""); m != nil {
		return m.Quote
	}
	return ""
}

func (e *Edgex) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, _, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	var method string
	var req map[string]interface{}
	if cid := utils.GetMapVal(args, banexg.ParamClientOrderId, ""); id != "" {
		method = MethodOrderByID
		req, err = e.acctParams(args, "orderIdList", id)
	} else if cid != "" {
		method = MethodOrderByCid
		req, err = e.acctParams(args, "clientOrderIdList", cid)
	} else {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	if err != nil {
		return nil, err
	}
	raw, err := e.request(method, req)
	if err != nil {
		return nil, err
	}
	rows, infos, err := utils.DecodeList[Order](raw)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "edgex order not found: %s", id)
	}
	return e.parseOrder(rows[0], infos[0]), nil
}

// listParams builds the filters of a paginated list request.
func (e *Edgex) listParams(args map[string]interface{}, symbol string, since int64, size int) (map[string]interface{}, *errs.Error) {
	req, err := e.acctParams(args, "size", strconv.Itoa(size))
	if err != nil {
		return nil, err
	}
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		req["filterContractIdList"] = m.ID
	}
	if since > 0 {
		req["filterStartCreatedTimeInclusive"] = strconv.FormatInt(since, 10)
	}
	if until := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		req["filterEndCreatedTimeExclusive"] = strconv.FormatInt(until, 10)
	}
	return req, nil
}

// pageAll walks a paginated endpoint (newest first) until limit rows are collected (limit <= 0: all pages).
func (e *Edgex) pageAll(method string, req map[string]interface{}, limit int, each func(raw []byte) *errs.Error) (int, *errs.Error) {
	total := 0
	for {
		rows, next, err := e.pageOf(method, req)
		if err != nil {
			return total, err
		}
		for _, r := range rows {
			if err = each(r); err != nil {
				return total, err
			}
		}
		total += len(rows)
		if next == "" || next == req["offsetData"] || len(rows) == 0 || (limit > 0 && total >= limit) {
			return total, nil
		}
		req["offsetData"] = next
	}
}

func (e *Edgex) decodeOrders(method string, req map[string]interface{}, limit int) ([]*banexg.Order, int, *errs.Error) {
	var orders []*banexg.Order
	n, err := e.pageAll(method, req, limit, func(raw []byte) *errs.Error {
		o, info, err := utils.DecodeItem[Order](raw)
		if err != nil {
			return err
		}
		orders = append(orders, e.parseOrder(o, info))
		return nil
	})
	return orders, n, err
}

func (e *Edgex) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	req, err := e.listParams(args, symbol, since, 200)
	if err != nil {
		return nil, err
	}
	orders, _, err := e.decodeOrders(MethodActiveOrders, req, 0)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(orders, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	if limit > 0 && len(orders) > limit {
		if utils.GetMapVal(args, banexg.ParamFullSnapshot, false) {
			return nil, errs.NewMsg(errs.CodeInvalidData, "open orders exceed limit %d", limit)
		}
		orders = orders[:limit]
	}
	return orders, nil
}

// FetchOrders reads the order history ascending by creation time (open orders included); without limit the
// latest 500 are returned.
func (e *Edgex) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 500
	}
	req, err := e.listParams(args, symbol, since, 100)
	if err != nil {
		return nil, err
	}
	orders, _, err := e.decodeOrders(MethodHistOrders, req, limit)
	if err != nil {
		return nil, err
	}
	areq, err := e.listParams(args, symbol, since, 200)
	if err != nil {
		return nil, err
	}
	active, _, err := e.decodeOrders(MethodActiveOrders, areq, 0)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(orders))
	for _, o := range orders {
		seen[o.ID] = true
	}
	for _, o := range active {
		if !seen[o.ID] {
			orders = append(orders, o)
		}
	}
	slices.SortStableFunc(orders, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	if len(orders) > limit {
		orders = orders[len(orders)-limit:]
	}
	return orders, nil
}

func (e *Edgex) parseFill(f *Fill, info *banexg.Info) *banexg.MyTrade {
	price, size := float64(f.FillPrice), float64(f.FillSize)
	ts := msOf(f.MatchTime)
	if ts == 0 {
		ts = msOf(f.CreatedTime)
	}
	maker := f.Direction == "MAKER"
	return &banexg.MyTrade{
		Trade: banexg.Trade{
			ID: f.ID, Symbol: e.SymbolByID(f.ContractID, ""), Side: sideOf(f.OrderSide), Type: banexg.OdTypeLimit,
			Amount: size, Price: price, Cost: float64(f.FillValue), Order: f.OrderID, Timestamp: ts, Maker: maker,
			Fee: &banexg.Fee{IsMaker: maker, Currency: e.quoteOf(f.ContractID), Cost: float64(f.FillFee)}, Info: info,
		},
		PosSide: banexg.PosSideBoth, Info: info,
	}
}

// FetchMyTrades reads the fills ascending by time; without limit the latest 500 fills are returned.
func (e *Edgex) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 500
	}
	req, err := e.listParams(args, symbol, since, 100)
	if err != nil {
		return nil, err
	}
	var res []*banexg.MyTrade
	if _, err = e.pageAll(MethodFills, req, limit, func(raw []byte) *errs.Error {
		f, info, err := utils.DecodeItem[Fill](raw)
		if err != nil {
			return err
		}
		res = append(res, e.parseFill(f, info))
		return nil
	}); err != nil {
		return nil, err
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}
