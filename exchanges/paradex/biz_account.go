package paradex

import (
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Paradex) fetchSummary(args map[string]interface{}) (*AccountSummary, *banexg.Info, *errs.Error) {
	text, err := e.callPrivate(MethodAccount, banexg.AccParams(args))
	if err != nil {
		return nil, nil, err
	}
	return utils.DecodeItem[AccountSummary]([]byte(text))
}

// parseBalance combines the token balances (wallet balance without unrealized pnl) with the margin summary,
// which describes the settlement asset: total = account value (equity), free = free collateral, used = the rest,
// upol = account value less total collateral.
func parseBalance(rows []*Balance, sum *AccountSummary, info *banexg.Info) *banexg.Balances {
	res := &banexg.Balances{TimeStamp: sum.UpdatedAt, Info: info, Assets: map[string]*banexg.Asset{}}
	for _, b := range rows {
		res.Assets[b.Token] = &banexg.Asset{Code: b.Token, Total: float64(b.Size), Free: float64(b.Size)}
	}
	code := sum.SettlementAsset
	if code == "" {
		code = "USDC"
	}
	ast := res.Assets[code]
	if ast == nil {
		ast = &banexg.Asset{Code: code, Total: float64(sum.TotalCollateral)}
		res.Assets[code] = ast
	}
	ast.Free = math.Max(float64(sum.FreeCollateral), 0)
	ast.Used = float64(sum.InitialMarginRequirement)
	ast.UPol = float64(sum.AccountValue) - float64(sum.TotalCollateral)
	ast.Total = float64(sum.AccountValue)
	ast.UsedFromTotal()
	return res.Init()
}

// FetchBalance reads the token balances and the margin summary of the account.
func (e *Paradex) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	sum, info, err := e.fetchSummary(args)
	if err != nil {
		return nil, err
	}
	rows, _, err := listOf[Balance](e, true, MethodBalance, banexg.AccParams(args))
	if err != nil {
		return nil, err
	}
	bal := parseBalance(rows, sum, info)
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockBalance != nil {
		acc.LockBalance.Lock()
		acc.MarBalances[banexg.MarketLinear] = bal
		acc.LockBalance.Unlock()
	}
	return bal, nil
}

// FetchAccountAccess reports whether the credentials sign in and read the account. Subkeys and the main key
// both sign orders; the API does not expose the key scope.
func (e *Paradex) FetchAccountAccess(params map[string]interface{}) (*banexg.AccountAccess, *errs.Error) {
	_, info, err := e.fetchSummary(utils.SafeParams(params))
	if err != nil {
		return nil, err
	}
	return &banexg.AccountAccess{MarginMode: banexg.MarginCross, Info: info}, nil
}

func (e *Paradex) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	rows, infos, err := listOf[Position](e, true, MethodPositions, banexg.AccParams(args))
	if err != nil {
		return nil, err
	}
	res := make([]*banexg.Position, 0, len(rows))
	for i, r := range rows {
		if pos := e.parsePosition(r, infos[i]); pos != nil && (len(symbols) == 0 || containsStr(symbols, pos.Symbol)) {
			res = append(res, pos)
		}
	}
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockPos != nil {
		acc.LockPos.Lock()
		acc.MarPositions[banexg.MarketLinear] = res
		acc.LockPos.Unlock()
	}
	return res, nil
}

func (e *Paradex) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

func containsStr(arr []string, v string) bool {
	for _, s := range arr {
		if s == v {
			return true
		}
	}
	return false
}

// parsePosition converts a position; closed positions (size 0) yield nil. The notional is the entry cost
// (the position response carries no mark price) and the margin is cross.
func (e *Paradex) parsePosition(p *Position, info *banexg.Info) *banexg.Position {
	size := float64(p.Size)
	if size == 0 || p.Status == "CLOSED" {
		return nil
	}
	notional := math.Abs(float64(p.Cost))
	pos := &banexg.Position{
		ID: p.Market, Symbol: e.SymbolByID(p.Market, ""), TimeStamp: p.LastUpdatedAt, Side: banexg.PosSideLong,
		Contracts: math.Abs(size), ContractSize: 1, EntryPrice: float64(p.AvgEntryPrice), Notional: notional,
		Leverage: int(math.Round(float64(p.Leverage))), UnrealizedPnl: float64(p.UnrealizedPnl),
		LiquidationPrice: float64(p.LiquidationPrice), MarginMode: banexg.MarginCross, Info: info,
	}
	if size < 0 {
		pos.Side = banexg.PosSideShort
	}
	if pos.Leverage > 0 {
		pos.InitialMargin = notional / float64(pos.Leverage)
		pos.InitialMarginPct = 1 / float64(pos.Leverage)
	}
	pos.Collateral = pos.InitialMargin + pos.UnrealizedPnl
	return pos
}
