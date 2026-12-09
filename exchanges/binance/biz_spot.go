package binance

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var _ banexg.MyTradesFetcher = (*Binance)(nil)

// spotMyTrade is one row of GET /api/v3/myTrades.
type spotMyTrade struct {
	ID              int64     `json:"id"`
	OrderID         int64     `json:"orderId"`
	Price           utils.Num `json:"price"`
	Qty             utils.Num `json:"qty"`
	QuoteQty        utils.Num `json:"quoteQty"`
	Commission      utils.Num `json:"commission"`
	CommissionAsset string    `json:"commissionAsset"`
	Time            int64     `json:"time"`
	IsBuyer         bool      `json:"isBuyer"`
	IsMaker         bool      `json:"isMaker"`
}

/*
FetchMyTrades returns the account's spot fills of one symbol, ascending by time.

	:see: https://developers.binance.com/docs/binance-spot-api-docs/rest-api/account-endpoints#account-trade-list

With since the oldest `limit` fills from since are returned (paged by fromId, so ranges beyond the API's 24h
startTime+endTime window work); ParamUntil keeps fills up to that time. Without since, the newest `limit`
fills (up to until). Filled is the cumulative size of the order among the returned fills.
Only spot is supported (futures and margin use other endpoints); symbol is required by the API.
*/
func (e *Binance) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if market.Type != banexg.MarketSpot {
		return nil, errs.NewMsg(errs.CodeNotSupport, "FetchMyTrades supports spot only, got %s", market.Type)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["symbol"] = market.ID
	page := 1000
	if limit > 0 && limit < page {
		page = limit
	}
	args["limit"] = page
	if since > 0 {
		args["startTime"] = since // endTime is applied locally: the API refuses startTime+endTime spans over 24h
	} else if until > 0 {
		args["endTime"] = until
	}
	tryNum := e.GetRetryNum(banexg.ApiFetchMyTrades, 1)
	var res []*banexg.MyTrade
	cums := map[string]float64{}
	for {
		rsp := e.RequestApiRetry(context.Background(), MethodPrivateGetMyTrades, args, tryNum)
		if rsp.Error != nil {
			return res, rsp.Error
		}
		rows, infos, err := utils.DecodeList[spotMyTrade]([]byte(rsp.Content))
		if err != nil {
			return res, err
		}
		for i, r := range rows {
			if until > 0 && r.Time > until {
				return res, nil
			}
			t := e.spotMyTrade(market, r, infos[i])
			cums[t.Order] += t.Amount
			t.Filled = cums[t.Order]
			res = append(res, t)
			if limit > 0 && len(res) >= limit {
				return res, nil
			}
		}
		if since <= 0 || len(rows) < page {
			return res, nil
		}
		delete(args, "startTime")
		args["fromId"] = rows[len(rows)-1].ID + 1
	}
}

func (e *Binance) spotMyTrade(market *banexg.Market, r *spotMyTrade, info *banexg.Info) *banexg.MyTrade {
	side := banexg.OdSideSell
	if r.IsBuyer {
		side = banexg.OdSideBuy
	}
	price, feeCost := float64(r.Price), float64(r.Commission)
	fee := &banexg.Fee{IsMaker: r.IsMaker, Currency: e.SafeCurrencyCode(r.CommissionAsset), Cost: feeCost}
	switch r.CommissionAsset {
	case market.Base:
		fee.QuoteCost = feeCost * price
	case market.Quote:
		fee.QuoteCost = feeCost
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: strconv.FormatInt(r.ID, 10), Symbol: market.Symbol, Side: side, Amount: float64(r.Qty), Price: price,
			Cost: float64(r.QuoteQty), Order: strconv.FormatInt(r.OrderID, 10), Timestamp: r.Time, Maker: r.IsMaker, Fee: fee},
		Average: price, Info: info,
	}
}

// editSpotOrder replaces a LIMIT order through cancelReplace (STOP_ON_FAILURE): the old order is canceled and a
// new one with the same type and timeInForce is placed, so the returned order has a NEW id and loses queue priority.
// If the cancel succeeds but the new order is rejected the API answers 409 and the order is gone.
func (e *Binance) editSpotOrder(args map[string]interface{}, market *banexg.Market, orderId, clientOrderId, side string, amount, price float64) (*banexg.Order, *errs.Error) {
	old, err := e.FetchOrder(market.Symbol, orderId, banexg.AccParams(args, banexg.ParamMarket, market.Type, banexg.ParamClientOrderId, clientOrderId))
	if err != nil {
		return nil, err
	}
	if old.Type != banexg.OdTypeLimit {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "EditOrder supports spot limit orders only, got %s", old.Type)
	}
	amtVal, err := e.PrecAmount(market, amount)
	if err != nil {
		return nil, err
	}
	priceVal, err := e.PrecPrice(market, price)
	if err != nil {
		return nil, err
	}
	if clientOrderId != "" {
		args["cancelOrigClientOrderId"] = clientOrderId
	} else {
		args["cancelOrderId"] = orderId
	}
	args["symbol"], args["side"] = market.ID, strings.ToUpper(side)
	args["quantity"], args["price"] = amtVal, priceVal
	args["cancelReplaceMode"] = "STOP_ON_FAILURE"
	args["newOrderRespType"] = "FULL" // LIMIT_MAKER would default to ACK, which carries no status or quantities
	if old.PostOnly {
		args["type"] = strings.ToUpper(bnLimitMaker)
	} else {
		args["type"] = strings.ToUpper(banexg.OdTypeLimit)
		if _, ok := args["timeInForce"]; !ok {
			args["timeInForce"] = old.TimeInForce
		}
	}
	rsp := e.RequestApiRetry(context.Background(), MethodPrivatePostOrderCancelReplace, args, e.GetRetryNum("EditOrder", 0))
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var wrap struct {
		NewOrderResponse json.RawMessage `json:"newOrderResponse"`
	}
	if err_ := utils.UnmarshalString(rsp.Content, &wrap, utils.JsonNumDefault); err_ != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err_)
	}
	return parseOrder[*SpotOrder](func(string) string { return market.Symbol }, &banexg.HttpRes{Content: string(wrap.NewOrderResponse)})
}
