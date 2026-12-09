package longbridge

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance returns per-currency cash: Free is available_cash, Used is frozen_cash. net_assets and buy_power are
// account level: they go to the Asset of the account currency (Equity, BuyingPower). Cash to be settled is in Info.
func (e *Longbridge) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	raw, err := e.request(MethodAssetAccount, utils.SafeParams(params))
	if err != nil {
		return nil, err
	}
	var rsp accountList
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for _, acc := range rsp.List {
		for _, c := range acc.CashInfos {
			a := res.Assets[c.Currency]
			if a == nil {
				a = &banexg.Asset{Code: c.Currency}
				res.Assets[c.Currency] = a
			}
			a.Free += float64(c.AvailableCash)
			a.Used += float64(c.FrozenCash)
		}
		if a := res.Assets[acc.Currency]; a != nil { // net assets and buying power are account level, in the account currency
			a.Equity += float64(acc.NetAssets)
			a.BuyingPower += float64(acc.BuyPower)
		}
	}
	_ = json.Unmarshal(raw, &res.Info)
	return res.Init(), nil
}

func (e *Longbridge) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	if len(symbols) > 0 {
		lbs := make([]string, len(symbols))
		for i, s := range symbols {
			lbs[i] = toLB(s)
		}
		args["symbol"] = lbs
	}
	raw, err := e.request(MethodAssetStock, args)
	if err != nil {
		return nil, err
	}
	var rsp stockList
	if err = utils.UnmarshalTo(raw, &rsp); err != nil {
		return nil, err
	}
	var res []*banexg.Position
	for _, grp := range rsp.List {
		for _, item := range grp.StockInfo {
			var p stockPos
			if err = utils.UnmarshalTo(item, &p); err != nil {
				return nil, err
			}
			if p.Quantity == 0 {
				continue
			}
			info := banexg.NewInfo(item)
			side, qty := banexg.PosSideLong, float64(p.Quantity)
			if qty < 0 {
				side, qty = banexg.PosSideShort, -qty
			}
			res = append(res, &banexg.Position{
				Symbol: toStd(p.Symbol), Side: side, Contracts: qty, Frozen: qty - min(max(float64(p.Available), 0), qty), Currency: p.Currency, ContractSize: 1, EntryPrice: float64(p.CostPrice),
				Notional: qty * float64(p.CostPrice), Leverage: 1, MarginMode: banexg.MarginCross, Info: info,
			})
		}
	}
	return res, nil
}

func (e *Longbridge) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}
