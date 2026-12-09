package coinbase

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var _ banexg.MyTradesFetcher = (*Coinbase)(nil)

// FetchMyTrades returns account fills ascending by time (the endpoint lists newest first, so the
// newest `limit` fills are kept). since/ParamUntil bound the trade time; symbol is optional.
func (e *Coinbase) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	if symbol != "" {
		var market *banexg.Market
		var err *errs.Error
		if args, market, err = e.LoadArgsMarket(symbol, args); err != nil {
			return nil, err
		}
		args["product_ids"] = []string{market.ID}
	} else if _, _, err := e.LoadArgsMarketType(args); err != nil {
		return nil, err
	}
	if since > 0 {
		args["start_sequence_timestamp"] = msToRFC3339(since)
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args["end_sequence_timestamp"] = msToRFC3339(until)
	}
	args["limit"] = pageSize(limit)
	var res []*banexg.MyTrade
	for {
		page, info, err := banexg.RequestItem[FillsRes](e.Exchange, banexg.ApiFetchMyTrades, MethodGetFills, utils.SafeParams(args))
		if err != nil {
			return nil, err
		}
		rows, _ := info.Map()["fills"].([]interface{})
		for i, f := range page.Fills {
			var fi *banexg.Info
			if i < len(rows) {
				m, _ := rows[i].(map[string]interface{})
				fi = banexg.InfoOf(m)
			}
			res = append(res, parseFill(e, f, fi))
		}
		if page.Cursor == "" || page.Cursor == args["cursor"] || len(page.Fills) == 0 || limit > 0 && len(res) >= limit {
			break
		}
		args["cursor"] = page.Cursor
	}
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	for i, j := 0, len(res)-1; i < j; i, j = i+1, j-1 { // newest first on the wire
		res[i], res[j] = res[j], res[i]
	}
	cums := map[string]float64{}
	for _, t := range res {
		cums[t.Order] += t.Amount
		t.Filled = cums[t.Order]
	}
	return res, nil
}

// parseFill: size is in quote currency when size_in_quote is set; the commission is paid in quote currency.
func parseFill(e *Coinbase, f *Fill, info *banexg.Info) *banexg.MyTrade {
	symbol, quote := f.ProductId, ""
	if m := e.MarketByID(f.ProductId, banexg.MarketSpot); m != nil {
		symbol, quote = m.Symbol, m.Quote
	}
	price, amount := float64(f.Price), float64(f.Size)
	if f.SizeInQuote && price > 0 {
		amount /= price
	}
	maker := f.Liquidity == "MAKER"
	var fee *banexg.Fee
	if f.Commission != 0 {
		fee = &banexg.Fee{IsMaker: maker, Currency: quote, Cost: float64(f.Commission)}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: f.TradeId, Symbol: symbol, Side: strings.ToLower(f.Side), Amount: amount, Price: price,
			Cost: amount * price, Order: f.OrderId, Timestamp: utils.ParseTimeMs(f.TradeTime), Maker: maker, Fee: fee, Info: info},
		Average: price, Info: info,
	}
}
