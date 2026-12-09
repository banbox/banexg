package ctrader

import (
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// reconcile returns the open positions and pending orders (ProtoOAReconcileReq) with their raw maps.
func (s *sess) reconcile() ([]*Position, []*banexg.Info, []*Order, []*banexg.Info, *errs.Error) {
	var rsp struct {
		Position []json.RawMessage `json:"position"`
		Order    []json.RawMessage `json:"order"`
	}
	if err := s.call(ptReconcileReq, nil, &rsp); err != nil {
		return nil, nil, nil, nil, err
	}
	pos, pinfo, err := utils.DecodeRows[Position](rsp.Position)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	ods, oinfo, err := utils.DecodeRows[Order](rsp.Order)
	return pos, pinfo, ods, oinfo, err
}

// unrealized returns the net unrealized pnl of open positions by position id (account currency).
func (s *sess) unrealized(info *accInfo) (map[int64]float64, *errs.Error) {
	var rsp struct {
		Rows []struct {
			PositionID int64 `json:"positionId"`
			Net        int64 `json:"netUnrealizedPnL"`
		} `json:"positionUnrealizedPnL"`
		MoneyDigits int `json:"moneyDigits"`
	}
	if err := s.call(ptPnLReq, nil, &rsp); err != nil {
		return nil, err
	}
	digits := info.moneyDigits
	if rsp.MoneyDigits > 0 {
		digits = rsp.MoneyDigits
	}
	res := make(map[int64]float64, len(rsp.Rows))
	for _, r := range rsp.Rows {
		res[r.PositionID] = money(r.Net, digits)
	}
	return res, nil
}

// FetchBalance maps the account to one asset in the deposit currency: Total is the equity (balance plus net
// unrealized pnl), Used the margin of open positions, Free the rest. Bonuses are not included.
func (e *CTrader) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	s, err := e.sessOf(params)
	if err != nil {
		return nil, err
	}
	info, tr, err := s.accountInfo()
	if err != nil {
		return nil, err
	}
	pos, _, _, _, err := s.reconcile()
	if err != nil {
		return nil, err
	}
	var used float64
	for _, p := range pos {
		used += money(p.UsedMargin, max(p.MoneyDigits, info.moneyDigits))
	}
	var upl float64
	pnl, err := s.unrealized(info)
	if err != nil { // equity then excludes open pnl
		log.Warn("ctrader unrealized pnl unavailable", zap.String("err", err.Short()))
	}
	for _, v := range pnl {
		upl += v
	}
	bal := money(tr.Balance, info.moneyDigits)
	ccy := e.SafeCurrencyCode(info.ccy)
	asset := &banexg.Asset{Code: ccy, Total: bal + upl, Used: used, Free: bal + upl - used, UPol: upl}
	asset.Equity, asset.Margin, asset.MarginFree = asset.Total, asset.Used, asset.Free
	return &banexg.Balances{
		TimeStamp: e.MilliSeconds(),
		Free:      map[string]float64{ccy: asset.Free},
		Used:      map[string]float64{ccy: asset.Used},
		Total:     map[string]float64{ccy: asset.Total},
		Assets:    map[string]*banexg.Asset{ccy: asset},
		Info:      banexg.InfoOf(map[string]interface{}{"balance": bal, "unrealizedPnl": upl, "hedged": info.hedged}),
	}, nil
}

func (e *CTrader) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

// FetchPositions returns one Position per open cTrader position. Hedged accounts may hold several positions
// (both sides) of a symbol, each with its own id (Position.ID); netted accounts hold one per symbol.
func (e *CTrader) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	s, err := e.sessOf(params)
	if err != nil {
		return nil, err
	}
	info, _, err := s.accountInfo()
	if err != nil {
		return nil, err
	}
	pos, infos, _, _, err := s.reconcile()
	if err != nil {
		return nil, err
	}
	pnl, err := s.unrealized(info)
	if err != nil {
		log.Warn("ctrader unrealized pnl unavailable", zap.String("err", err.Short()))
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, p := range pos {
		bp := e.parsePosition(p, info, pnl[p.PositionID], infos[i])
		if _, ok := set[bp.Symbol]; set != nil && !ok {
			continue
		}
		res = append(res, bp)
	}
	return res, nil
}

func (e *CTrader) parsePosition(p *Position, info *accInfo, upl float64, raw *banexg.Info) *banexg.Position {
	side := banexg.PosSideLong
	if int(p.TradeData.TradeSide) == sideSell {
		side = banexg.PosSideShort
	}
	digits := max(p.MoneyDigits, info.moneyDigits)
	return &banexg.Position{
		ID:              itoa(p.PositionID),
		Symbol:          e.symbolOf(p.TradeData.SymbolID),
		TimeStamp:       max(p.UtcLastUpdate, p.TradeData.OpenTimestamp),
		OpenTime:        p.TradeData.OpenTimestamp,
		StopLossPrice:   p.StopLoss,
		TakeProfitPrice: p.TakeProfit,
		Hedged:          info.hedged,
		Side:            side,
		Contracts:       vol(p.TradeData.Volume),
		ContractSize:    1,
		EntryPrice:      p.Price,
		UnrealizedPnl:   upl,
		InitialMargin:   money(p.UsedMargin, digits),
		Leverage:        int(info.leverage),
		MarginMode:      banexg.MarginCross,
		Info:            raw,
	}
}

// dealToMyTrade converts a deal; order is the order the deal belongs to when known (execution events).
func (e *CTrader) dealToMyTrade(d *Deal, o *Order, info *accInfo, raw *banexg.Info) *banexg.MyTrade {
	side, posSide := banexg.OdSideBuy, banexg.PosSideLong
	if int(d.TradeSide) == sideSell {
		side, posSide = banexg.OdSideSell, banexg.PosSideShort
	}
	closing := d.ClosePosition != nil
	if closing { // a closing deal acts on the opposite side
		posSide = map[string]string{banexg.PosSideLong: banexg.PosSideShort, banexg.PosSideShort: banexg.PosSideLong}[posSide]
	}
	if info == nil || !info.hedged { // a netting account has one net position per symbol
		posSide = banexg.PosSideBoth
	}
	amount := vol(d.FilledVolume)
	if d.FilledVolume == 0 {
		amount = vol(d.Volume)
	}
	state, typ, cid, filled, avg := banexg.OdStatusFilled, "", "", amount, d.ExecutionPrice
	if int(d.DealStatus) != 2 {
		state = banexg.OdStatusPartFilled
	}
	if o != nil {
		typ, cid = odTypeOut[int(o.OrderType)], o.ClientOrderID
		if o.ExecutedVolume > 0 {
			filled = vol(o.ExecutedVolume)
		}
		if o.ExecutionPrice > 0 {
			avg = o.ExecutionPrice
		}
	}
	digits := max(d.MoneyDigits, 2)
	if info != nil {
		digits = max(d.MoneyDigits, info.moneyDigits)
	}
	fee := &banexg.Fee{Cost: math.Abs(money(d.Commission, digits))}
	if info != nil {
		fee.Currency = info.ccy
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: itoa(d.DealID), Symbol: e.symbolOf(d.SymbolID), Side: side, Type: typ, Amount: amount,
			Price: d.ExecutionPrice, Cost: amount * d.ExecutionPrice, Order: itoa(d.OrderID),
			Timestamp: d.ExecutionTimestamp, Fee: fee, Info: raw},
		Filled: filled, ClientID: cid, Average: avg, State: state, PosSide: posSide, ReduceOnly: closing, Info: raw,
	}
}

// FetchMyTrades lists the account deals ascending by time; symbol may be empty. Without since the newest `limit`
// deals of the last 7 days are returned (default 100). Deals are read in windows of params[until].
func (e *CTrader) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	args := utils.SafeParams(params)
	var market *banexg.Market
	if symbol != "" {
		var err *errs.Error
		if market, err = e.GetMarket(symbol); err != nil {
			return nil, err
		}
	}
	s, err := e.sessOf(args)
	if err != nil {
		return nil, err
	}
	info, _, err := s.accountInfo()
	if err != nil {
		return nil, err
	}
	to := int64(utils.PopMapVal(args, banexg.ParamUntil, 0.0))
	if to <= 0 {
		to = e.MilliSeconds()
	}
	from, want := since, limit
	if since <= 0 {
		from = to - 7*24*int64(time.Hour/time.Millisecond)
		want = max(limit, 100)
	}
	var deals []*Deal
	var raws []*banexg.Info
	seen := map[int64]bool{}
	for range 50 {
		body := map[string]interface{}{"fromTimestamp": from, "toTimestamp": to, "maxRows": 1000}
		var rsp struct {
			Deal    []json.RawMessage `json:"deal"`
			HasMore bool              `json:"hasMore"`
		}
		if err = s.call(ptDealListReq, body, &rsp); err != nil {
			return nil, err
		}
		items, infos, err := utils.DecodeRows[Deal](rsp.Deal)
		if err != nil {
			return nil, err
		}
		lo, hi := int64(math.MaxInt64), int64(0)
		for i, d := range items {
			lo, hi = min(lo, d.ExecutionTimestamp), max(hi, d.ExecutionTimestamp)
			if !seen[d.DealID] {
				seen[d.DealID] = true
				deals, raws = append(deals, d), append(raws, infos[i])
			}
		}
		if !rsp.HasMore || len(items) == 0 {
			break
		}
		if items[0].ExecutionTimestamp > items[len(items)-1].ExecutionTimestamp { // newest first: page backwards
			if since <= 0 && len(deals) >= want {
				break
			}
			to = lo - 1
		} else {
			from = hi // oldest first; deals on the boundary are deduplicated by id
		}
	}
	idx := make([]int, len(deals))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(a, b int) int { return int(deals[a].ExecutionTimestamp - deals[b].ExecutionTimestamp) })
	var res []*banexg.MyTrade
	for _, i := range idx {
		if market == nil || deals[i].SymbolID == marketID(market) {
			res = append(res, e.dealToMyTrade(deals[i], nil, info, raws[i]))
		}
	}
	return utils.Clip(res, since <= 0, want), nil
}
