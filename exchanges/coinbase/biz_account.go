package coinbase

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance sums the account (wallet) balances per currency: Free is the available balance, Used the hold.
func (e *Coinbase) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	if marketType != banexg.MarketSpot {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "coinbase supports spot only, got: %s", marketType)
	}
	args["limit"] = pageLimit
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for {
		page, _, err := banexg.RequestItem[AccountsRes](e.Exchange, "FetchBalance", MethodGetAccounts, utils.SafeParams(args))
		if err != nil {
			return nil, err
		}
		for _, acc := range page.Accounts {
			code := e.SafeCurrencyCode(acc.Currency)
			ast := res.Assets[code]
			if ast == nil {
				ast = &banexg.Asset{Code: code}
				res.Assets[code] = ast
			}
			ast.Free += float64(acc.Available.Value)
			ast.Used += float64(acc.Hold.Value)
		}
		if !page.HasNext || page.Cursor == "" || page.Cursor == args["cursor"] {
			return res.Init(), nil
		}
		args["cursor"] = page.Cursor
	}
}
