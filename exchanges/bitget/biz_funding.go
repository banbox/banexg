package bitget

import (
	"sort"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Bitget) contractMarket(symbol string, params map[string]interface{}) (map[string]interface{}, *banexg.Market, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, nil, err
	}
	if !market.Contract {
		return nil, nil, errs.NewMsg(errs.CodeUnsupportMarket, "funding rate only supports contract markets: %s", symbol)
	}
	args["symbol"] = market.ID
	args["productType"] = productTypeOf(market)
	return args, market, nil
}

func (e *Bitget) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	args, market, err := e.contractMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	data, err := request[any](e, MethodMixGetCurrentFundRate, args)
	if err != nil {
		return nil, err
	}
	arr, raws, err := decodeItems[FundRate](data)
	if err != nil {
		return nil, err
	}
	if len(arr) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "empty funding rate result")
	}
	return e.parseFundingRate(&arr[0], raws[0], market.Type), nil
}

// FetchFundingRates fetches the current rates of whole productTypes and filters by symbols.
func (e *Bitget) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	if marketType != banexg.MarketLinear && marketType != banexg.MarketInverse {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "funding rates only support contract markets")
	}
	var result []*banexg.FundingRateCur
	for _, pt := range e.argProductTypes(args, marketType) {
		data, err := request[any](e, MethodMixGetCurrentFundRate, map[string]interface{}{"productType": pt})
		if err != nil {
			return nil, err
		}
		arr, raws, err := decodeItems[FundRate](data)
		if err != nil {
			return nil, err
		}
		batch := make([]*banexg.FundingRateCur, 0, len(arr))
		for i := range arr {
			batch = append(batch, e.parseFundingRate(&arr[i], raws[i], marketTypeOfProduct(pt)))
		}
		result = append(result, banexg.FilterByMarketType(e.Exchange, batch, marketTypeOfProduct(pt), func(r *banexg.FundingRateCur) string { return r.Symbol })...)
	}
	return filterBySymbol(result, symbols, func(r *banexg.FundingRateCur) string { return r.Symbol }), nil
}

func filterBySymbol[T any](items []T, symbols []string, get func(T) string) []T {
	set := banexg.BuildSymbolSet(symbols)
	if set == nil {
		return items
	}
	res := make([]T, 0, len(items))
	for _, item := range items {
		if _, ok := set[get(item)]; ok {
			res = append(res, item)
		}
	}
	return res
}

func (e *Bitget) parseFundingRate(f *FundRate, info *banexg.Info, marketType string) *banexg.FundingRateCur {
	cur := &banexg.FundingRateCur{
		Symbol: e.symbolOf(f.Symbol, marketType), FundingRate: utils.StrToFloat(f.FundingRate),
		Timestamp: e.MilliSeconds(), NextFundingTimestamp: parseInt(f.NextUpdate), Info: info,
	}
	if f.Interval != "" {
		cur.Interval = f.Interval + "h"
	}
	return cur
}

// FetchFundingRateHistory pages history-fund-rate (newest first, pageSize<=100) back to since.
func (e *Bitget) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for bitget FetchFundingRateHistory")
	}
	args, market, err := e.contractMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	args["pageSize"] = "100"
	var result []*banexg.FundingRate
	for page := 1; page <= 200; page++ {
		args["pageNo"] = strconv.Itoa(page)
		data, err := request[any](e, MethodMixGetHistoryFundRate, args)
		if err != nil {
			return nil, err
		}
		arr, raws, err := decodeItems[FundRate](data)
		if err != nil {
			return nil, err
		}
		oldest := int64(0)
		for i := range arr {
			ts := parseInt(arr[i].FundingTime)
			oldest = ts
			if (since > 0 && ts < since) || (until > 0 && ts > until) {
				continue
			}
			result = append(result, &banexg.FundingRate{
				Symbol: e.symbolOf(arr[i].Symbol, market.Type), FundingRate: utils.StrToFloat(arr[i].FundingRate),
				Timestamp: ts, Info: raws[i],
			})
		}
		// enough rows for an open ended request, or the page reached back before since
		if len(arr) < 100 || (since > 0 && oldest < since) || (since <= 0 && limit > 0 && len(result) >= limit) {
			break
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Timestamp < result[j].Timestamp })
	if limit > 0 && len(result) > limit {
		if since > 0 {
			result = result[:limit]
		} else {
			result = result[len(result)-limit:]
		}
	}
	return result, nil
}
