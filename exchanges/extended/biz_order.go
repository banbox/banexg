package extended

import (
	"cmp"
	"encoding/json"
	"math/big"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/shopspring/decimal"
)

// trigSpec is the trigger of a conditional order.
type trigSpec struct {
	price     decimal.Decimal
	priceType string // LAST, MARK or INDEX
	dir       string // UP or DOWN
	exec      string // LIMIT or MARKET
}

// orderSpec is a validated order ready to be signed.
type orderSpec struct {
	market     string
	side       string // BUY or SELL
	wireType   string // LIMIT, MARKET or CONDITIONAL
	qty, price decimal.Decimal
	tif        string // GTT or IOC
	postOnly   bool
	reduceOnly bool
	trig       *trigSpec
	fee        decimal.Decimal
	feeText    string
	expiryMs   int64
	nonce      int64
	slippage   float64
	stp        string
	externalID string // "" = the order hash
	cancelID   string // external id of the order this one replaces
	rfq        bool
}

var orderTypes = []string{banexg.OdTypeLimit, banexg.OdTypeMarket, banexg.OdTypeStopLimit, banexg.OdTypeStopMarket,
	banexg.OdTypeTakeProfitLimit, banexg.OdTypeTakeProfitMarket}

func decOf(v float64) decimal.Decimal {
	d, _ := decimal.NewFromString(utils.FmtFloat(v))
	return d
}

// triggerDir derives the direction in which the trigger price is reached: a stop (also a plain trigger) of a sell is
// reached downwards and of a buy upwards (breakout entry), a take profit the other way round.
func triggerDir(takeProfit bool, side string) string {
	if (side == "SELL") != takeProfit {
		return "DOWN"
	}
	return "UP"
}

// tifOf resolves the time in force of an order.
func tifOf(tif string) (string, *errs.Error) {
	switch tif {
	case "", banexg.TimeInForceGTC, "GTT":
		return "GTT", nil
	case banexg.TimeInForceIOC:
		return "IOC", nil
	}
	return "", errs.NewMsg(banexg.TifCode(tif), "unsupported timeInForce for extended (GTC/IOC/PO)")
}

// newSpec builds the spec of a new order from the arguments of CreateOrder; the bound price of market
// executions is left to the caller (zero price).
func (e *Extended) newSpec(m *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (*orderSpec, *errs.Error) {
	side = strings.ToUpper(side)
	if side != "BUY" && side != "SELL" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	if !slices.Contains(orderTypes, odType) {
		return nil, errs.NewMsg(errs.CodeNotSupport, "extended supports limit/market and stop/take_profit orders, got: %s", odType)
	}
	if err := banexg.RejectRenamed(args, "triggerPriceType", banexg.ParamTriggerBy, "expiryEpochMillis", banexg.ParamGoodTillDate,
		"selfTradeProtectionLevel", banexg.ParamSelfTradePrevention); err != nil {
		return nil, err
	}
	isMarket := banexg.IsMarketOrder(odType)
	_, hasSlippage := args[banexg.ParamSlippage]
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly|
		banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdTriggerBy|banexg.OrdTriggerDir|banexg.OrdSlippage|banexg.OrdGTD|banexg.OrdSTP)
	if err != nil {
		return nil, err
	}
	trigger, isTP, err := opts.OneTrigger(odType)
	if err != nil {
		return nil, err
	}
	tif, err := tifOf(opts.TimeInForce)
	if err != nil {
		return nil, err
	}
	if isMarket {
		if opts.PostOnly {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "market executions cannot be post only")
		}
		if trigger <= 0 {
			tif = "IOC" // market orders must be IOC
		}
	}
	amt, err := e.PrecAmount(m, amount)
	if err != nil {
		return nil, err
	}
	if amt <= 0 || amt < float64(m.Limits.Amount.Min) {
		return nil, errs.NewMsg(errs.CodePrecisionViolation, "amount %v below the min size %v of %s", amount, m.Limits.Amount.Min, m.Symbol)
	}
	sp := &orderSpec{market: m.ID, side: side, wireType: "LIMIT", qty: decOf(amt), tif: tif, postOnly: opts.PostOnly,
		reduceOnly: opts.ReduceOnly, stp: cmp.Or(opts.SelfTradePrevention, defSTP), externalID: opts.ClientOrderID,
		expiryMs: opts.GoodTillDate, slippage: defSlippage}
	if hasSlippage {
		sp.slippage = opts.Slippage
	}
	if isMarket {
		sp.wireType = "MARKET"
	} else {
		p, err := e.PrecPrice(m, price)
		if err != nil {
			return nil, err
		}
		if p <= 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "limit orders require a positive price")
		}
		sp.price = decOf(p)
	}
	if trigger > 0 {
		tp, err := e.PrecPrice(m, trigger)
		if err != nil {
			return nil, err
		}
		if opts.PostOnly {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "conditional orders cannot be post only")
		}
		exec := "LIMIT"
		if isMarket {
			exec = "MARKET"
		}
		by, ok := triggerPrices[cmp.Or(opts.TriggerBy, banexg.TriggerByLast)]
		if !ok {
			return nil, errs.NewMsg(errs.CodeNotSupport, "extended triggers on the last, mark or index price, got %s", opts.TriggerBy)
		}
		dir := strings.ToUpper(opts.TriggerDirection)
		if dir == "" {
			dir = triggerDir(isTP, side)
		}
		sp.wireType = "CONDITIONAL"
		sp.trig = &trigSpec{price: decOf(tp), priceType: by, dir: dir, exec: exec}
		if opts.TriggerPrice == 0 { // stopLossPrice / takeProfitPrice protect a position
			sp.reduceOnly = true
		}
	}
	return sp, nil
}

// applyCommon sets the fee, expiry and nonce shared by new and replacing orders.
func (e *Extended) applyCommon(sp *orderSpec, args map[string]interface{}) *errs.Error {
	sp.feeText = utils.PopMapVal(args, ParamFee, "")
	if sp.feeText == "" {
		sp.feeText = defFee
	}
	var err error
	if sp.fee, err = decimal.NewFromString(sp.feeText); err != nil || sp.fee.Sign() < 0 {
		return errs.NewMsg(errs.CodeParamInvalid, "invalid fee %q", sp.feeText)
	}
	if sp.expiryMs <= 0 {
		sp.expiryMs = e.VenueMilliSeconds() + defExpiry.Milliseconds()
	}
	if sp.nonce == 0 {
		sp.nonce = rand.Int64N(maxNonce) + 1 // the API accepts 1 .. 2^31
	}
	return nil
}

// boundPrice sets the worst accepted price of a market execution: the reference price moved by the slippage,
// rounded outwards to the tick. ref is the trigger price of conditional orders, else the best opposite price.
func boundPrice(side string, ref decimal.Decimal, slippage float64, tick float64) decimal.Decimal {
	slip := decOf(slippage)
	t := decOf(tick)
	if side == "BUY" {
		p := ref.Mul(decimal.NewFromInt(1).Add(slip))
		return p.Div(t).Ceil().Mul(t)
	}
	p := ref.Mul(decimal.NewFromInt(1).Sub(slip))
	return p.Div(t).Floor().Mul(t)
}

// refPrice reads the best opposite price (or the last price) of a market.
func (e *Extended) refPrice(m *banexg.Market, side string) (decimal.Decimal, *errs.Error) {
	rows, _, err := e.listMarkets([]string{m.ID})
	if err != nil {
		return decimal.Zero, err
	}
	i := slices.IndexFunc(rows, func(r *Market) bool { return r.Name == m.ID })
	if i < 0 {
		return decimal.Zero, errs.NewMsg(errs.CodeDataNotFound, "no market data for %s", m.ID)
	}
	s := rows[i].Stats
	px := float64(s.AskPrice)
	if side == "SELL" {
		px = float64(s.BidPrice)
	}
	if px <= 0 {
		px = float64(s.LastPrice)
	}
	if px <= 0 {
		return decimal.Zero, errs.NewMsg(errs.CodeDataNotFound, "no reference price for %s", m.ID)
	}
	return decOf(px), nil
}

// fillBound sets the price of a market execution from the user price, the trigger price or the book.
func (e *Extended) fillBound(m *banexg.Market, sp *orderSpec, price float64) *errs.Error {
	if !sp.price.IsZero() || sp.wireType == "LIMIT" || sp.trig != nil && sp.trig.exec == "LIMIT" {
		return nil
	}
	if price > 0 { // explicit worst price
		p, err := e.PrecPrice(m, price)
		sp.price = decOf(p)
		return err
	}
	ref := decimal.Zero
	if sp.trig != nil {
		ref = sp.trig.price
	} else {
		var err *errs.Error
		if ref, err = e.refPrice(m, sp.side); err != nil {
			return err
		}
	}
	sp.price = boundPrice(sp.side, ref, sp.slippage, m.Precision.Price)
	return nil
}

// l2Of reads the StarkEx asset configuration and the RFQ flag of a market.
func l2Of(m *banexg.Market) (*l2Config, bool, *errs.Error) {
	raw, _ := json.Marshal(m.Info)
	var it Market
	if err := json.Unmarshal(raw, &it); err != nil || it.L2.SyntheticResolution <= 0 || it.L2.CollateralResolution <= 0 {
		return nil, false, errs.NewMsg(errs.CodeInvalidData, "market %s lacks l2Config", m.ID)
	}
	return &it.L2, it.IsRfq, nil
}

// buildBody signs the order and builds the request body. It returns the body and the order hash.
func buildBody(a *acct, d *Domain, l2 *l2Config, sp *orderSpec) (map[string]interface{}, *big.Int, error) {
	isBuy := sp.side == "BUY"
	base, quote, fee := settleAmounts(isBuy, sp.qty, sp.price, sp.fee, l2.SyntheticResolution, l2.CollateralResolution)
	baseAsset, err := parseHexID(l2.SyntheticID)
	if err != nil {
		return nil, nil, err
	}
	colAsset, err := parseHexID(l2.CollateralID)
	if err != nil {
		return nil, nil, err
	}
	st := &settlement{PositionID: a.vault, BaseAsset: baseAsset, BaseAmount: base, QuoteAsset: colAsset, QuoteAmount: quote,
		FeeAsset: colAsset, FeeAmount: fee, Expiration: (sp.expiryMs+999)/1000 + settleBuffer, Salt: sp.nonce}
	h := orderHash(d, a.pub, st)
	r, s, err := signHash(h, a.priv)
	if err != nil {
		return nil, nil, err
	}
	id := sp.externalID
	if id == "" {
		id = h.String()
	}
	body := map[string]interface{}{
		"id": id, "market": sp.market, "type": sp.wireType, "side": sp.side, "qty": sp.qty.String(), "price": sp.price.String(),
		"reduceOnly": sp.reduceOnly, "postOnly": sp.postOnly, "timeInForce": sp.tif, "expiryEpochMillis": sp.expiryMs,
		"fee": sp.fee.String(), "nonce": strconv.FormatInt(sp.nonce, 10), "selfTradeProtectionLevel": sp.stp,
		"settlement": map[string]interface{}{
			"signature":          map[string]interface{}{"r": hexOf(r), "s": hexOf(s)},
			"starkKey":           a.pubHex(),
			"collateralPosition": strconv.FormatInt(a.vault, 10),
		},
		"debuggingAmounts": map[string]interface{}{"collateralAmount": quote.String(), "feeAmount": fee.String(), "syntheticAmount": base.String()},
	}
	if sp.cancelID != "" {
		body["cancelId"] = sp.cancelID
	}
	if t := sp.trig; t != nil {
		body["trigger"] = map[string]interface{}{"triggerPrice": t.price.String(), "triggerPriceType": t.priceType,
			"direction": t.dir, "executionPriceType": t.exec}
	}
	return body, h, nil
}

func parseHexID(s string) (*big.Int, error) {
	v, ok := new(big.Int).SetString(strings.TrimPrefix(s, "0x"), 16)
	if !ok {
		return nil, errs.NewMsg(errs.CodeInvalidData, "invalid asset id %q", s)
	}
	return v, nil
}

// submit signs and posts an order.
func (e *Extended) submit(m *banexg.Market, sp *orderSpec, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	l2, rfq, err := l2Of(m)
	if err != nil {
		return nil, err
	}
	if rfq && (sp.postOnly) {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "post only orders are not supported on RFQ markets")
	}
	sp.rfq = rfq
	accName := e.GetAccName(args)
	a, err := e.account(accName)
	if err != nil {
		return nil, err
	}
	d, err := e.signingDomain()
	if err != nil {
		return nil, err
	}
	body, _, serr := buildBody(a, d, l2, sp)
	if serr != nil {
		return nil, errs.New(errs.CodeSignFail, serr)
	}
	method := MethodCreate
	if rfq {
		method = MethodCreateRfq
	}
	text, err := e.CallApi(method, method, banexg.AccParams(args, mapToKV(body)...))
	if err != nil {
		return nil, err
	}
	placed, _, err := decodeData[placedOrder](text)
	if err != nil {
		return nil, err
	}
	return e.orderOfSpec(m, sp, body["id"].(string), placed), nil
}

func mapToKV(m map[string]interface{}) []interface{} {
	kv := make([]interface{}, 0, len(m)*2)
	for k, v := range m {
		kv = append(kv, k, v)
	}
	return kv
}

// orderOfSpec is the order as accepted by the API; the final state arrives on the account stream.
func (e *Extended) orderOfSpec(m *banexg.Market, sp *orderSpec, extID string, placed *placedOrder) *banexg.Order {
	now := e.MilliSeconds()
	od := &banexg.Order{
		ID: string(placed.ID), ClientOrderID: extID, Symbol: m.Symbol, Side: sideOf(sp.side), Status: banexg.OdStatusOpen,
		PositionSide: banexg.PosSideBoth, Price: floatOf(sp.price), Amount: floatOf(sp.qty), Remaining: floatOf(sp.qty),
		Timestamp: now, LastUpdateTimestamp: now, ReduceOnly: sp.reduceOnly, PostOnly: sp.postOnly, Datetime: utils.ISO8601(now),
		Type: typeNameOf(sp.wireType, sp.postOnly, sp.trig),
	}
	if sp.tif == "IOC" {
		od.TimeInForce = banexg.TimeInForceIOC
	} else if sp.postOnly {
		od.TimeInForce = banexg.TimeInForcePO
	} else {
		od.TimeInForce = banexg.TimeInForceGTC
	}
	if sp.trig != nil {
		od.TriggerPrice = floatOf(sp.trig.price)
	}
	return od
}

func floatOf(d decimal.Decimal) float64 {
	f, _ := d.Float64()
	return f
}

func typeNameOf(wire string, postOnly bool, t *trigSpec) string {
	switch {
	case wire == "MARKET":
		return banexg.OdTypeMarket
	case wire == "LIMIT":
		return banexg.OdTypeLimit
	case wire == "CONDITIONAL" && t != nil && t.exec == "MARKET":
		return banexg.OdTypeStopMarket
	case wire == "CONDITIONAL":
		return banexg.OdTypeStopLimit
	}
	return strings.ToLower(wire)
}

// CreateOrder places a signed order. Order types: limit, market (an IOC order bounded by slippage),
// stop_limit / stop_market with params triggerPrice or stopLossPrice, take_profit(_limit/_market)
// with takeProfitPrice (these are conditional orders; a limit or market order given one of the trigger params
// becomes conditional too). For market executions price is the worst accepted price, derived from the book
// (or the trigger price) and the slippage when 0.
// params: clientOrderId, postOnly, reduceOnly, timeInForce (GTC/IOC/PO), fee, slippage, goodTillDate,
// selfTradePrevention (DISABLED/ACCOUNT/CLIENT), triggerBy (last/mark/index), triggerDirection (up/down).
func (e *Extended) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	sp, err := e.newSpec(m, odType, side, amount, price, args)
	if err != nil {
		return nil, err
	}
	if err = e.applyCommon(sp, args); err != nil {
		return nil, err
	}
	if err = e.fillBound(m, sp, price); err != nil {
		return nil, err
	}
	send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
	return e.submit(m, sp, args)
}

// CancelOrder cancels an order by id, or by params clientOrderId (the external id) when id is empty. The
// cancellation is asynchronous: the status is canceling and the final state arrives on the account stream.
func (e *Extended) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	cid := utils.GetMapVal(args, banexg.ParamClientOrderId, "")
	var method string
	req := banexg.AccParams(args)
	switch {
	case id != "":
		method, req["id"] = MethodCancelByID, id
	case cid != "":
		method, req["externalId"] = MethodCancelExt, cid
	default:
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	if _, err := e.CallApi(method, method, req); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, ClientOrderID: cid, Symbol: symbol, Status: banexg.OdStatusCanceling}, nil
}

// EditOrder replaces an open order: a new order signed with the changed price and size is sent with cancelId set
// to the external id of the old one (the exchange cancels the old order atomically). The replacement has a new
// id. Missing amount or price keep the current value; params as for CreateOrder (fee, expiry ... default).
func (e *Extended) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	text, err := e.CallApi(MethodOrderByID, MethodOrderByID, banexg.AccParams(args, "id", orderId))
	if err != nil {
		return nil, err
	}
	cur, _, err := decodeData[Order](text)
	if err != nil {
		return nil, err
	}
	if cur.Type == "TPSL" || cur.Type == "TWAP" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "extended EditOrder supports limit and conditional orders, got %s", cur.Type)
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdGTD|banexg.OrdSTP)
	if err != nil {
		return nil, err
	}
	sp := &orderSpec{market: m.ID, side: cur.Side, wireType: cur.Type, tif: "GTT", postOnly: cur.PostOnly, reduceOnly: cur.ReduceOnly,
		stp: cmp.Or(opts.SelfTradePrevention, defSTP), cancelID: string(cur.ExternalID), externalID: opts.ClientOrderID,
		expiryMs: opts.GoodTillDate}
	if cur.TimeInForce == "IOC" {
		sp.tif = "IOC"
	}
	if side != "" {
		sp.side = strings.ToUpper(side)
	}
	qty, px := float64(cur.Qty), float64(cur.Price)
	if amount > 0 {
		qty = amount
	}
	if price > 0 {
		px = price
	}
	if qty, err = e.PrecAmount(m, qty); err != nil {
		return nil, err
	}
	if px, err = e.PrecPrice(m, px); err != nil {
		return nil, err
	}
	sp.qty, sp.price = decOf(qty), decOf(px)
	if t := cur.Trigger; t != nil {
		sp.trig = &trigSpec{price: decOf(float64(t.TriggerPrice)), priceType: t.PriceType, dir: t.Direction, exec: t.ExecType}
	}
	if err = e.applyCommon(sp, args); err != nil {
		return nil, err
	}
	return e.submit(m, sp, args)
}

var statusNames = map[string]string{
	"NEW": banexg.OdStatusOpen, "UNTRIGGERED": banexg.OdStatusOpen, "PARTIALLY_FILLED": banexg.OdStatusPartFilled,
	"FILLED": banexg.OdStatusFilled, "CANCELLED": banexg.OdStatusCanceled, "EXPIRED": banexg.OdStatusExpired,
	"REJECTED": banexg.OdStatusRejected,
}

func (e *Extended) parseOrder(o *Order, info *banexg.Info) *banexg.Order {
	size, filled, avg := float64(o.Qty), float64(o.FilledQty), float64(o.AveragePrice)
	status := statusNames[o.Status]
	if status == "" {
		status = strings.ToLower(o.Status)
	}
	res := &banexg.Order{
		Info: info, ID: string(o.ID), ClientOrderID: string(o.ExternalID), Symbol: e.SymbolByID(o.Market, ""), Side: sideOf(o.Side),
		Status: status, PositionSide: banexg.PosSideBoth, Price: float64(o.Price), Amount: size, Filled: filled,
		Remaining: max(size-filled-float64(o.CancelledQty), 0), Average: avg, Cost: filled * avg, PostOnly: o.PostOnly, ReduceOnly: o.ReduceOnly,
		Timestamp: o.CreatedTime, LastUpdateTimestamp: o.UpdatedTime,
	}
	if banexg.IsOrderDone(status) {
		res.Remaining = 0
	}
	if fee := float64(o.PayedFee); fee != 0 {
		res.Fee = &banexg.Fee{Currency: defCollateral, Cost: fee}
	}
	var exec *trigSpec
	if o.Trigger != nil {
		exec = &trigSpec{exec: o.Trigger.ExecType, price: decOf(float64(o.Trigger.TriggerPrice))}
		res.TriggerPrice = float64(o.Trigger.TriggerPrice)
	}
	res.Type = typeNameOf(o.Type, o.PostOnly, exec)
	switch {
	case o.TimeInForce == "IOC":
		res.TimeInForce = banexg.TimeInForceIOC
	case o.PostOnly:
		res.TimeInForce = banexg.TimeInForcePO
	default:
		res.TimeInForce = banexg.TimeInForceGTC
	}
	if res.LastUpdateTimestamp == 0 {
		res.LastUpdateTimestamp = res.Timestamp
	}
	res.Datetime = utils.ISO8601(res.Timestamp)
	return res
}

// decodeOrders decodes a response whose data is one order or a list of orders.
func (e *Extended) decodeOrders(text string) ([]*banexg.Order, *errs.Error) {
	var env envelope
	if err := utils.UnmarshalTo([]byte(text), &env); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(string(env.Data))
	if !strings.HasPrefix(raw, "[") {
		raw = "[" + raw + "]"
	}
	rows, infos, err := utils.DecodeList[Order](json.RawMessage(raw))
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, len(rows))
	for i, r := range rows {
		res[i] = e.parseOrder(r, infos[i])
	}
	return res, nil
}

// FetchOrder reads an order by id, or by params clientOrderId (the external id).
func (e *Extended) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	cid := utils.GetMapVal(args, banexg.ParamClientOrderId, "")
	req := banexg.AccParams(args)
	method := MethodOrderByID
	switch {
	case id != "":
		req["id"] = id
	case cid != "":
		method, req["externalId"] = MethodOrderByExt, cid
	default:
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	text, err := e.CallApi(method, method, req)
	if err != nil {
		return nil, err
	}
	orders, err := e.decodeOrders(text)
	if err != nil {
		return nil, err
	}
	if len(orders) == 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order not found")
	}
	return orders[0], nil
}

func (e *Extended) marketFilter(req map[string]interface{}, symbol string) *errs.Error {
	if symbol == "" {
		return nil
	}
	m, err := e.GetMarket(symbol)
	if err != nil {
		return err
	}
	req["market"] = []string{m.ID}
	return nil
}

// FetchOpenOrders reads the open orders (new, partially filled and untriggered), oldest first.
func (e *Extended) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	req := banexg.AccParams(args)
	if err := e.marketFilter(req, symbol); err != nil {
		return nil, err
	}
	text, err := e.CallApi(MethodOpenOrders, MethodOpenOrders, req)
	if err != nil {
		return nil, err
	}
	all, err := e.decodeOrders(text)
	if err != nil {
		return nil, err
	}
	orders := make([]*banexg.Order, 0, len(all))
	for _, od := range all {
		if od.Timestamp >= since {
			orders = append(orders, od)
		}
	}
	sortBy(orders, func(o *banexg.Order) int64 { return o.Timestamp })
	if limit > 0 && len(orders) > limit {
		if utils.GetMapVal(args, banexg.ParamFullSnapshot, false) {
			return nil, errs.NewMsg(errs.CodeInvalidData, "open orders exceed limit %d", limit)
		}
		orders = orders[:limit]
	}
	return orders, nil
}

// FetchOrders reads the closed order history (filled, cancelled, rejected, expired) ascending by creation
// time; without limit the latest 100. Unfilled closed orders are kept for 7 days only.
func (e *Extended) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defPageLimit
	}
	base := banexg.AccParams(args)
	if err := e.marketFilter(base, symbol); err != nil {
		return nil, err
	}
	until := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	var res []*banexg.Order
	err := e.pagedRows(MethodOrderHist, base, limit, func(text string) (int, bool, *errs.Error) {
		rows, err := e.decodeOrders(text)
		if err != nil {
			return 0, false, err
		}
		done := false
		for _, od := range rows {
			if since > 0 && od.Timestamp < since {
				done = true // newest first: everything after this is older
				continue
			}
			if until <= 0 || od.Timestamp < until {
				res = append(res, od)
			}
		}
		return len(rows), done, nil
	})
	if err != nil {
		return nil, err
	}
	sortBy(res, func(o *banexg.Order) int64 { return o.Timestamp })
	if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}

func (e *Extended) parseMyTrade(t *MyTrade, info *banexg.Info) *banexg.MyTrade {
	price, qty := float64(t.Price), float64(t.Qty)
	ext := string(t.ExtOrderID)
	if ext == "" {
		ext = string(t.ExternalID)
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{
			ID: string(t.ID), Symbol: e.SymbolByID(t.Market, ""), Side: sideOf(t.Side), Type: banexg.OdTypeLimit, Amount: qty,
			Price: price, Cost: qty * price, Order: string(t.OrderID), Timestamp: t.CreatedAt, Maker: !t.IsTaker,
			Fee: &banexg.Fee{IsMaker: !t.IsTaker, Currency: defCollateral, Cost: float64(t.Fee)}, Info: info,
		},
		ClientID: ext, PosSide: banexg.PosSideBoth, Info: info,
	}
}

// FetchMyTrades reads the fills ascending by time; without limit the latest 100.
// params: banexg.ParamUntil is the end time in ms.
func (e *Extended) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defPageLimit
	}
	base := banexg.AccParams(args)
	if err := e.marketFilter(base, symbol); err != nil {
		return nil, err
	}
	if until := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		base["endTime"] = until
	}
	var res []*banexg.MyTrade
	err := e.pagedRows(MethodMyTrades, base, limit, func(text string) (int, bool, *errs.Error) {
		rows, infos, err := decodeList[MyTrade](text)
		if err != nil {
			return 0, false, err
		}
		done := false
		for i, r := range rows {
			if since > 0 && r.CreatedAt < since {
				done = true
				continue
			}
			res = append(res, e.parseMyTrade(r, infos[i]))
		}
		return len(rows), done, nil
	})
	if err != nil {
		return nil, err
	}
	sortBy(res, func(t *banexg.MyTrade) int64 { return t.Timestamp })
	if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}
