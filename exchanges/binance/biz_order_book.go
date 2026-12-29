package binance

import (
	"context"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Binance) FetchOrderBook(symbol string, limit int, params map[string]interface{}) (*banexg.OrderBook, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	want := limit
	if limit > 0 {
		// depth endpoints accept a discrete set of sizes: ask for the next one up, then cut back to what was asked
		depths := []int{5, 10, 20, 50, 100, 500, 1000}
		if market.Option {
			depths = depths[1:]
		}
		for _, depth := range depths {
			if limit <= depth {
				limit = depth
				break
			}
		}
		args["limit"] = limit
	}
	var method string
	if market.Option {
		method = MethodEapiPublicGetDepth
	} else if market.Linear {
		method = MethodFapiPublicGetDepth
	} else if market.Inverse {
		method = MethodDapiPublicGetDepth
	} else {
		method = MethodPublicGetDepth
	}
	// the caller's retry count is a request control, never an API argument
	tryNum := utils.PopMapVal(args, banexg.ParamRetry, e.GetRetryNum("FetchOrderBook", 1))
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var book *banexg.OrderBook
	if market.Option {
		book, err = parseOrderBook[OptionOrderBook](market, rsp)
	} else if market.Linear {
		book, err = parseOrderBook[LinearOrderBook](market, rsp)
	} else if market.Inverse {
		book, err = parseOrderBook[InverseOrderBook](market, rsp)
	} else {
		book, err = parseOrderBook[SpotOrderBook](market, rsp)
	}
	if book != nil && book.TimeStamp == 0 {
		// the spot answer carries no timestamp: the receive time on the host clock stands in for it
		book.TimeStamp = e.MilliSeconds()
		book.LocalStamp = true
	}
	if book != nil {
		book.Trim(want)
	}
	return book, err
}

func parseOrderBook[T IBnbOrderBook](m *banexg.Market, rsp *banexg.HttpRes) (*banexg.OrderBook, *errs.Error) {
	var data = new(T)
	err := utils.UnmarshalString(rsp.Content, &data, utils.JsonNumDefault)
	if err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	result := (*data).ToStdOrderBook(m)
	return result, nil
}

func (o BaseOrderBook) ToStdOrderBook(market *banexg.Market) *banexg.OrderBook {
	var asks = make([][2]float64, len(o.Asks))
	var bids = make([][2]float64, len(o.Bids))
	unit := optUnit(market)
	for i, it := range o.Asks {
		item := [2]float64{}
		item[0], _ = strconv.ParseFloat(it[0], 64)
		item[1], _ = strconv.ParseFloat(it[1], 64)
		item[0], item[1] = optDiv(item[0], unit), optQty(item[1], unit)
		asks[i] = item
	}
	for i, it := range o.Bids {
		item := [2]float64{}
		item[0], _ = strconv.ParseFloat(it[0], 64)
		item[1], _ = strconv.ParseFloat(it[1], 64)
		item[0], item[1] = optDiv(item[0], unit), optQty(item[1], unit)
		bids[i] = item
	}
	return banexg.NewOrderBook(market.Symbol, 0, 0, asks, bids, 0, 0)
}

func (o OptionOrderBook) ToStdOrderBook(market *banexg.Market) *banexg.OrderBook {
	var res = o.BaseOrderBook.ToStdOrderBook(market)
	res.TimeStamp = o.Time
	res.Nonce = int64(o.UpdateID)
	return res
}

func (o LinearOrderBook) ToStdOrderBook(market *banexg.Market) *banexg.OrderBook {
	var res = o.BaseOrderBook.ToStdOrderBook(market)
	res.TimeStamp = o.Time
	res.Nonce = int64(o.UpdateID)
	return res
}

func (o InverseOrderBook) ToStdOrderBook(market *banexg.Market) *banexg.OrderBook {
	var res = o.LinearOrderBook.ToStdOrderBook(market)
	return res
}

func (o SpotOrderBook) ToStdOrderBook(market *banexg.Market) *banexg.OrderBook {
	var res = o.BaseOrderBook.ToStdOrderBook(market)
	res.Nonce = int64(o.UpdateID)
	return res
}
