package pacifica

import (
	"math"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance returns the unified account: for linear markets USDC with the perpetual equity (account equity
// without the spot holdings), for spot the spot holdings plus the USDC cash. Free is the exchange's
// available_to_spend; unrealized pnl is not reported by the endpoint.
func (e *Pacifica) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	mt, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	info, err := getItem[accountInfo](e, "FetchBalance", MethodGetAccount, banexg.AccParams(args))
	if err != nil {
		return nil, err
	}
	bal := parseBalance(info, mt == banexg.MarketSpot)
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockBalance != nil {
		acc.LockBalance.Lock()
		acc.MarBalances[mt] = bal
		acc.LockBalance.Unlock()
	}
	return bal, nil
}

func parseBalance(info *accountInfo, spot bool) *banexg.Balances {
	res := &banexg.Balances{TimeStamp: info.UpdatedAt, Assets: map[string]*banexg.Asset{},
		Info: banexg.InfoOf(map[string]interface{}{"fee_level": info.FeeLevel, "maker_fee": float64(info.MakerFee), "taker_fee": float64(info.TakerFee),
			"available_to_withdraw": float64(info.AvailableToWithdraw)})}
	if spot {
		cash := float64(info.Balance)
		free := math.Max(math.Min(float64(info.AvailableToSpend), cash), 0)
		res.Assets[usdc] = &banexg.Asset{Code: usdc, Total: cash, Free: free, Used: cash - free}
		for _, b := range info.SpotBalances {
			total, free := float64(b.Amount), float64(b.AvailableToWithdraw)
			res.Assets[b.Symbol] = &banexg.Asset{Code: b.Symbol, Total: total, Free: free, Used: math.Max(total-free, 0)}
		}
		return res.Init()
	}
	total := float64(info.AccountEquity - info.SpotMarketValue)
	used := float64(info.TotalMarginUsed)
	free := math.Max(math.Min(float64(info.AvailableToSpend), total), 0)
	res.Assets[usdc] = &banexg.Asset{Code: usdc, Total: total, Free: free, Used: math.Max(total-free, used)}
	return res.Init()
}

// settingsOf returns the leverage and margin mode overrides of the account by symbol id (markets without an
// entry use the market's maximum leverage and cross margin).
func (e *Pacifica) settingsOf(args map[string]interface{}) (map[string]marginSetting, *errs.Error) {
	st, err := getItem[accountSettings](e, "FetchSettings", MethodGetSettings, banexg.AccParams(args))
	if err != nil {
		return nil, err
	}
	res := make(map[string]marginSetting, len(st.MarginSettings))
	for _, s := range st.MarginSettings {
		res[s.Symbol] = s
	}
	return res, nil
}

// FetchPositions returns the open perpetual positions. Leverage and margin mode come from the account settings
// and the mark price from /info/prices.
func (e *Pacifica) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	rows, _, err := getList[position](e, "FetchPositions", MethodGetPositions, banexg.AccParams(args))
	if err != nil {
		return nil, err
	}
	settings, err := e.settingsOf(args)
	if err != nil {
		return nil, err
	}
	var marks map[string]float64
	if len(rows) > 0 {
		prices, _, err := getList[price](e, "FetchPositions", MethodGetPrices, nil)
		if err != nil {
			return nil, err
		}
		marks = make(map[string]float64, len(prices))
		for _, p := range prices {
			marks[p.Symbol] = float64(p.Mark)
		}
	}
	res := make([]*banexg.Position, 0, len(rows))
	for _, r := range rows {
		if p := e.parsePosition(r, settings[r.Symbol], marks[r.Symbol]); p != nil {
			res = append(res, p)
		}
	}
	for id, s := range settings {
		e.SetCurLeverage(e.GetAccName(args), e.SymbolByID(id, ""), float64(s.Leverage))
	}
	if acc, err := e.GetAccount(e.GetAccName(args)); err == nil && acc.LockPos != nil {
		acc.LockPos.Lock()
		acc.MarPositions[banexg.MarketLinear] = res
		acc.LockPos.Unlock()
	}
	if len(symbols) > 0 {
		res = slices.DeleteFunc(res, func(p *banexg.Position) bool { return !slices.Contains(symbols, p.Symbol) })
	}
	return res, nil
}

func (e *Pacifica) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

// parsePosition maps a position row; set is the account's setting for the symbol (zero value: defaults).
func (e *Pacifica) parsePosition(r *position, set marginSetting, mark float64) *banexg.Position {
	m := e.MarketByID(r.Symbol, "")
	if m == nil || r.Amount <= 0 {
		return nil
	}
	lev := set.Leverage
	if lev <= 0 {
		lev = int(m.Limits.Leverage.Max)
	}
	amount, entry := float64(r.Amount), float64(r.EntryPrice)
	dir := 1.0
	side := banexg.PosSideLong
	if r.Side == sideAsk {
		dir, side = -1, banexg.PosSideShort
	}
	if mark <= 0 {
		mark = entry
	}
	notional := amount * mark
	margin := float64(r.Margin)
	if !r.Isolated || margin <= 0 {
		margin = notional / float64(max(lev, 1))
	}
	upnl := (mark - entry) * amount * dir
	mode := banexg.MarginCross
	if r.Isolated {
		mode = banexg.MarginIsolated
	}
	p := &banexg.Position{
		ID: r.ID, Symbol: m.Symbol, TimeStamp: r.UpdatedAt, Side: side, Contracts: amount, ContractSize: 1, EntryPrice: entry,
		MarkPrice: mark, Notional: notional, Leverage: lev, InitialMargin: margin, Collateral: margin + upnl, UnrealizedPnl: upnl,
		LiquidationPrice: float64(r.LiquidationPrice), MarginMode: mode, Isolated: r.Isolated,
		MaintMargin: maintMargin(m, notional),
	}
	if p.ID == "" {
		p.ID = r.Symbol
	}
	if notional > 0 {
		p.MaintMarginPct = p.MaintMargin / notional
		p.InitialMarginPct = margin / notional
	}
	if margin > 0 {
		p.Percentage = upnl / margin * 100
	}
	p.Info = banexg.InfoOf(map[string]interface{}{"funding": float64(r.Funding), "margin": float64(r.Margin), "created_at": r.CreatedAt})
	return p
}

// postAction signs and sends a state changing request and returns the response envelope.
func (e *Pacifica) postAction(method string, args, payload map[string]interface{}) (*envelope, *errs.Error) {
	req := utils.SafeParams(payload)
	if acc := e.GetAccName(args); acc != "" {
		req[banexg.ParamAccount] = acc
	}
	return e.call(method, method, req)
}

// SetLeverage sets the leverage of a perpetual symbol (cross or isolated, as chosen for the symbol). With an open
// position the exchange only accepts a higher leverage.
func (e *Pacifica) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if leverage < 1 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid leverage %v", leverage)
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Contract {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "leverage applies to perpetual contracts only")
	}
	lev := int(math.Round(leverage))
	if _, err = e.postAction(MethodSetLeverage, args, map[string]interface{}{"symbol": market.ID, "leverage": lev}); err != nil {
		return nil, err
	}
	e.SetCurLeverage(e.GetAccName(args), market.Symbol, float64(lev))
	return map[string]interface{}{"symbol": market.Symbol, "leverage": lev}, nil
}

// SetMarginMode switches a perpetual symbol between cross and isolated margin; the exchange refuses it while a
// position is open.
func (e *Pacifica) SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	mode, err := banexg.NormalizeMarginMode(mode)
	if err != nil {
		return nil, err
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	if !market.Contract {
		return nil, banexg.ErrMarginModeUnsupported(e.Name, "perpetual contracts only")
	}
	if _, err = e.postAction(MethodSetMargin, args, map[string]interface{}{"symbol": market.ID, "is_isolated": mode == banexg.MarginIsolated}); err != nil {
		return nil, err
	}
	return map[string]interface{}{"symbol": market.Symbol, "marginMode": mode}, nil
}

// fetchFills reads GET /trades/history newest first. since > 0 reads everything from since, otherwise the latest limit rows.
func (e *Pacifica) fetchFills(caller, symbol string, since int64, limit int, args map[string]interface{}) ([]*fill, *banexg.Market, *errs.Error) {
	var market *banexg.Market
	req := banexg.AccParams(args)
	if symbol != "" {
		var err *errs.Error
		if _, market, err = e.LoadArgsMarket(symbol, args); err != nil {
			return nil, nil, err
		}
		req["symbol"] = market.ID
	} else if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, nil, err
	}
	if since > 0 {
		req["start_time"] = since
	}
	if end := utils.GetMapVal(args, banexg.ParamUntil, int64(0)); end > 0 {
		req["end_time"] = end
	}
	maxRows := 0
	if since <= 0 {
		maxRows = limit
	}
	rows, err := pages[fill](e, caller, MethodGetTrades, req, maxRows, nil)
	slices.Reverse(rows) // oldest first
	return rows, market, err
}

// fillSide maps open_long/close_short ... to buy/sell.
func fillSide(s string) string {
	if s == "open_long" || s == "close_short" {
		return banexg.OdSideBuy
	}
	return banexg.OdSideSell
}

// FetchMyTrades returns the account fills ascending (since <= 0: the latest limit fills). Filled is the
// cumulative size of the order among the returned fills; State is left empty.
func (e *Pacifica) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	rows, _, err := e.fetchFills(banexg.ApiFetchMyTrades, symbol, since, limit, utils.SafeParams(params))
	if err != nil {
		return nil, err
	}
	cums := map[string]float64{}
	res := make([]*banexg.MyTrade, 0, len(rows))
	for _, r := range rows {
		id := string(r.OrderID)
		cums[id] = utils.RoundTo(cums[id]+float64(r.Amount), 8)
		res = append(res, fillToMyTrade(e.SymbolByID(r.Symbol, ""), r, cums[id]))
	}
	if limit > 0 && len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}

func fillToMyTrade(symbol string, r *fill, cum float64) *banexg.MyTrade {
	price, amount, maker := float64(r.Price), float64(r.Amount), r.EventType == "fulfill_maker"
	info := banexg.InfoOf(map[string]interface{}{"pnl": float64(r.Pnl), "side": r.Side, "cause": r.Cause})
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: itoa(r.HistoryID), Symbol: symbol, Side: fillSide(r.Side), Amount: amount, Price: price, Cost: amount * price,
			Order: string(r.OrderID), Timestamp: r.CreatedAt, Maker: maker,
			Fee: &banexg.Fee{IsMaker: maker, Currency: usdc, Cost: float64(r.Fee)}, Info: info},
		Filled: cum, ClientID: string(r.ClientOrderID), Average: price, PosSide: banexg.PosSideBoth, ReduceOnly: strings.HasPrefix(r.Side, "close"), Info: info,
	}
}

// FetchIncomeHistory returns funding payments ("FUNDING_FEE"), realized pnl ("REALIZED_PNL") and fees
// ("COMMISSION", negative) ascending; an empty inType returns all. since <= 0 returns the latest limit rows.
func (e *Pacifica) FetchIncomeHistory(inType string, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Income, *errs.Error) {
	args := utils.SafeParams(params)
	inType = strings.ToUpper(inType)
	if inType == "FUNDING" {
		inType = IncomeFunding
	}
	var market *banexg.Market
	if symbol != "" {
		var err *errs.Error
		if _, market, err = e.LoadArgsMarket(symbol, args); err != nil {
			return nil, err
		}
	} else if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	end := utils.GetMapVal(args, banexg.ParamUntil, int64(0))
	var res []*banexg.Income
	if inType == "" || inType == IncomeFunding {
		rows, err := pages[fundingPaid](e, banexg.ApiFetchIncomeHistory, MethodGetFundingPaid, banexg.AccParams(args), 0,
			func(r *fundingPaid) bool { return r.CreatedAt < since })
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			sym := e.SymbolByID(r.Symbol, "")
			if market != nil && sym != market.Symbol || end > 0 && r.CreatedAt > end {
				continue
			}
			res = append(res, &banexg.Income{Symbol: sym, IncomeType: IncomeFunding, Income: float64(r.Payout), Asset: usdc,
				Time: r.CreatedAt, TranID: itoa(r.HistoryID)})
		}
	}
	if inType == "" || inType == IncomeRealizedPnl || inType == IncomeCommission {
		rows, _, err := e.fetchFills(banexg.ApiFetchIncomeHistory, symbol, since, limit, args)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			sym := e.SymbolByID(r.Symbol, "")
			if pnl := float64(r.Pnl); pnl != 0 && (inType == "" || inType == IncomeRealizedPnl) {
				res = append(res, &banexg.Income{Symbol: sym, IncomeType: IncomeRealizedPnl, Income: pnl, Asset: usdc, Time: r.CreatedAt,
					TradeID: itoa(r.HistoryID)})
			}
			if fee := float64(r.Fee); fee != 0 && (inType == "" || inType == IncomeCommission) {
				res = append(res, &banexg.Income{Symbol: sym, IncomeType: IncomeCommission, Income: -fee, Asset: usdc, Time: r.CreatedAt,
					TradeID: itoa(r.HistoryID)})
			}
		}
	}
	slices.SortStableFunc(res, func(a, b *banexg.Income) int { return int(a.Time - b.Time) })
	if limit > 0 && len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}
