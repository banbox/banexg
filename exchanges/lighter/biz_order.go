package lighter

import (
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// orderPlan is a validated order ready to sign.
type orderPlan struct {
	req   createOrderReq
	trig  float64
	price float64
}

// wireOrderType maps banexg order types and trigger params to Lighter's order type and default time in force.
func wireOrderType(odType string, opts *banexg.OrderOpts) (typ uint8, tif uint8, trig float64, err *errs.Error) {
	trig, isTP, err := opts.OneTrigger(odType)
	if err != nil {
		return 0, 0, 0, err
	}
	isLimit := odType != banexg.OdTypeMarket
	switch {
	case trig > 0 && isTP:
		return pick[uint8](isLimit, orderTypeTakeProfL, orderTypeTakeProf), pick[uint8](isLimit, tifGTT, tifIOC), trig, nil
	case trig > 0:
		return pick[uint8](isLimit, orderTypeStopLossL, orderTypeStopLoss), pick[uint8](isLimit, tifGTT, tifIOC), trig, nil
	case isLimit:
		return orderTypeLimit, tifGTT, 0, nil
	}
	return orderTypeMarket, tifIOC, 0, nil
}

func pick[T any](c bool, a, b T) T {
	if c {
		return a
	}
	return b
}

// bandPrice is the worst acceptable price of a market style order: ref moved by slippage against the taker.
func bandPrice(ref float64, isBuy bool, slip float64) float64 {
	if isBuy {
		return ref * (1 + slip)
	}
	return ref * (1 - slip)
}

func (e *Lighter) planOrder(market *banexg.Market, odType, side string, amount, price float64, args map[string]interface{}) (*orderPlan, *errs.Error) {
	side = strings.ToLower(side)
	if side != banexg.OdSideBuy && side != banexg.OdSideSell {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	if odType != banexg.OdTypeLimit && odType != banexg.OdTypeMarket {
		return nil, errs.NewMsg(errs.CodeNotSupport, "unsupported order type: %s", odType)
	}
	if market.Spot {
		return nil, errs.NewMsg(errs.CodeNotSupport, "spot trading is not implemented (perpetual markets only)")
	}
	if err := banexg.RejectRenamed(args, "orderExpiry", banexg.ParamGoodTillDate); err != nil {
		return nil, err
	}
	if err := banexg.CheckLimitPrice(odType, price); err != nil {
		return nil, err
	}
	_, hasSlippage := args[banexg.ParamSlippage]
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly|
		banexg.OrdTrigger|banexg.OrdSLTP|banexg.OrdSlippage|banexg.OrdGTD)
	if err != nil {
		return nil, err
	}
	typ, tif, trig, err := wireOrderType(odType, opts)
	if err != nil {
		return nil, err
	}
	switch opts.TimeInForce {
	case "", banexg.TimeInForceGTC:
	case banexg.TimeInForceIOC:
		tif = tifIOC
	default:
		return nil, errs.NewMsg(banexg.TifCode(opts.TimeInForce), "time in force not supported by Lighter (GTC/IOC/PO only)")
	}
	if opts.PostOnly {
		if typ != orderTypeLimit {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "postOnly applies to plain limit orders only")
		}
		tif = tifPostOnly
	}
	slip := defSlippage
	if hasSlippage {
		slip = opts.Slippage
	}
	if typ == orderTypeMarket || typ == orderTypeStopLoss || typ == orderTypeTakeProf {
		// price is Lighter's worst acceptable price: a given price is a reference moved by the slippage band
		// (params slippage, default 5%; slippage 0 uses the price as is), else the trigger or last price is used
		ref := price
		if ref <= 0 {
			ref = trig
		}
		if ref <= 0 {
			rows, err := e.fetchDetails(marketIndex(market))
			if err != nil || len(rows.Perps) == 0 {
				return nil, errs.NewMsg(errs.CodeParamRequired, "price required: could not read the last price for the slippage band")
			}
			ref = fnum(rows.Perps[0].LastPrice)
		}
		price = bandPrice(ref, side == banexg.OdSideBuy, slip)
	}
	if price <= 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "price required for limit orders")
	}
	amt, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	base := scaled(amt, marketInfoInt(market, "size_decimals"))
	if base <= 0 || (market.Limits.Amount.Min > 0 && amt < market.Limits.Amount.Min) {
		return nil, errs.NewMsg(errs.CodePrecisionViolation, "amount %v below the minimum %v", amount, market.Limits.Amount.Min)
	}
	pd := marketInfoInt(market, "price_decimals")
	req := createOrderReq{
		MarketIndex: marketIndex(market), BaseAmount: base, Price: uint32(scaled(price, pd)), Type: typ, TimeInForce: tif,
		TriggerPrice: uint32(scaled(trig, pd)),
		ReduceOnly:   uint8(pick(opts.ReduceOnly, 1, 0)),
		IsAsk:        uint8(pick(side == banexg.OdSideSell, 1, 0)),
	}
	if tif != tifIOC {
		req.OrderExpiry = e.VenueMilliSeconds() + defOrderTTLMs
		if opts.GoodTillDate > 0 {
			req.OrderExpiry = opts.GoodTillDate
		}
	}
	if cid := opts.ClientOrderID; cid != "" {
		n, perr := strconv.ParseInt(cid, 10, 64)
		if perr != nil || n <= 0 || n > maxClientOrdIdx {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "clientOrderId must be an integer in 1..%d", int64(maxClientOrdIdx))
		}
		req.ClientOrderIndex = n
	} else {
		req.ClientOrderIndex = e.newClientIndex()
	}
	return &orderPlan{req: req, trig: trig, price: price}, nil
}

// CreateOrder signs and submits a perpetual order. Lighter acknowledges only that the transaction was queued;
// the returned Order carries the client order index as ID (usable with CancelOrder/EditOrder/FetchOrder).
func (e *Lighter) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	plan, err := e.planOrder(market, odType, strings.ToLower(side), amount, price, args)
	if err != nil {
		return nil, err
	}
	send.Mark(itoa(plan.req.ClientOrderIndex))
	if _, err = e.sendTx(args, func(c txCommon, ks keySigner) (*signedTx, error) { return signCreateOrder(ks, c, &plan.req) }); err != nil {
		return nil, err
	}
	r := &plan.req
	id := itoa(r.ClientOrderIndex)
	return &banexg.Order{
		ID: id, ClientOrderID: id, Symbol: market.Symbol, Type: odType, Side: strings.ToLower(side), PositionSide: banexg.PosSideBoth, Status: banexg.OdStatusOpen,
		Price: plan.price, Amount: amount, Remaining: amount, TriggerPrice: plan.trig, ReduceOnly: r.ReduceOnly == 1,
		PostOnly: r.TimeInForce == tifPostOnly, Timestamp: e.MilliSeconds(),
	}, nil
}

func parseIndex(id string) (int64, *errs.Error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, errs.NewMsg(errs.CodeParamInvalid, "invalid order id: %q", id)
	}
	return n, nil
}

// CancelOrder cancels by order index or client order index (the two ranges do not overlap).
func (e *Lighter) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	e.HurryClock() // never wait for a clock measurement to cancel
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if id == "" {
		id = utils.PopMapVal(args, banexg.ParamClientOrderId, "")
	}
	idx, err := parseIndex(id)
	if err != nil {
		return nil, err
	}
	if _, err = e.sendTx(args, func(c txCommon, ks keySigner) (*signedTx, error) {
		return signCancelOrder(ks, c, marketIndex(market), idx)
	}); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, Symbol: market.Symbol, Status: banexg.OdStatusCanceling, Timestamp: e.MilliSeconds()}, nil
}

// EditOrder modifies price and amount (and trigger price via params) of a resting order in place.
func (e *Lighter) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	idx, err := parseIndex(orderId)
	if err != nil {
		return nil, err
	}
	amt, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	pd := marketInfoInt(market, "price_decimals")
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdTrigger)
	if err != nil {
		return nil, err
	}
	trig := opts.TriggerPrice
	base, px, tr := scaled(amt, marketInfoInt(market, "size_decimals")), uint32(scaled(price, pd)), uint32(scaled(trig, pd))
	if base <= 0 || px == 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "amount and price must be positive")
	}
	if _, err = e.sendTx(args, func(c txCommon, ks keySigner) (*signedTx, error) {
		return signModifyOrder(ks, c, marketIndex(market), idx, base, px, tr)
	}); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: orderId, Symbol: market.Symbol, Side: strings.ToLower(side), PositionSide: banexg.PosSideBoth, Status: banexg.OdStatusOpen, Price: price,
		Amount: amt, Remaining: amt, TriggerPrice: trig, Timestamp: e.MilliSeconds()}, nil
}

// SetLeverage updates the initial margin fraction of a market. params[ParamMarginMode] = "isolated" selects isolated margin.
func (e *Lighter) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Contract {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "leverage applies to perpetual markets only")
	}
	if leverage < 1 || (market.Limits.Leverage.Max > 0 && leverage > market.Limits.Leverage.Max) {
		return nil, errs.NewMsg(errs.CodeLeverageInvalid, "leverage %v outside 1..%v", leverage, market.Limits.Leverage.Max)
	}
	imf := uint16(math.Round(imfTick / leverage))
	mode := uint8(pick(utils.PopMapVal(args, banexg.ParamMarginMode, banexg.MarginCross) == banexg.MarginIsolated, 1, 0))
	tx, err := e.sendTx(args, func(c txCommon, ks keySigner) (*signedTx, error) {
		return signUpdateLeverage(ks, c, marketIndex(market), imf, mode)
	})
	if err != nil {
		return nil, err
	}
	e.SetCurLeverage(e.GetAccName(args), market.Symbol, imfTick/float64(imf))
	return map[string]interface{}{"symbol": market.Symbol, "leverage": imfTick / float64(imf), "txHash": tx.Hash}, nil
}
