package htx

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

/*
Coin-margined swaps (market type inverse, e.g. BTC/USD:BTC, id BTC-USD) are served by the legacy /swap-api/v1 family
(the V5 API covers USDT-margined contracts only). Volume counts contracts worth ContractSize USD; amounts stay in
contracts and Cost is the USD face value (banexg.FillCost). Orders are one-way per leg: direction buy/sell plus
offset open/close, so the position side is derived (buy+open and sell+close touch the long side).
Implemented: create, cancel, query one, open orders. Not implemented: history, fills, balance, positions, leverage,
trigger orders and private streams.
*/

const (
	inverseOrderOpts = banexg.OrdClientID | banexg.OrdTif | banexg.OrdPostOnly | banexg.OrdReduceOnly | banexg.OrdOffset
	maxPageInverse   = 50
)

// invOrder is a legacy swap order record (swap_order_info / swap_openorders).
type invOrder struct {
	Id        utils.Str `json:"order_id"`
	IdStr     utils.Str `json:"order_id_str"`
	ClientId  utils.Str `json:"client_order_id"`
	Code      string    `json:"contract_code"`
	Direction string    `json:"direction"`
	Offset    string    `json:"offset"`
	Status    utils.Str `json:"status"`
	PriceType utils.Str `json:"order_price_type"` // text in requests, a code in queries
	Price     utils.Num `json:"price"`
	Volume    utils.Num `json:"volume"`
	TradeVol  utils.Num `json:"trade_volume"`
	AvgPrice  utils.Num `json:"trade_avg_price"`
	Fee       utils.Num `json:"fee"`
	FeeAsset  string    `json:"fee_asset"`
	Created   utils.Num `json:"created_at"`
	Updated   utils.Num `json:"update_time"`
}

// invPriceTypes maps order_price_type (text or numeric code) to order type, time in force and post-only; every other
// value (opponent, lightning, optimal_N and their ioc/fok variants) is a market-style order.
var invPriceTypes = map[string][3]interface{}{
	"limit": {banexg.OdTypeLimit, banexg.TimeInForceGTC, false}, "1": {banexg.OdTypeLimit, banexg.TimeInForceGTC, false},
	"post_only": {banexg.OdTypeLimit, banexg.TimeInForcePO, true}, "5": {banexg.OdTypeLimit, banexg.TimeInForcePO, true},
	"ioc": {banexg.OdTypeLimit, banexg.TimeInForceIOC, false}, "10": {banexg.OdTypeLimit, banexg.TimeInForceIOC, false},
	"fok": {banexg.OdTypeLimit, banexg.TimeInForceFOK, false}, "9": {banexg.OdTypeLimit, banexg.TimeInForceFOK, false},
}

// invPosSide is the side of the position an order opens or closes.
func invPosSide(direction, offset string) string {
	if (direction == banexg.OdSideBuy) == (offset == banexg.OffsetOpen) {
		return banexg.PosSideLong
	}
	return banexg.PosSideShort
}

func (e *HTX) createInverse(market *banexg.Market, odType, side string, amount, price float64, o *banexg.OrderOpts,
	args map[string]interface{}) (string, *errs.Error) {
	amount, err := e.PrecAmount(market, amount)
	if err != nil {
		return "", err
	}
	offset := o.Offset
	if offset == "" {
		offset = banexg.OffsetOpen
		if o.ReduceOnly {
			offset = banexg.OffsetClose
		}
	}
	if offset != banexg.OffsetOpen && offset != banexg.OffsetClose {
		return "", errs.NewMsg(errs.CodeParamInvalid, "htx inverse swaps take offset open or close, got %s", offset)
	}
	// HTX requires the leverage of an inverse order and it must equal the contract's setting
	lever, ok := args[banexg.ParamLeverage]
	delete(args, banexg.ParamLeverage)
	if !ok {
		return "", errs.NewMsg(errs.CodeParamRequired, "htx inverse orders need params %s (the leverage set for %s)", banexg.ParamLeverage, market.Symbol)
	}
	typ := "limit"
	switch {
	case odType == banexg.OdTypeMarket:
		typ = "opponent"
	case odType != banexg.OdTypeLimit:
		return "", errs.NewMsg(errs.CodeNotSupport, "htx contract order type not supported: %s", odType)
	case o.PostOnly:
		typ = "post_only"
	case o.TimeInForce == banexg.TimeInForceIOC:
		typ = "ioc"
	case o.TimeInForce == banexg.TimeInForceFOK:
		typ = "fok"
	}
	body := banexg.AccParams(args, "contract_code", market.ID, "direction", side, "offset", offset, "lever_rate", lever,
		"volume", utils.FmtFloat(amount), "order_price_type", typ)
	if odType != banexg.OdTypeMarket {
		body["price"] = utils.FmtFloat(price)
	}
	if o.ClientOrderID != "" {
		if n, err_ := strconv.ParseInt(o.ClientOrderID, 10, 64); err_ != nil || n <= 0 {
			return "", errs.NewMsg(errs.CodeParamInvalid, "htx contract client order id must be a positive integer")
		}
		body["client_order_id"] = o.ClientOrderID
	}
	res, err := reqData[struct {
		OrderId utils.Str `json:"order_id_str"`
	}](e, "CreateOrder", MethodInvPostOrder, body)
	return string(res.OrderId), err
}

// cancelInverse cancels by order id or client id; HTX reports a failed cancel inside a 200 response.
func (e *HTX) cancelInverse(market *banexg.Market, id, cid string, args map[string]interface{}) *errs.Error {
	body := banexg.AccParams(args, "contract_code", market.ID)
	if id != "" {
		body["order_id"] = id
	} else {
		body["client_order_id"] = cid
	}
	res, err := reqData[struct {
		Errors []struct {
			Code utils.Str `json:"err_code"`
			Msg  string    `json:"err_msg"`
		} `json:"errors"`
	}](e, "CancelOrder", MethodInvCancelOrder, body)
	if err != nil {
		return err
	}
	if len(res.Errors) > 0 {
		return newError(string(res.Errors[0].Code), res.Errors[0].Msg)
	}
	return nil
}

func (e *HTX) fetchInverse(market *banexg.Market, id, cid string, args map[string]interface{}) (*banexg.Order, *errs.Error) {
	body := banexg.AccParams(args, "contract_code", market.ID)
	if id != "" {
		body["order_id"] = id
	} else {
		body["client_order_id"] = cid
	}
	items, infos, err := reqList[invOrder](e, "FetchOrder", MethodInvGetOrder, body)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errs.NewMsg(errs.CodeOrderNotFound, "htx order not found: %s%s", id, cid)
	}
	return parseInvOrder(e, items[0], infos[0]), nil
}

// listInverseOpen returns one page of the open orders of a contract.
func (e *HTX) listInverseOpen(market *banexg.Market, limit int, args map[string]interface{}) ([]*banexg.Order, *errs.Error) {
	if market == nil {
		return nil, errs.NewMsg(errs.CodeParamRequired, "htx inverse open orders need a symbol")
	}
	body := banexg.AccParams(args, "contract_code", market.ID, "page_index", 1, "page_size", maxPageInverse)
	if limit > 0 {
		body["page_size"] = min(limit, maxPageInverse)
	}
	data, err := reqData[struct {
		Orders json.RawMessage `json:"orders"`
	}](e, "FetchOpenOrders", MethodInvGetOpens, body)
	if err != nil {
		return nil, err
	}
	items, infos, err := utils.DecodeList[invOrder](data.Orders)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Order, 0, len(items))
	for i, it := range items {
		res = append(res, parseInvOrder(e, it, infos[i]))
	}
	return res, nil
}

func parseInvOrder(e *HTX, o *invOrder, info *banexg.Info) *banexg.Order {
	market := e.MarketByID(o.Code, banexg.MarketInverse)
	symbol := o.Code
	if market != nil {
		symbol = market.Symbol
	}
	odType, tif, postOnly := banexg.OdTypeMarket, "", false
	if t, ok := invPriceTypes[string(o.PriceType)]; ok {
		odType, tif, postOnly = t[0].(string), t[1].(string), t[2].(bool)
	}
	id := string(o.IdStr)
	if id == "" {
		id = string(o.Id)
	}
	amount, filled, avg := float64(o.Volume), float64(o.TradeVol), float64(o.AvgPrice)
	ts := int64(o.Created)
	od := &banexg.Order{
		Info: info, ID: id, ClientOrderID: string(o.ClientId), Timestamp: ts, LastUpdateTimestamp: int64(o.Updated),
		Datetime: time.UnixMilli(ts).UTC().Format(time.RFC3339), Status: linStatus(string(o.Status)), Symbol: symbol,
		Type: odType, TimeInForce: tif, PostOnly: postOnly, Side: o.Direction, Offset: o.Offset,
		PositionSide: invPosSide(o.Direction, o.Offset), ReduceOnly: o.Offset == banexg.OffsetClose,
		Price: float64(o.Price), Average: avg, Amount: amount, Filled: filled, Remaining: math.Max(0, amount-filled),
		Cost: banexg.FillCost(market, filled, avg),
	}
	if o.Fee != 0 {
		od.Fee = &banexg.Fee{Currency: e.SafeCurrencyCode(strings.ToUpper(o.FeeAsset)), Cost: math.Abs(float64(o.Fee))}
	}
	return od
}
