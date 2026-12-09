package okx

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// OptSummary is one row of public/opt-summary. delta/gamma/vega/theta are in coins (PA); the *BS fields are
// Black-Scholes values in USD, which FetchGreeks reports (the coin variants stay in Info).
type OptSummary struct {
	InstId  string `json:"instId"`
	Ts      string `json:"ts"`
	DeltaBS string `json:"deltaBS"`
	GammaBS string `json:"gammaBS"`
	ThetaBS string `json:"thetaBS"`
	VegaBS  string `json:"vegaBS"`
	FwdPx   string `json:"fwdPx"`
	MarkVol string `json:"markVol"`
	BidVol  string `json:"bidVol"`
	AskVol  string `json:"askVol"`
}

// FetchGreeks returns greeks and IV of option symbols. One public/opt-summary request is made per option
// family (taken from the symbols' markets); with no symbols params must carry instFamily (or uly), e.g.
// {"instFamily": "BTC-USD"}, and the whole chain is returned. Rho is not provided by OKX.
func (e *OKX) FetchGreeks(symbols []string, params map[string]interface{}) ([]*banexg.OptionGreeks, *errs.Error) {
	args := utils.SafeParams(params)
	var families []string
	if len(symbols) > 0 {
		seen := map[string]bool{}
		for _, symbol := range symbols {
			market, err := e.GetMarket(symbol)
			if err != nil {
				return nil, err
			}
			if !market.Option {
				return nil, errs.NewMsg(errs.CodeParamInvalid, "%s is not an option", symbol)
			}
			fam, _ := market.Info.Map()[FldInstFamily].(string)
			if fam != "" && !seen[fam] {
				seen[fam] = true
				families = append(families, fam)
			}
		}
	} else if _, ok := args[FldInstFamily]; !ok {
		if _, ok = args[FldUly]; !ok {
			return nil, errs.NewMsg(errs.CodeParamRequired, "symbols or params instFamily/uly is required")
		}
	}
	if len(families) == 0 {
		families = []string{""}
	}
	want := banexg.BuildSymbolSet(symbols)
	tryNum := e.GetRetryNum("FetchGreeks", 1)
	var res []*banexg.OptionGreeks
	for _, fam := range families {
		req := utils.SafeParams(args)
		if fam != "" {
			req[FldInstFamily] = fam
		}
		rsp := requestRetry[[]map[string]interface{}](e, MethodPublicGetOptSummary, req, tryNum)
		if rsp.Error != nil {
			return nil, rsp.Error
		}
		rows, err := decodeResult[OptSummary](rsp.Result)
		if err != nil {
			return nil, err
		}
		for i, row := range rows {
			market := getMarketByIDAny(e, row.InstId, banexg.MarketOption)
			if market == nil {
				continue
			}
			if _, ok := want[market.Symbol]; want != nil && !ok {
				continue
			}
			res = append(res, &banexg.OptionGreeks{
				Symbol: market.Symbol, TimeStamp: parseInt(row.Ts),
				Delta: parseFloat(row.DeltaBS), Gamma: parseFloat(row.GammaBS), Vega: parseFloat(row.VegaBS), Theta: parseFloat(row.ThetaBS),
				MarkIV: parseFloat(row.MarkVol), BidIV: parseFloat(row.BidVol), AskIV: parseFloat(row.AskVol),
				Underlying: parseFloat(row.FwdPx), Info: banexg.InfoOf(rsp.Result[i]),
			})
		}
	}
	return res, nil
}
