package grvt

import (
	"crypto/rand"
	"encoding/binary"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	orderTTL   = 29 * 24 * time.Hour // signature expiry; the API caps it at 30 days and a GTT order dies with it
	clientBase = uint64(1) << 63     // GRVT asks API clients to pick client order ids in [2^63, 2^64)
)

func randUint64() uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint64(b[:])
}

// newClientOrderID returns a random id in [2^63, 2^64).
func newClientOrderID() string {
	return strconv.FormatUint(clientBase|randUint64(), 10)
}

// BuildClientOrderID implements banexg.ClientOrderCapability: GRVT ids are numeric (uint64), so the
// namespace/order/client parts cannot be encoded and a random id is returned.
func (e *Grvt) BuildClientOrderID(namespace string, orderID int64, clientID string, randomize bool) string {
	return newClientOrderID()
}

func orderTif(odType string, opts *banexg.OrderOpts) (tif string, postOnly bool, err *errs.Error) {
	postOnly = opts.PostOnly
	switch opts.TimeInForce {
	case "", banexg.TimeInForceGTC:
		tif = "GOOD_TILL_TIME"
	case banexg.TimeInForceIOC:
		tif = "IMMEDIATE_OR_CANCEL"
	case banexg.TimeInForceFOK:
		tif = "FILL_OR_KILL"
	default:
		return "", false, errs.NewMsg(errs.CodeParamInvalid, "unsupported timeInForce for grvt (GTC/IOC/FOK/PO)")
	}
	return tif, postOnly, nil
}

func randNonce() uint32 {
	n, _ := rand.Int(rand.Reader, big.NewInt(math.MaxUint32))
	return uint32(n.Uint64()) + 1
}

// CreateOrder places a signed limit or market order on the main order book. Trigger (TP/SL) orders are not
// supported. The response carries order_id "0x00": the returned Order is keyed by its client order id.
// params: clientOrderId (numeric uint64), postOnly, reduceOnly, timeInForce (GTC/IOC/FOK/PO).
func (e *Grvt) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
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
		return nil, errs.NewMsg(errs.CodeNotSupport, "grvt supports market/limit orders, got: %s", odType)
	}
	opts, err := e.ParseOrderOpts(args, m, banexg.OrdClientID|banexg.OrdTif|banexg.OrdPostOnly|banexg.OrdReduceOnly)
	if err != nil {
		return nil, err
	}
	tif, postOnly, err := orderTif(odType, opts)
	if err != nil {
		return nil, err
	}
	if isMarket && postOnly {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "market order cannot be post only")
	}
	clientID := opts.ClientOrderID
	if clientID == "" {
		clientID = newClientOrderID()
	} else if _, perr := strconv.ParseUint(clientID, 10, 64); perr != nil {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "grvt clientOrderId must be an unsigned 64 bit integer: %s", clientID)
	}
	reduceOnly := opts.ReduceOnly
	amt, err := e.PrecAmount(m, amount)
	if err != nil {
		return nil, err
	}
	if amt < m.Precision.Amount || amt <= 0 {
		return nil, errs.NewMsg(errs.CodePrecisionViolation, "amount %v below the min size %v of %s", amount, m.Precision.Amount, m.Symbol)
	}
	limitPrice := "0"
	if !isMarket {
		p, err := e.PrecPrice(m, price)
		if err != nil {
			return nil, err
		}
		if p <= 0 {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "limit order requires a positive price")
		}
		limitPrice = utils.FmtFloat(p)
	}
	accName := e.PopAccName(args)
	sub, err := e.subAccount(accName)
	if err != nil {
		return nil, err
	}
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return nil, err
	}
	wallet, err := e.wallet(creds.Secret)
	if err != nil {
		return nil, err
	}
	hash, decimals := instrumentOf(m)
	in := &OrderSignInput{
		SubAccountID: sub, IsMarket: isMarket, TimeInForce: tif, PostOnly: postOnly, ReduceOnly: reduceOnly,
		Legs:   []OrderLeg{{Instrument: m.ID, Size: utils.FmtFloat(amt), LimitPrice: limitPrice, IsBuyingAsset: side == banexg.OdSideBuy}},
		Hashes: map[string]string{m.ID: hash}, Decimals: map[string]int{m.ID: decimals},
		Nonce: randNonce(), Expiration: time.UnixMilli(e.VenueMilliSeconds()).Add(orderTTL).UnixNano(),
	}
	sig, serr := SignOrder(wallet, in, e.chainID())
	if serr != nil {
		return nil, errs.New(errs.CodeSignFail, serr)
	}
	order := map[string]interface{}{
		"sub_account_id": sub, "is_market": isMarket, "time_in_force": tif, "post_only": postOnly, "reduce_only": reduceOnly,
		"legs": in.Legs, "metadata": map[string]interface{}{"client_order_id": clientID},
		"signature": map[string]interface{}{
			"signer": wallet.Address(), "r": sig.R, "s": sig.S, "v": sig.V,
			"expiration": strconv.FormatInt(in.Expiration, 10), "nonce": in.Nonce,
		},
	}
	send.Mark(clientID)
	raw, err := e.request(true, MethodCreateOrder, banexg.AccParams(args, "order", order))
	if err != nil {
		return nil, err
	}
	od, info, err := utils.DecodeItem[Order](raw)
	if err != nil {
		return nil, err
	}
	return e.parseOrder(od, info), nil
}

// orderRef builds the order_id / client_order_id field of a request for an id of either kind: GRVT order
// ids are hex (0x...), client order ids are decimal.
func orderRef(id string) map[string]interface{} {
	if strings.HasPrefix(id, "0x") {
		return map[string]interface{}{"order_id": id}
	}
	return map[string]interface{}{"client_order_id": id}
}

func (e *Grvt) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, m, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	req := banexg.AccParams(args)
	for k, v := range orderRef(id) {
		req[k] = v
	}
	raw, err := e.request(true, MethodCancelOrder, req)
	if err != nil {
		return nil, banexg.OrderNotFoundErr(err)
	}
	if od, info, derr := utils.DecodeItem[Order](raw); derr == nil && len(od.Legs) > 0 {
		return e.parseOrder(od, info), nil
	}
	// the cancel was accepted: the final state arrives on the order stream
	res := &banexg.Order{ID: id, Symbol: m.Symbol, Status: banexg.OdStatusCanceling}
	if !strings.HasPrefix(id, "0x") {
		res.ClientOrderID = id
	}
	return res, nil
}

func mapStatus(st OrderState) string {
	traded := 0.0
	if len(st.TradedSize) > 0 {
		traded = float64(st.TradedSize[0])
	}
	switch strings.ToUpper(st.Status) {
	case "FILLED":
		return banexg.OdStatusFilled
	case "REJECTED":
		return banexg.OdStatusRejected
	case "CANCELLED":
		if st.RejectReason == "EXPIRED" {
			return banexg.OdStatusExpired
		}
		return banexg.OdStatusCanceled
	}
	if traded > 0 {
		return banexg.OdStatusPartFilled
	}
	return banexg.OdStatusOpen
}

func tifOf(o *Order) string {
	switch o.TimeInForce {
	case "IMMEDIATE_OR_CANCEL":
		return banexg.TimeInForceIOC
	case "FILL_OR_KILL":
		return banexg.TimeInForceFOK
	}
	if o.PostOnly {
		return banexg.TimeInForcePO
	}
	return banexg.TimeInForceGTC
}

func (e *Grvt) parseOrder(o *Order, info *banexg.Info) *banexg.Order {
	res := &banexg.Order{
		Info: info, ClientOrderID: string(o.Metadata.ClientOrderID), Status: mapStatus(o.State), Type: banexg.OdTypeLimit,
		TimeInForce: tifOf(o), PostOnly: o.PostOnly, ReduceOnly: o.ReduceOnly, PositionSide: banexg.PosSideBoth,
		Timestamp: nsMs(o.Metadata.CreateTime), LastUpdateTimestamp: nsMs(o.State.UpdateTime),
	}
	if id := o.OrderID; id != "" && id != "0x00" && id != "0" {
		res.ID = id
	} else {
		res.ID = res.ClientOrderID // create_order answers with order_id 0x00
	}
	if o.IsMarket {
		res.Type = banexg.OdTypeMarket
	}
	if len(o.Legs) > 0 {
		leg := o.Legs[0]
		res.Symbol, res.Side = e.SymbolByID(leg.Instrument, ""), sideOf(leg.IsBuyingAsset)
		res.Amount, res.Price = utils.StrToFloat(leg.Size), utils.StrToFloat(leg.LimitPrice)
	}
	if len(o.State.TradedSize) > 0 {
		res.Filled = float64(o.State.TradedSize[0])
	}
	if len(o.State.AvgFillPrice) > 0 {
		res.Average = float64(o.State.AvgFillPrice[0])
	}
	res.Remaining = math.Max(res.Amount-res.Filled, 0)
	res.Cost = res.Filled * res.Average
	if res.LastUpdateTimestamp == 0 {
		res.LastUpdateTimestamp = res.Timestamp
	}
	res.Datetime = utils.ISO8601(res.Timestamp)
	return res
}

func (e *Grvt) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, _, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	req := banexg.AccParams(args)
	if cid := utils.GetMapVal(args, banexg.ParamClientOrderId, ""); cid != "" && id == "" {
		req["client_order_id"] = cid
	} else if id != "" {
		for k, v := range orderRef(id) {
			req[k] = v
		}
	} else {
		return nil, errs.NewMsg(errs.CodeParamRequired, "order id or clientOrderId required")
	}
	raw, err := e.request(true, MethodGetOrder, req)
	if err != nil {
		return nil, banexg.OrderNotFoundErr(err)
	}
	od, info, err := utils.DecodeItem[Order](raw)
	if err != nil {
		return nil, err
	}
	return e.parseOrder(od, info), nil
}

// symbolFilter adds the base/quote filters of a symbol to a list request.
func (e *Grvt) symbolFilter(req map[string]interface{}, symbol string) *errs.Error {
	req["kind"] = perpKind
	if symbol == "" {
		return nil
	}
	m, err := e.GetMarket(symbol)
	if err != nil {
		return err
	}
	req["base"], req["quote"] = []string{m.Base}, []string{m.Quote}
	return nil
}

func (e *Grvt) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	req := banexg.AccParams(args)
	if err := e.symbolFilter(req, symbol); err != nil {
		return nil, err
	}
	raw, err := e.request(true, MethodOpenOrders, req)
	if err != nil {
		return nil, err
	}
	rows, infos, err := utils.DecodeList[Order](raw)
	if err != nil {
		return nil, err
	}
	orders := make([]*banexg.Order, 0, len(rows))
	for i, r := range rows {
		if od := e.parseOrder(r, infos[i]); od.Timestamp >= since && (symbol == "" || od.Symbol == symbol) {
			orders = append(orders, od)
		}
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

// pageHistory walks a history endpoint (newest first) with its cursor until limit rows are collected.
func (e *Grvt) pageHistory(method string, base map[string]interface{}, limit int, each func(raw []byte) (int, *errs.Error)) *errs.Error {
	return utils.CursorPages(base, "limit", 1000, limit, func(req map[string]interface{}) (int, string, *errs.Error) {
		text, err := e.callPrivate(method, method, req)
		if err != nil {
			return 0, "", err
		}
		raw, next, err := unwrap(text)
		if err != nil {
			return 0, "", err
		}
		n, err := each(raw)
		return n, next, err
	})
}

func (e *Grvt) historyBase(args map[string]interface{}, symbol string, since int64) (map[string]interface{}, *errs.Error) {
	base := banexg.AccParams(args)
	if err := e.symbolFilter(base, symbol); err != nil {
		return nil, err
	}
	if since > 0 {
		base["start_time"] = msNs(since)
	}
	if until := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		base["end_time"] = msNs(until)
	}
	return base, nil
}

// FetchOrders reads the order history ascending by creation time; without limit the latest 500 are returned.
func (e *Grvt) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 500
	}
	base, err := e.historyBase(args, symbol, since)
	if err != nil {
		return nil, err
	}
	var orders []*banexg.Order
	err = e.pageHistory(MethodOrderHistory, base, limit, func(raw []byte) (int, *errs.Error) {
		rows, infos, err := utils.DecodeList[Order](raw)
		if err != nil {
			return 0, err
		}
		for i, r := range rows {
			orders = append(orders, e.parseOrder(r, infos[i]))
		}
		return len(rows), nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(orders, func(a, b *banexg.Order) int { return int(a.Timestamp - b.Timestamp) })
	if len(orders) > limit {
		orders = orders[len(orders)-limit:]
	}
	return orders, nil
}

func (e *Grvt) parseFill(f *Fill, info *banexg.Info) *banexg.MyTrade {
	price, size := float64(f.Price), float64(f.Size)
	cur := f.FeeCurrency
	if cur == "" {
		cur = "USDT"
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{
			ID: f.TradeID, Symbol: e.SymbolByID(f.Instrument, ""), Side: sideOf(f.IsBuyer), Type: banexg.OdTypeLimit,
			Amount: size, Price: price, Cost: size * price, Order: f.OrderID, Timestamp: nsMs(f.EventTime), Maker: !f.IsTaker,
			Fee: &banexg.Fee{IsMaker: !f.IsTaker, Currency: cur, Cost: float64(f.Fee)}, Info: info,
		},
		ClientID: string(f.ClientOrderID), PosSide: banexg.PosSideBoth, Info: info,
	}
}

// FetchMyTrades reads fill_history ascending by time; without limit the latest 500 fills are returned.
func (e *Grvt) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 500
	}
	base, err := e.historyBase(args, symbol, since)
	if err != nil {
		return nil, err
	}
	var res []*banexg.MyTrade
	err = e.pageHistory(MethodFillHistory, base, limit, func(raw []byte) (int, *errs.Error) {
		rows, infos, err := utils.DecodeList[Fill](raw)
		if err != nil {
			return 0, err
		}
		for i, r := range rows {
			res = append(res, e.parseFill(r, infos[i]))
		}
		return len(rows), nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}
