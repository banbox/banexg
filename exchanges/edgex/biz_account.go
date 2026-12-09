package edgex

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// acctParams returns the request params of an account: the account selector of args plus its accountId.
func (e *Edgex) acctParams(args map[string]interface{}, kv ...interface{}) (map[string]interface{}, *errs.Error) {
	_, creds, err := e.GetAccountCreds(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	if _, err2 := strconv.ParseUint(creds.UID, 10, 64); err2 != nil {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "edgex UID must be the numeric account id")
	}
	req := banexg.AccParams(args, kv...)
	req["accountId"] = creds.UID
	return req, nil
}

type accountRaw struct {
	PositionList []json.RawMessage `json:"positionList"`
}

func (e *Edgex) fetchAccountAsset(args map[string]interface{}) (*AccountAsset, *accountRaw, *banexg.Info, *errs.Error) {
	req, err := e.acctParams(args)
	if err != nil {
		return nil, nil, nil, err
	}
	raw, err := e.request(MethodAccountAsset, req)
	if err != nil {
		return nil, nil, nil, err
	}
	acc, info, err := utils.DecodeItem[AccountAsset](raw)
	if err != nil {
		return nil, nil, nil, err
	}
	var rows accountRaw
	if err = utils.UnmarshalTo(raw, &rows); err != nil {
		return nil, nil, nil, err
	}
	return acc, &rows, info, nil
}

// FetchBalance reads the collateral. Per coin: total = total equity (collateral plus unrealized pnl),
// free = available amount, used = the rest.
func (e *Edgex) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	meta, err := e.loadMeta(false)
	if err != nil {
		return nil, err
	}
	acc, _, info, err := e.fetchAccountAsset(args)
	if err != nil {
		return nil, err
	}
	bal := parseBalance(meta, acc, info)
	if a, err := e.GetAccount(e.GetAccName(args)); err == nil && a.LockBalance != nil {
		a.LockBalance.Lock()
		a.MarBalances[banexg.MarketLinear] = bal
		a.LockBalance.Unlock()
	}
	return bal, nil
}

func parseBalance(meta *Meta, acc *AccountAsset, info *banexg.Info) *banexg.Balances {
	res := &banexg.Balances{Info: info, Assets: map[string]*banexg.Asset{}}
	code := func(id string) string {
		if c := meta.coin(id); c != nil {
			return c.CoinName
		}
		return id
	}
	for _, c := range acc.CollateralAssetModelList {
		total, free := float64(c.TotalEquity), float64(c.AvailableAmount)
		res.Assets[code(c.CoinID)] = &banexg.Asset{Code: code(c.CoinID), Total: total, Free: free, Used: math.Max(total-free, 0)}
	}
	for _, c := range acc.CollateralList { // collateral without a model entry
		if a := res.Assets[code(c.CoinID)]; a == nil && float64(c.Amount) != 0 {
			res.Assets[code(c.CoinID)] = &banexg.Asset{Code: code(c.CoinID), Total: float64(c.Amount), Free: float64(c.Amount)}
		}
	}
	var upol float64 // positions are margined by the one collateral coin
	for _, p := range acc.PositionAssetList {
		upol += float64(p.UnrealizePnl)
	}
	if len(acc.CollateralAssetModelList) > 0 {
		res.Assets[code(acc.CollateralAssetModelList[0].CoinID)].UPol = upol
	}
	return res.Init()
}

// FetchAccountAccess reports whether the credentials can read the account. The key scope is not exposed.
func (e *Edgex) FetchAccountAccess(params map[string]interface{}) (*banexg.AccountAccess, *errs.Error) {
	_, _, info, err := e.fetchAccountAsset(utils.SafeParams(params))
	if err != nil {
		return nil, err
	}
	return &banexg.AccountAccess{Info: info}, nil
}

// parsePositions converts the open positions (openSize != 0; a negative size is short).
func (e *Edgex) parsePositions(acc *AccountAsset, rows *accountRaw) ([]*banexg.Position, *errs.Error) {
	assets := make(map[string]*PositionAsset, len(acc.PositionAssetList))
	for _, a := range acc.PositionAssetList {
		assets[a.ContractID] = a
	}
	var res []*banexg.Position
	for i, p := range acc.PositionList {
		size := float64(p.OpenSize)
		if size == 0 {
			continue
		}
		var info *banexg.Info
		if i < len(rows.PositionList) {
			info = banexg.NewInfo(rows.PositionList[i])
		}
		pos := &banexg.Position{
			ID: p.ContractID, Symbol: e.SymbolByID(p.ContractID, ""), TimeStamp: msOf(p.UpdatedTime), Side: banexg.PosSideLong,
			Contracts: math.Abs(size), ContractSize: 1, Notional: math.Abs(float64(p.OpenValue)), MarginMode: banexg.MarginCross, Info: info,
		}
		if size < 0 {
			pos.Side = banexg.PosSideShort
		}
		pos.EntryPrice = pos.Notional / pos.Contracts
		if a := assets[p.ContractID]; a != nil {
			if v := float64(a.AvgEntryPrice); v > 0 {
				pos.EntryPrice = v
			}
			pos.MarkPrice = math.Abs(float64(a.PositionValue)) / pos.Contracts
			pos.Notional = math.Abs(float64(a.PositionValue))
			pos.Leverage = int(math.Round(float64(a.MaxLeverage)))
			pos.InitialMargin, pos.UnrealizedPnl = float64(a.InitialMargin), float64(a.UnrealizePnl)
			pos.LiquidationPrice = float64(a.LiquidatePx)
			pos.Collateral = pos.InitialMargin + pos.UnrealizedPnl
			if pos.Notional > 0 {
				pos.InitialMarginPct = pos.InitialMargin / pos.Notional
			}
		}
		res = append(res, pos)
	}
	return res, nil
}

func (e *Edgex) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	acc, rows, _, err := e.fetchAccountAsset(args)
	if err != nil {
		return nil, err
	}
	all, err := e.parsePositions(acc, rows)
	if err != nil {
		return nil, err
	}
	if a, err := e.GetAccount(e.GetAccName(args)); err == nil && a.LockPos != nil {
		a.LockPos.Lock()
		a.MarPositions[banexg.MarketLinear] = all
		a.LockPos.Unlock()
	}
	if len(symbols) == 0 {
		return all, nil
	}
	res := make([]*banexg.Position, 0, len(symbols))
	for _, p := range all {
		if slices.Contains(symbols, p.Symbol) {
			res = append(res, p)
		}
	}
	return res, nil
}

func (e *Edgex) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}
