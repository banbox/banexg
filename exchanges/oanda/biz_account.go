package oanda

import (
	"encoding/json"
	"math"
	"net/url"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var _ banexg.MyTradesFetcher = (*Oanda)(nil)

// accSummary returns the account summary, cached per credential account (currency and hedging mode never
// change); refresh forces a request.
func (e *Oanda) accSummary(params map[string]interface{}, refresh bool) (*AccountSummary, *banexg.Info, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return nil, nil, err
	}
	acc.LockData.Lock()
	cached, _ := acc.Data[dataAccInfo].(*AccountSummary)
	acc.LockData.Unlock()
	if cached != nil && !refresh {
		return cached, nil, nil
	}
	var rsp struct {
		Account json.RawMessage `json:"account"`
	}
	args := utils.SafeParams(params)
	args[banexg.ParamAccount] = acc.Name
	if err = e.get("FetchBalance", MethodSummary, args, &rsp); err != nil {
		return nil, nil, err
	}
	var sum AccountSummary
	if err = utils.UnmarshalTo(rsp.Account, &sum); err != nil {
		return nil, nil, err
	}
	info := banexg.NewInfo(rsp.Account)
	acc.LockData.Lock()
	acc.Data[dataAccInfo] = &sum
	acc.LockData.Unlock()
	return &sum, info, nil
}

// FetchBalance maps the account summary to one asset in the account currency: Total is the NAV (balance
// plus unrealized PnL), Used the margin in use, Free the margin available.
func (e *Oanda) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	sum, info, err := e.accSummary(params, true)
	if err != nil {
		return nil, err
	}
	ccy := e.SafeCurrencyCode(sum.Currency)
	asset := &banexg.Asset{Code: ccy, Free: float64(sum.MarginAvailable), Used: float64(sum.MarginUsed),
		Total: float64(sum.NAV), UPol: float64(sum.UnrealizedPL),
		Equity: float64(sum.NAV), Margin: float64(sum.MarginUsed), MarginFree: float64(sum.MarginAvailable)}
	return &banexg.Balances{
		TimeStamp: e.MilliSeconds(),
		Free:      map[string]float64{ccy: asset.Free},
		Used:      map[string]float64{ccy: asset.Used},
		Total:     map[string]float64{ccy: asset.Total},
		Assets:    map[string]*banexg.Asset{ccy: asset},
		Info:      info,
	}, nil
}

func (e *Oanda) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

// FetchPositions returns one Position per non-empty side of each open instrument position. A netting
// account has at most one side per instrument; a hedging account (Position.Hedged) may have both.
func (e *Oanda) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	sum, _, err := e.accSummary(params, false)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Positions []json.RawMessage `json:"positions"`
	}
	if err = e.get("FetchPositions", MethodOpenPositions, params, &rsp); err != nil {
		return nil, err
	}
	items, infos, err := utils.DecodeRows[PositionRaw](rsp.Positions)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, p := range items {
		symbol := e.symbolOf(p.Instrument)
		if _, ok := set[symbol]; set != nil && !ok {
			continue
		}
		lvg := 0
		if m, ok := e.GetMarketBy(symbol); ok {
			lvg = int(m.Limits.Leverage.Max)
		}
		total := math.Abs(float64(p.Long.Units)) + math.Abs(float64(p.Short.Units))
		for _, side := range []struct {
			name string
			ps   *PositionSide
		}{{banexg.PosSideLong, &p.Long}, {banexg.PosSideShort, &p.Short}} {
			units := math.Abs(float64(side.ps.Units))
			if units == 0 {
				continue
			}
			res = append(res, &banexg.Position{
				Symbol:        symbol,
				Side:          side.name,
				Hedged:        sum.HedgingEnabled,
				MarginMode:    banexg.MarginCross,
				Contracts:     units,
				ContractSize:  1,
				EntryPrice:    float64(side.ps.AveragePrice),
				UnrealizedPnl: float64(side.ps.UnrealizedPL),
				InitialMargin: float64(p.MarginUsed) * units / total, // OANDA reports margin per instrument
				Leverage:      lvg,
				Info:          infos[i],
			})
		}
	}
	return res, nil
}

var allTxTypes = []string{"ORDER_FILL", "DAILY_FINANCING", "TRANSFER_FUNDS"}

// fetchTxs lists transactions of the given types in [since, until] (unix ms, 0 = unbounded) as ascending
// rows. OANDA answers a time query with page urls of id ranges, which are then read one by one. Without
// since the newest `limit` rows are returned (default 100); with since the oldest ones.
func (e *Oanda) fetchTxs(caller string, types []string, since, until int64, limit int, params map[string]interface{}) ([]*Tx, []*banexg.Info, *errs.Error) {
	args := utils.SafeParams(params)
	args["type"] = strings.Join(types, ",")
	args["pageSize"] = 1000
	if since > 0 {
		args["from"] = fmtTime(since)
	}
	if until > 0 {
		args["to"] = fmtTime(until)
	}
	var list struct {
		Pages []string `json:"pages"`
	}
	if err := e.get(caller, MethodTransactions, args, &list); err != nil {
		return nil, nil, err
	}
	latest := since <= 0
	if latest {
		slices.Reverse(list.Pages)
		if limit <= 0 {
			limit = 100
		}
	}
	var txs []*Tx
	var infos []*banexg.Info
	for _, page := range list.Pages {
		u, err := url.Parse(page)
		if err != nil {
			return nil, nil, errs.New(errs.CodeInvalidResponse, err)
		}
		q := u.Query()
		pageArgs := map[string]interface{}{"from": q.Get("from"), "to": q.Get("to"), "type": q.Get("type")}
		if v, ok := params[banexg.ParamAccount]; ok {
			pageArgs[banexg.ParamAccount] = v
		}
		var rsp struct {
			Transactions []json.RawMessage `json:"transactions"`
		}
		if err_ := e.get(caller, MethodTxIdRange, pageArgs, &rsp); err_ != nil {
			return nil, nil, err_
		}
		rows, rawInfos, err_ := utils.DecodeRows[Tx](rsp.Transactions)
		if err_ != nil {
			return nil, nil, err_
		}
		if latest {
			slices.Reverse(rows)
			slices.Reverse(rawInfos)
		}
		txs, infos = append(txs, rows...), append(infos, rawInfos...)
		if limit > 0 && len(txs) >= limit {
			break
		}
	}
	if latest {
		slices.Reverse(txs)
		slices.Reverse(infos)
	}
	if limit > 0 && len(txs) > limit {
		if latest {
			txs, infos = txs[len(txs)-limit:], infos[len(infos)-limit:]
		} else {
			txs, infos = txs[:limit], infos[:limit]
		}
	}
	return txs, infos, nil
}

// incomes splits a transaction into income rows: pnl, commission, financing (daily or on close) and transfer.
func incomes(t *Tx, symbol, ccy string) []*banexg.Income {
	var res []*banexg.Income
	add := func(typ string, v utils.Num, info string) {
		if v != 0 {
			res = append(res, &banexg.Income{Symbol: symbol, IncomeType: typ, Income: float64(v), Asset: ccy,
				Info: info, Time: int64(t.Time), TranID: t.ID, TradeID: t.OrderID})
		}
	}
	switch t.Type {
	case "ORDER_FILL":
		add("pnl", t.PL, t.Reason)
		add("commission", -t.Commission, t.Reason) // commission is reported as a positive charge
		add("financing", t.Financing, t.Reason)
	case "FINANCING": // one position of a DAILY_FINANCING transaction
		add("financing", t.Financing, "daily financing")
	case "TRANSFER_FUNDS":
		add("transfer", t.Amount, t.FundingReason)
	}
	return res
}

// optMarket resolves an optional symbol (nil market when empty).
func (e *Oanda) optMarket(symbol string) (*banexg.Market, *errs.Error) {
	if symbol == "" {
		return nil, nil
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	return e.GetMarket(symbol)
}

// txRange pops the until param and returns the scan cap for fetchTxs: the newest `limit` rows are scanned
// when there is no since, otherwise everything from since.
func txRange(args map[string]interface{}, since int64, limit int) (until int64, scan int) {
	until = utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if since <= 0 {
		scan = limit
	}
	return
}

// FetchIncomeHistory lists realized pnl, commission, financing (swap) and transfers of the account.
// inType is one of pnl, commission, financing, transfer (empty for all); symbol is optional.
func (e *Oanda) FetchIncomeHistory(inType string, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Income, *errs.Error) {
	args := utils.SafeParams(params)
	until, scan := txRange(args, since, limit)
	sum, _, err := e.accSummary(args, false)
	if err != nil {
		return nil, err
	}
	market, err := e.optMarket(symbol)
	if err != nil {
		return nil, err
	}
	txs, _, err := e.fetchTxs(banexg.ApiFetchIncomeHistory, allTxTypes, since, until, scan, args)
	if err != nil {
		return nil, err
	}
	var res []*banexg.Income
	for _, t := range txs {
		var rows []*banexg.Income
		if t.Type == "DAILY_FINANCING" {
			for _, pf := range t.PositionFinancing {
				rows = append(rows, incomes(&Tx{ID: t.ID, Time: t.Time, Type: "FINANCING", Financing: pf.Financing},
					e.symbolOf(pf.Instrument), sum.Currency)...)
			}
		} else {
			sym := ""
			if t.Instrument != "" {
				sym = e.symbolOf(t.Instrument)
			}
			rows = incomes(t, sym, sum.Currency)
		}
		for _, r := range rows {
			if (inType == "" || r.IncomeType == inType) && (market == nil || r.Symbol == market.Symbol) {
				res = append(res, r)
			}
		}
	}
	return utils.Clip(res, since <= 0, limit), nil
}

// fillType maps an ORDER_FILL reason (MARKET_ORDER_TRADE_CLOSE, LIMIT_ORDER, TAKE_PROFIT_ORDER ...) to an order type.
func fillType(reason string) string {
	if strings.HasPrefix(reason, "MARKET_ORDER") {
		return banexg.OdTypeMarket
	}
	return odTypeOut[strings.TrimSuffix(reason, "_ORDER")]
}

// fillToMyTrade converts an ORDER_FILL transaction; sum (nil when unknown) gives the account currency of the
// commission and the position mode: a netting account reports PosSideBoth, a hedging one long/short.
func (e *Oanda) fillToMyTrade(t *Tx, sum *AccountSummary, info *banexg.Info) *banexg.MyTrade {
	ccy := ""
	if sum != nil {
		ccy = sum.Currency
	}
	side, posSide := banexg.OdSideBuy, banexg.PosSideLong
	if t.Units < 0 {
		side, posSide = banexg.OdSideSell, banexg.PosSideShort
	}
	reduce := t.TradeOpened == nil
	if reduce { // a closing fill acts on the opposite side
		posSide = map[string]string{banexg.PosSideLong: banexg.PosSideShort, banexg.PosSideShort: banexg.PosSideLong}[posSide]
	}
	if sum == nil || !sum.HedgingEnabled {
		posSide = banexg.PosSideBoth
	}
	amount, price := math.Abs(float64(t.Units)), t.fillPrice()
	return &banexg.MyTrade{
		Trade: banexg.Trade{
			ID:        t.ID,
			Symbol:    e.symbolOf(t.Instrument),
			Side:      side,
			Type:      fillType(t.Reason),
			Amount:    amount,
			Price:     price,
			Cost:      amount * price,
			Order:     t.OrderID,
			Timestamp: int64(t.Time),
			Fee:       &banexg.Fee{Currency: ccy, Cost: float64(t.Commission)},
			Info:      info,
		},
		Filled:     amount,
		ClientID:   t.ClientOrderID,
		Average:    price,
		State:      banexg.OdStatusFilled,
		PosSide:    posSide,
		ReduceOnly: reduce,
		Info:       info,
	}
}

// FetchMyTrades lists the account fills (ORDER_FILL transactions), ascending by time. symbol may be empty.
func (e *Oanda) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	until, scan := txRange(args, since, limit)
	sum, _, err := e.accSummary(args, false)
	if err != nil {
		return nil, err
	}
	market, err := e.optMarket(symbol)
	if err != nil {
		return nil, err
	}
	txs, infos, err := e.fetchTxs(banexg.ApiFetchMyTrades, []string{"ORDER_FILL"}, since, until, scan, args)
	if err != nil {
		return nil, err
	}
	var res []*banexg.MyTrade
	for i, t := range txs {
		if market == nil || t.Instrument == market.ID {
			res = append(res, e.fillToMyTrade(t, sum, infos[i]))
		}
	}
	return utils.Clip(res, since <= 0, limit), nil
}
