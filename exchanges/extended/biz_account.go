package extended

import (
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const defCollateral = "USDC"

// fetchBalance reads the collateral balance; the API answers 404 for an account without balance.
func (e *Extended) fetchBalance(args map[string]interface{}) (*Balance, *banexg.Info, *errs.Error) {
	text, err := e.CallApi(MethodBalance, MethodBalance, banexg.AccParams(args))
	if err != nil {
		if err.Code == errs.CodeDataNotFound {
			return &Balance{CollateralName: defCollateral}, nil, nil
		}
		return nil, nil, err
	}
	return decodeData[Balance](text)
}

// parseBalance maps the collateral to one asset: total = equity (wallet balance plus unrealised pnl, which
// upol repeats), free = available for trade, used = the rest.
func parseBalance(b *Balance, info *banexg.Info) *banexg.Balances {
	code := b.CollateralName
	if code == "" {
		code = defCollateral
	}
	total := float64(b.Equity)
	if b.Equity == 0 {
		total = float64(b.Balance + b.UnrealisedPnl)
	}
	asset := &banexg.Asset{Code: code, Total: total, Free: math.Max(float64(b.AvailForTrade), 0),
		Used: float64(b.InitialMargin), UPol: float64(b.UnrealisedPnl)}
	res := &banexg.Balances{TimeStamp: b.UpdatedTime, Info: info, Assets: map[string]*banexg.Asset{code: asset.UsedFromTotal()}}
	return res.Init()
}

// FetchBalance reads the collateral balance of the account (spot balances are not included).
func (e *Extended) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	b, info, err := e.fetchBalance(args)
	if err != nil {
		return nil, err
	}
	bal := parseBalance(b, info)
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockBalance != nil {
		acc.LockBalance.Lock()
		acc.MarBalances[banexg.MarketLinear] = bal
		acc.LockBalance.Unlock()
	}
	return bal, nil
}

// FetchAccountAccess reports whether the API key reads the account. The key scope is not exposed by the API.
func (e *Extended) FetchAccountAccess(params map[string]interface{}) (*banexg.AccountAccess, *errs.Error) {
	text, err := e.CallApi(MethodAccount, MethodAccount, banexg.AccParams(utils.SafeParams(params)))
	if err != nil {
		return nil, err
	}
	_, info, err := decodeData[AccountInfo](text)
	if err != nil {
		return nil, err
	}
	return &banexg.AccountAccess{MarginMode: banexg.MarginCross, Info: info}, nil
}

func (e *Extended) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	ids, err := e.marketIDs(symbols)
	if err != nil {
		return nil, err
	}
	req := banexg.AccParams(args)
	if len(ids) > 0 {
		req["market"] = ids
	}
	text, err := e.CallApi(MethodPositions, MethodPositions, req)
	if err != nil {
		return nil, err
	}
	rows, infos, err := decodeList[Position](text)
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Position, 0, len(rows))
	for i, r := range rows {
		if pos := e.parsePosition(r, infos[i]); pos != nil {
			res = append(res, pos)
		}
	}
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockPos != nil && len(symbols) == 0 {
		acc.LockPos.Lock()
		acc.MarPositions[banexg.MarketLinear] = res
		acc.LockPos.Unlock()
	}
	return res, nil
}

func (e *Extended) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

// parsePosition converts a position; closed ones (size 0) yield nil. Margin is cross.
func (e *Extended) parsePosition(p *Position, info *banexg.Info) *banexg.Position {
	size := float64(p.Size)
	if size == 0 {
		return nil
	}
	pos := &banexg.Position{
		ID: string(p.ID), Symbol: e.SymbolByID(p.Market, ""), TimeStamp: p.UpdatedAt, Side: banexg.PosSideLong,
		Contracts: math.Abs(size), ContractSize: 1, EntryPrice: float64(p.OpenPrice), MarkPrice: float64(p.MarkPrice),
		Notional: float64(p.Value), Leverage: int(math.Round(float64(p.Leverage))), UnrealizedPnl: float64(p.UnrealisedPnl),
		LiquidationPrice: float64(p.LiquidationPrice), InitialMargin: float64(p.Margin), MarginMode: banexg.MarginCross, Info: info,
	}
	if p.Side == "SHORT" {
		pos.Side = banexg.PosSideShort
	}
	if pos.Leverage > 0 {
		pos.InitialMarginPct = 1 / float64(pos.Leverage)
	}
	pos.Collateral = pos.InitialMargin + pos.UnrealizedPnl
	return pos
}
