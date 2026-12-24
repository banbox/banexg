package kis

import (
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	defOrderDays  = 30 // days looked back when an order query gives no since
	innerDays     = 90 // orders newer than this use the "last 3 months" TR
	allExchanges  = "ALL"
	sideSellCode  = "01"
	sideBuyCode   = "02"
	cancelYes     = "Y"
	noPriceString = "0"
)

// orderRef is what revising or cancelling an order needs besides its number.
type orderRef struct{ orgNo, exchange string }

// orderDvsn resolves ORD_DVSN from params[ParamOrdDvsn], else from the order type and time in force.
func orderDvsn(tif string, args map[string]interface{}, odType string) (string, *errs.Error) {
	if raw := utils.PopMapVal(args, ParamOrdDvsn, ""); raw != "" {
		return raw, nil
	}
	market := false
	switch strings.ToLower(odType) {
	case banexg.OdTypeLimit:
	case banexg.OdTypeMarket:
		market = true
	default:
		return "", errs.NewMsg(errs.CodeNotSupport, "kis supports limit and market orders, other kinds go through params[%s]", ParamOrdDvsn)
	}
	codes, ok := map[string][2]string{
		"DAY":                 {dvsnLimit, dvsnMarket},
		banexg.TimeInForceIOC: {dvsnIocLimit, dvsnIocMarket}, banexg.TimeInForceFOK: {dvsnFokLimit, dvsnFokMarket},
	}[tif]
	if !ok {
		return "", errs.NewMsg(banexg.TifCode(tif), "kis orders are day orders: time in force %q is not supported", tif)
	}
	if market {
		return codes[1], nil
	}
	return codes[0], nil
}

func (e *Kis) CreateOrder(symbol, odType, side string, amount, price float64, params map[string]interface{}) (_ *banexg.Order, err *errs.Error) {
	var send banexg.OrderSend
	defer send.Check(&err)
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	tr := trBuy
	switch strings.ToLower(side) {
	case banexg.OdSideBuy:
	case banexg.OdSideSell:
		tr = trSell
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
	}
	// postOnly, reduceOnly and clientOrderId do not exist: NotSupport
	opts, err := e.ParseOrderOpts(args, market, banexg.OrdTifDefault|banexg.OrdTrigger)
	if err != nil {
		return nil, err
	}
	exgName, v, err := e.exchangeOf(args)
	if err != nil {
		return nil, err
	}
	dvsn, err := orderDvsn(opts.TimeInForce, args, odType)
	if err != nil {
		return nil, err
	}
	qty, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	if qty <= 0 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "order amount %v is below the minimum quantity (%v)", amount, market.Precision.Amount)
	}
	if err = market.CheckBoardLot(qty); err != nil {
		return nil, err
	}
	unpr, err := e.orderPrice(market, dvsn, price)
	if err != nil {
		return nil, err
	}
	sellType := ""
	if tr == trSell {
		sellType = utils.PopMapVal(args, ParamSellType, sideSellCode)
	}
	cndt := ""
	if trigger := opts.TriggerPrice; trigger > 0 {
		switch dvsn { // the plain divisions ignore CNDT_PRIC and would execute at once
		case dvsnLimit, dvsnMarket, dvsnIocLimit, dvsnFokLimit, dvsnIocMarket, dvsnFokMarket:
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s needs a conditional order division in params[%s]", banexg.ParamTriggerPrice, ParamOrdDvsn)
		}
		if trigger, err = e.PrecPrice(market, trigger); err != nil {
			return nil, err
		}
		cndt = fmtNum(trigger)
	}
	body, err := e.acctParams(args, "PDNO", market.ID, "ORD_DVSN", dvsn, "ORD_QTY", fmtNum(qty), "ORD_UNPR", unpr,
		"EXCG_ID_DVSN_CD", v.orderID, "SLL_TYPE", sellType, "CNDT_PRIC", cndt)
	if err != nil {
		return nil, err
	}
	send.Mark(utils.GetMapVal(params, banexg.ParamClientOrderId, ""))
	ack, err := e.sendOrder("CreateOrder", MethodOrder, tr, body, exgName)
	if err != nil {
		return nil, err
	}
	od := &banexg.Order{
		ID: ack.OdNo, Symbol: market.Symbol, Side: strings.ToLower(side), Type: ordDvsnType[dvsn], TimeInForce: ordDvsnTif[dvsn],
		Status: banexg.OdStatusOpen, Price: utils.StrToFloat(unpr), Amount: qty, Remaining: qty,
		Timestamp: e.ackTime(ack), Info: banexg.InfoOf(map[string]interface{}{"KRX_FWDG_ORD_ORGNO": ack.OrgNo, "ODNO": ack.OdNo, "ORD_TMD": ack.Time}),
	}
	od.Datetime = utils.ISO8601(od.Timestamp)
	return od, nil
}

// orderPrice is ORD_UNPR: 0 for the divisions that take no price, else the price rounded to the KRX tick.
func (e *Kis) orderPrice(m *banexg.Market, dvsn string, price float64) (string, *errs.Error) {
	if ordDvsnNoPrice[dvsn] {
		return noPriceString, nil
	}
	if price <= 0 {
		return "", errs.NewMsg(errs.CodeParamRequired, "order division %s needs a price", dvsn)
	}
	price, err := e.PrecPrice(m, price)
	if err != nil {
		return "", err
	}
	return fmtNum(price), nil
}

// sendOrder posts a new, revised or cancelled order and remembers where the resulting order lives.
func (e *Kis) sendOrder(caller, method, tr string, body map[string]interface{}, exchange string) (*orderAck, *errs.Error) {
	rsp, _, err := e.call(caller, method, tr, body)
	if err != nil {
		return nil, err
	}
	ack, _, err := utils.DecodeItem[orderAck](rsp.Output)
	if err != nil {
		return nil, err
	}
	e.orgNos.Store(ack.OdNo, orderRef{orgNo: ack.OrgNo, exchange: exchange})
	return ack, nil
}

func (e *Kis) ackTime(ack *orderAck) int64 {
	if ts := seoulMS(seoulDate(e.MilliSeconds()), ack.Time); ts > 0 {
		return ts
	}
	return e.MilliSeconds()
}

// lookup finds the order row of id in the recent order history.
func (e *Kis) lookup(caller, id string, params map[string]interface{}) (*orderRow, *banexg.Info, *errs.Error) {
	if id == "" {
		return nil, nil, errs.NewMsg(errs.CodeParamRequired, "order id required")
	}
	rows, infos, err := e.queryOrders(caller, params, "", id, "00", e.MilliSeconds()-defOrderDays*dayMS, 0)
	if err != nil {
		return nil, nil, err
	}
	for i, r := range rows {
		if r.OdNo == id {
			return r, infos[i], nil
		}
	}
	return nil, nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s not found in the last %d days", id, defOrderDays)
}

// orderRefOf returns the branch number and exchange of an order, from this session or the order history.
func (e *Kis) orderRefOf(caller, id string, params map[string]interface{}) (orderRef, *orderRow, *errs.Error) {
	row, _, err := e.lookup(caller, id, params)
	if err != nil {
		if ref, ok := e.orgNos.Load(id); ok && err.Code == errs.CodeOrderNotFound {
			return ref.(orderRef), nil, nil
		}
		return orderRef{}, nil, err
	}
	return orderRef{orgNo: row.OrgNo, exchange: row.Exg}, row, nil
}

func (e *Kis) rvseCnl(caller, id, symbol, code string, body map[string]interface{}, params map[string]interface{}) (*orderAck, *errs.Error) {
	ref, _, err := e.orderRefOf(caller, id, params)
	if err != nil {
		return nil, err
	}
	body["KRX_FWDG_ORD_ORGNO"], body["ORGN_ODNO"], body["RVSE_CNCL_DVSN_CD"] = ref.orgNo, id, code
	body["EXCG_ID_DVSN_CD"] = ref.exchange
	return e.sendOrder(caller, MethodOrderRvseCnl, trRvseCnl, body, ref.exchange)
}

// CancelOrder cancels the whole remaining quantity; the order stays canceling until the history or the notice stream confirms it.
func (e *Kis) CancelOrder(id string, symbol string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args := utils.SafeParams(params)
	body, err := e.acctParams(args, "ORD_DVSN", dvsnLimit, "ORD_QTY", "0", "ORD_UNPR", noPriceString, "QTY_ALL_ORD_YN", "Y")
	if err != nil {
		return nil, err
	}
	if _, err = e.rvseCnl("CancelOrder", id, symbol, "02", body, args); err != nil {
		return nil, err
	}
	return &banexg.Order{ID: id, Symbol: symbol, Status: banexg.OdStatusCanceling}, nil
}

// EditOrder revises the price and quantity of an order (amount <= 0 keeps the whole remaining quantity); KIS gives the
// revised order a new number. The order division of the original order is kept unless params[ParamOrdDvsn] sets one.
func (e *Kis) EditOrder(symbol, orderId, side string, amount, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if _, err = e.ParseOrderOpts(args, market, 0); err != nil { // only price and quantity can be revised
		return nil, err
	}
	ref, row, err := e.orderRefOf("EditOrder", orderId, args)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "order %s is not in the order history yet", orderId)
	}
	dvsn := utils.PopMapVal(args, ParamOrdDvsn, row.Dvsn)
	if price <= 0 {
		price = float64(row.Price)
	}
	unpr, err := e.orderPrice(market, dvsn, price)
	if err != nil {
		return nil, err
	}
	qty, all := "0", "Y"
	if amount > 0 {
		q, err := e.PrecAmount(market, amount)
		if err != nil {
			return nil, err
		}
		qty, all = fmtNum(q), "N"
	}
	body, err := e.acctParams(args, "ORD_DVSN", dvsn, "ORD_QTY", qty, "ORD_UNPR", unpr, "QTY_ALL_ORD_YN", all)
	if err != nil {
		return nil, err
	}
	body["KRX_FWDG_ORD_ORGNO"], body["ORGN_ODNO"], body["RVSE_CNCL_DVSN_CD"], body["EXCG_ID_DVSN_CD"] = ref.orgNo, orderId, "01", ref.exchange
	ack, err := e.sendOrder("EditOrder", MethodOrderRvseCnl, trRvseCnl, body, ref.exchange)
	if err != nil {
		return nil, err
	}
	od := e.parseOrderRow(row, nil)
	od.ID, od.Status, od.Price, od.Timestamp = ack.OdNo, banexg.OdStatusOpen, utils.StrToFloat(unpr), e.ackTime(ack)
	if amount > 0 {
		od.Amount = utils.StrToFloat(qty)
	} else {
		od.Amount = float64(row.Remain)
	}
	od.Filled, od.Average, od.Cost, od.Remaining, od.Fee = 0, 0, 0, od.Amount, nil
	od.Datetime = utils.ISO8601(od.Timestamp)
	od.Info = banexg.InfoOf(map[string]interface{}{"KRX_FWDG_ORD_ORGNO": ack.OrgNo, "ODNO": ack.OdNo, "ORD_TMD": ack.Time})
	return od, nil
}

// FetchOrder queries one order of the last 30 days by its number.
func (e *Kis) FetchOrder(symbol, id string, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	row, info, err := e.lookup("FetchOrder", id, params)
	if err != nil {
		return nil, err
	}
	return e.parseOrderRow(row, info), nil
}

func (e *Kis) FetchOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	return e.listOrders("FetchOrders", "00", symbol, since, limit, params)
}

// FetchOpenOrders lists today's unfilled orders (day orders do not outlive the session).
func (e *Kis) FetchOpenOrders(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if since <= 0 {
		since = e.MilliSeconds()
	}
	orders, err := e.listOrders("FetchOpenOrders", "02", symbol, since, limit, params)
	if err != nil {
		return nil, err
	}
	res := orders[:0]
	for _, od := range orders {
		if od.Status == banexg.OdStatusOpen || od.Status == banexg.OdStatusPartFilled {
			res = append(res, od)
		}
	}
	return res, nil
}

// listOrders returns orders ascending by time. params["until"] (ms) bounds the end; without since the last 30 days are read.
func (e *Kis) listOrders(caller, ccld, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	code := ""
	if symbol != "" {
		m, err := e.marketOf(symbol)
		if err != nil {
			return nil, err
		}
		code = m.ID
	}
	if since <= 0 {
		since = e.MilliSeconds() - defOrderDays*dayMS
	}
	rows, infos, err := e.queryOrders(caller, params, code, "", ccld, since, limit)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, len(rows))
	for i, r := range rows {
		res[i] = e.parseOrderRow(r, infos[i])
	}
	return res, nil
}

// queryOrders pages the daily order history from since to params["until"] (default now), oldest first. A since older
// than 3 months reads the archive TR, which cannot be combined with recent days in one call.
func (e *Kis) queryOrders(caller string, params map[string]interface{}, code, odno, ccld string, since int64, limit int) ([]*orderRow, []*banexg.Info, *errs.Error) {
	args := utils.SafeParams(params)
	until := utils.PopMapVal(args, banexg.ParamUntil, e.MilliSeconds())
	exgID := allExchanges
	if _, ok := args[ParamExchange]; ok {
		_, v, err := e.exchangeOf(args)
		if err != nil {
			return nil, nil, err
		}
		exgID = v.orderID
	}
	tr := trCcldInner
	if since < e.MilliSeconds()-innerDays*dayMS {
		tr = trCcldBefore
	}
	var rows []*orderRow
	var infos []*banexg.Info
	next := map[string]interface{}{"CTX_AREA_FK100": "", "CTX_AREA_NK100": "", paramTrCont: ""}
	for {
		req, err := e.acctParams(args, "INQR_STRT_DT", seoulDate(since), "INQR_END_DT", seoulDate(until), "SLL_BUY_DVSN_CD", "00",
			"PDNO", code, "CCLD_DVSN", ccld, "INQR_DVSN", "01", "INQR_DVSN_3", "00", "ORD_GNO_BRNO", "", "ODNO", odno,
			"INQR_DVSN_1", "", "EXCG_ID_DVSN_CD", exgID)
		if err != nil {
			return nil, nil, err
		}
		for k, v := range next {
			req[k] = v
		}
		rsp, hdr, err := e.call(caller, MethodDailyCcld, tr, req)
		if err != nil {
			return nil, nil, err
		}
		page, pageInfos, err := utils.DecodeList[orderRow](rsp.Output1)
		if err != nil {
			return nil, nil, err
		}
		rows, infos = append(rows, page...), append(infos, pageInfos...)
		if !morePages(hdr) || limit > 0 && len(rows) >= limit || odno != "" && len(page) > 0 {
			break
		}
		next = map[string]interface{}{"CTX_AREA_FK100": rsp.CtxFK100, "CTX_AREA_NK100": rsp.CtxNK100, paramTrCont: "N"}
	}
	if limit > 0 && len(rows) > limit {
		rows, infos = rows[:limit], infos[:limit]
	}
	return rows, infos, nil
}

// parseOrderRow converts one row of the order history. A day order that still has quantity left on a past day has expired.
func (e *Kis) parseOrderRow(r *orderRow, info *banexg.Info) *banexg.Order {
	ts := seoulMS(r.Date, r.Time)
	amount, filled := float64(r.Qty), float64(r.Filled)
	side := banexg.OdSideBuy
	if r.Side == sideSellCode {
		side = banexg.OdSideSell
	}
	status := banexg.OdStatusOpen
	switch {
	case r.Cancel == cancelYes:
		status = banexg.OdStatusCanceled
	case float64(r.Reject) > 0 && float64(r.Reject) >= amount:
		status = banexg.OdStatusRejected
	case amount > 0 && filled >= amount:
		status = banexg.OdStatusFilled
	case r.Date != "" && r.Date < seoulDate(e.MilliSeconds()):
		status = banexg.OdStatusExpired
	case filled > 0:
		status = banexg.OdStatusPartFilled
	}
	od := &banexg.Order{
		Info: info, ID: r.OdNo, Datetime: utils.ISO8601(ts), Timestamp: ts, LastUpdateTimestamp: ts, Status: status,
		Symbol: e.SymbolByID(r.Code, ""), Type: ordDvsnType[r.Dvsn], TimeInForce: ordDvsnTif[r.Dvsn], Side: side,
		Price: float64(r.Price), Average: float64(r.Avg), Amount: amount, Filled: filled,
		Remaining: math.Max(amount-filled, 0), Cost: float64(r.Amount),
	}
	if status == banexg.OdStatusCanceled || status == banexg.OdStatusRejected || status == banexg.OdStatusExpired {
		od.Remaining = 0
	}
	if float64(r.Costs) > 0 {
		od.Fee = &banexg.Fee{Currency: krwCode, Cost: float64(r.Costs)} // estimated commission and tax of the fills
	}
	return od
}
