package binance

import (
	"context"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// OptionMark is one row of eapi /mark. IVs are decimals (0.97 = 97%); bidIV/askIV are -1 when there is no quote.
type OptionMark struct {
	Symbol    string  `json:"symbol"`
	MarkPrice float64 `json:"markPrice,string"`
	BidIV     float64 `json:"bidIV,string"`
	AskIV     float64 `json:"askIV,string"`
	MarkIV    float64 `json:"markIV,string"`
	Delta     float64 `json:"delta,string"`
	Theta     float64 `json:"theta,string"`
	Gamma     float64 `json:"gamma,string"`
	Vega      float64 `json:"vega,string"`
}

type optionIndex struct {
	IndexPrice float64 `json:"indexPrice,string"`
	Time       int64   `json:"time"`
}

// FetchGreeks returns greeks and IV of European options from eapi /mark (all options when symbols is empty;
// markets must be loaded). Underlying is the index price of the option's underlying (/index, one request per
// underlying) and TimeStamp that index's server time. Binance reports no rho; a missing bid/ask IV (-1) is 0.
func (e *Binance) FetchGreeks(symbols []string, params map[string]interface{}) ([]*banexg.OptionGreeks, *errs.Error) {
	args := utils.SafeParams(params)
	var want map[string]struct{} // resolved market symbols (the input may be exchange ids)
	for _, symbol := range symbols {
		market, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		if !market.Option {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "%s is not an option", symbol)
		}
		if want == nil {
			want = map[string]struct{}{}
		}
		want[market.Symbol] = struct{}{}
		if len(symbols) == 1 {
			args["symbol"] = market.ID
		}
	}
	tryNum := e.GetRetryNum("FetchGreeks", 1)
	rsp := e.RequestApiRetry(context.Background(), MethodEapiPublicGetMark, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var rows []*OptionMark
	infos, uerr := utils.UnmarshalStringMapArr(banexg.EnsureArrStr(rsp.Content), &rows)
	if uerr != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, uerr)
	}
	indexes := map[string]*optionIndex{}
	var res []*banexg.OptionGreeks
	for i, row := range rows {
		market := e.MarketByID(row.Symbol, banexg.MarketOption)
		if market == nil {
			continue
		}
		if _, ok := want[market.Symbol]; want != nil && !ok {
			continue
		}
		under, _ := market.Info.Get("underlying").(string)
		idx, ok := indexes[under]
		if !ok {
			var err *errs.Error
			if idx, err = e.fetchOptionIndex(under, tryNum); err != nil {
				return nil, err
			}
			indexes[under] = idx
		}
		res = append(res, &banexg.OptionGreeks{
			Symbol: market.Symbol, TimeStamp: idx.Time, Underlying: idx.IndexPrice, Info: infos[i],
			Delta: row.Delta, Gamma: row.Gamma, Vega: row.Vega, Theta: row.Theta,
			MarkIV: row.MarkIV, BidIV: max(row.BidIV, 0), AskIV: max(row.AskIV, 0), MarkPrice: optDiv(row.MarkPrice, optUnit(market)),
		})
	}
	return res, nil
}

func (e *Binance) fetchOptionIndex(underlying string, tryNum int) (*optionIndex, *errs.Error) {
	rsp := e.RequestApiRetry(context.Background(), MethodEapiPublicGetIndex, map[string]interface{}{"underlying": underlying}, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var idx optionIndex
	if _, err := utils.UnmarshalStringMap(rsp.Content, &idx); err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	return &idx, nil
}

var _ banexg.GreeksFetcher = (*Binance)(nil)
