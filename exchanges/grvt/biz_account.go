package grvt

import (
	"math"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var perpKind = []string{"PERPETUAL"}

func (e *Grvt) fetchSubAccount(args map[string]interface{}) (*SubAccount, *banexg.Info, *errs.Error) {
	raw, err := e.request(true, MethodAccountSum, banexg.AccParams(args))
	if err != nil {
		return nil, nil, err
	}
	return utils.DecodeItem[SubAccount](raw)
}

// FetchBalance reads the sub account summary. Per currency: total = balance, free = available_to_transfer.
// The settle currency also carries the unrealized pnl; margin figures are kept in Balances.Info.
func (e *Grvt) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	sub, info, err := e.fetchSubAccount(args)
	if err != nil {
		return nil, err
	}
	bal := parseBalance(sub, info)
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockBalance != nil {
		acc.LockBalance.Lock()
		acc.MarBalances[banexg.MarketLinear] = bal
		acc.LockBalance.Unlock()
	}
	return bal, nil
}

func parseBalance(sub *SubAccount, info *banexg.Info) *banexg.Balances {
	res := &banexg.Balances{TimeStamp: nsMs(sub.EventTime), Info: info, Assets: map[string]*banexg.Asset{}}
	for _, b := range sub.SpotBalances {
		total, free := float64(b.Balance), float64(b.AvailToTrf)
		res.Assets[b.Currency] = &banexg.Asset{Code: b.Currency, Total: total, Free: free, Used: math.Max(total-free, 0)}
	}
	ast := res.Assets[sub.SettleCurrency]
	if ast == nil && sub.SettleCurrency != "" {
		ast = &banexg.Asset{Code: sub.SettleCurrency, Total: float64(sub.TotalEquity), Free: float64(sub.AvailBalance)}
		ast.Used = math.Max(ast.Total-ast.Free, 0)
		res.Assets[sub.SettleCurrency] = ast
	}
	if ast != nil {
		ast.UPol = float64(sub.UnrealizedPnl)
	}
	return res.Init()
}

// FetchAccountAccess reports whether the credentials log in and read the sub account. GRVT API keys are
// scoped (read/trade) on the web UI but the scope is not exposed by an API, so the flags stay unknown.
func (e *Grvt) FetchAccountAccess(params map[string]interface{}) (*banexg.AccountAccess, *errs.Error) {
	args := utils.SafeParams(params)
	sub, info, err := e.fetchSubAccount(args)
	if err != nil {
		return nil, err
	}
	return &banexg.AccountAccess{MarginMode: strings.ToLower(sub.SettleCurrency), Info: info}, nil
}

func (e *Grvt) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	req := banexg.AccParams(args, "kind", perpKind)
	if len(symbols) == 1 {
		m, err := e.GetMarket(symbols[0])
		if err != nil {
			return nil, err
		}
		req["base"], req["quote"] = []string{m.Base}, []string{m.Quote}
	}
	raw, err := e.request(true, MethodPositions, req)
	if err != nil {
		return nil, err
	}
	rows, infos, err := utils.DecodeList[Position](raw)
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

func (e *Grvt) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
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

// parsePosition converts a position; flat positions (size 0) yield nil.
func (e *Grvt) parsePosition(p *Position, info *banexg.Info) *banexg.Position {
	size := float64(p.Size)
	if size == 0 {
		return nil
	}
	lev := float64(p.Leverage)
	notional := math.Abs(float64(p.Notional))
	isolated := strings.EqualFold(p.MarginType, "ISOLATED")
	pos := &banexg.Position{
		ID: p.Instrument, Symbol: e.SymbolByID(p.Instrument, ""), TimeStamp: nsMs(p.EventTime), Side: banexg.PosSideLong,
		Contracts: math.Abs(size), ContractSize: 1, EntryPrice: float64(p.EntryPrice), MarkPrice: float64(p.MarkPrice),
		Notional: notional, Leverage: int(math.Round(lev)), UnrealizedPnl: float64(p.UnrealizedPnl),
		LiquidationPrice: float64(p.EstLiqPrice), Percentage: float64(p.ROI), Isolated: isolated,
		MarginMode: banexg.MarginCross, Info: info,
	}
	if size < 0 {
		pos.Side = banexg.PosSideShort
	}
	if isolated {
		pos.MarginMode = banexg.MarginIsolated
		pos.InitialMargin, pos.MaintMargin = float64(p.IsolatedIM), float64(p.IsolatedMM)
	} else if lev > 0 {
		pos.InitialMargin = notional / lev
	}
	pos.Collateral = pos.InitialMargin + pos.UnrealizedPnl
	if notional > 0 {
		pos.InitialMarginPct = pos.InitialMargin / notional
		pos.MaintMarginPct = pos.MaintMargin / notional
	}
	return pos
}
