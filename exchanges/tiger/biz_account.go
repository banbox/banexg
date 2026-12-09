package tiger

import (
	"encoding/json"
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// configuredAccount is the account number of the default credential ("" when not configured).
func (e *Tiger) configuredAccount() string {
	_, creds, err := e.GetAccountCreds(e.GetAccName(nil))
	if err != nil {
		return ""
	}
	return creds.UID
}

// listAccounts caches `accounts` once per account name; it fills accIDs (first account) and accTypes.
func (e *Tiger) listAccounts(accName string) *errs.Error {
	e.accLock.Lock()
	defer e.accLock.Unlock()
	if e.accIDs[accName] != "" {
		return nil
	}
	page, err := requestTo[ItemPage](e, "accounts", MethodAccounts, map[string]interface{}{banexg.ParamAccount: accName})
	if err != nil {
		return err
	}
	for _, row := range page.Items {
		var a AccountInfo
		if err = utils.UnmarshalTo(row, &a); err != nil {
			return err
		}
		if e.accIDs[accName] == "" {
			e.accIDs[accName] = a.Account
		}
		e.accTypes[a.Account] = a.AccountType
	}
	if e.accIDs[accName] == "" {
		return errs.NewMsg(errs.CodeDataNotFound, "tiger: no account bound to the tiger id")
	}
	return nil
}

// accountID resolves the account number of a call: params[ParamAccountID], else Credential.UID, else the first
// account of `accounts`.
func (e *Tiger) accountID(params map[string]interface{}) (string, *errs.Error) {
	if id := utils.GetMapVal(params, ParamAccountID, ""); id != "" {
		return id, nil
	}
	accName, creds, err := e.GetAccountCreds(e.GetAccName(params))
	if err != nil {
		return "", err
	}
	if creds.UID != "" {
		return creds.UID, nil
	}
	if err = e.listAccounts(accName); err != nil {
		return "", err
	}
	e.accLock.Lock()
	defer e.accLock.Unlock()
	return e.accIDs[accName], nil
}

// withAccount returns a copy of params with ParamAccountID set.
func (e *Tiger) withAccount(params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	args := utils.SafeParams(params)
	id, err := e.accountID(args)
	if err != nil {
		return nil, err
	}
	args[ParamAccountID] = id
	return args, nil
}

// isPrime reports whether the account is a comprehensive (STANDARD) account, which has its own assets method.
func (e *Tiger) isPrime(params map[string]interface{}, id string) (bool, *errs.Error) {
	if err := e.listAccounts(e.GetAccName(params)); err != nil {
		return false, err
	}
	e.accLock.Lock()
	defer e.accLock.Unlock()
	return e.accTypes[id] == typePrime, nil
}

// FetchBalance reports the account cash. Global and paper accounts (`assets`): one entry in the account currency,
// Total = net liquidation value, Free = cash. Comprehensive accounts (`prime_assets`): one entry per currency of
// the securities segment, Total = cash balance, Free = cash available for trade (net liquidation stays in Info).
func (e *Tiger) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args, err := e.withAccount(params)
	if err != nil {
		return nil, err
	}
	prime, err := e.isPrime(args, args[ParamAccountID].(string))
	if err != nil {
		return nil, err
	}
	method := MethodAssets
	if prime {
		method = MethodPrimeAssets
	}
	raw, err := e.RequestData("FetchBalance", method, args)
	if err != nil {
		return nil, err
	}
	var page AssetPage
	if err = utils.UnmarshalTo(raw, &page); err != nil {
		return nil, err
	}
	res := &banexg.Balances{
		TimeStamp: e.MilliSeconds(), Free: map[string]float64{}, Used: map[string]float64{},
		Total: map[string]float64{}, Assets: map[string]*banexg.Asset{},
	}
	set := func(cur string, free, total float64) *banexg.Asset {
		if cur == "" {
			return nil
		}
		res.Free[cur], res.Used[cur], res.Total[cur] = free, total-free, total
		res.Assets[cur] = &banexg.Asset{Code: cur, Free: free, Used: total - free, Total: total}
		return res.Assets[cur]
	}
	if len(page.Items) == 0 {
		return res, nil
	}
	var a Asset
	if err = utils.UnmarshalTo(page.Items[0], &a); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(page.Items[0], &res.Info)
	for _, s := range a.Segments {
		if s.Category != "S" && len(a.Segments) > 1 {
			continue
		}
		if prime {
			for _, c := range s.CurrencyAssets {
				set(c.Currency, float64(c.CashAvailable), float64(c.CashBalance))
			}
			if as := res.Assets[s.Currency]; as != nil { // net liquidation of the segment, in its currency
				as.Equity = float64(s.NetLiquidation)
			}
		} else if a.NetLiquidation == 0 {
			a.Currency, a.NetLiquidation, a.CashValue = s.Currency, s.NetLiquidation, s.CashValue
		}
	}
	if !prime {
		if as := set(a.Currency, float64(a.CashValue), float64(a.NetLiquidation)); as != nil {
			as.Equity, as.MarginFree, as.BuyingPower = float64(a.NetLiquidation), float64(a.AvailableFunds), float64(a.BuyingPower)
		}
	}
	return res, nil
}

func (e *Tiger) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args, err := e.withAccount(params)
	if err != nil {
		return nil, err
	}
	args["sec_type"], args["currency"], args["market"] = "STK", "ALL", "ALL"
	page, err := requestTo[ItemPage](e, "FetchPositions", MethodPositions, args)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	res := make([]*banexg.Position, 0, len(page.Items))
	for _, row := range page.Items {
		p, info, err := utils.DecodeItem[Position](row)
		if err != nil {
			return nil, err
		}
		pos := e.parsePosition(p, info)
		if _, ok := set[pos.Symbol]; len(set) == 0 || ok {
			res = append(res, pos)
		}
	}
	return res, nil
}

func (e *Tiger) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchAccountPositions(symbols, params)
}

func (e *Tiger) parsePosition(p *Position, info *banexg.Info) *banexg.Position {
	qty := joinQty(p.Position, p.PositionScale)
	if p.PositionQty != nil {
		qty = *p.PositionQty
	}
	side := banexg.PosSideLong
	if qty < 0 {
		side = banexg.PosSideShort
	}
	ts := int64(p.UpdateTime)
	if ts <= 0 {
		ts = e.MilliSeconds()
	}
	return &banexg.Position{
		Symbol:        e.symbolOf(p.Market, p.Symbol),
		TimeStamp:     ts,
		Side:          side,
		Contracts:     math.Abs(qty),
		Currency:      p.Currency,
		ContractSize:  1,
		EntryPrice:    float64(p.AverageCost),
		MarkPrice:     float64(p.LatestPrice),
		Notional:      math.Abs(float64(p.MarketValue)),
		UnrealizedPnl: float64(p.UnrealizedPnl),
		Percentage:    roundN(float64(p.UnrealizedRate) * 100),
		MarginMode:    banexg.MarginCross,
		Info:          info,
	}
}
