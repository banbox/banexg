package deribit

import (
	"encoding/json"
	"math"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// parseSummary converts one currency summary: Total is the equity (balance plus unrealized pnl), Free the
// available funds and Used the part locked as margin.
func parseSummary(s *Summary) *banexg.Asset {
	total, free := float64(s.Equity), float64(s.AvailableFunds)
	return &banexg.Asset{Code: strings.ToUpper(s.Currency), Free: free, Used: math.Max(total-free, 0), Total: total,
		UPol: float64(s.SessionUpl)}
}

func (e *Deribit) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	delete(args, banexg.ParamMarket)
	raw, err := e.RequestData("FetchBalance", MethodGetSummaries, args)
	if err != nil {
		return nil, err
	}
	rsp, info, err := utils.DecodeItem[struct {
		Summaries []Summary `json:"summaries"`
	}](raw)
	if err != nil {
		return nil, err
	}
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}, Info: info}
	for i := range rsp.Summaries {
		if a := parseSummary(&rsp.Summaries[i]); a.Total != 0 || a.Free != 0 {
			res.Assets[a.Code] = a
		}
	}
	return res.Init(), nil
}

func (e *Deribit) parsePosition(p *PositionRsp, info *banexg.Info) *banexg.Position {
	market := e.MarketByID(p.InstrumentName, "")
	symbol := p.InstrumentName
	if market != nil {
		symbol = market.Symbol
	}
	size := math.Abs(float64(p.Size))
	side := banexg.PosSideLong
	if strings.EqualFold(p.Direction, "sell") || p.Size < 0 {
		side = banexg.PosSideShort
	}
	mark := float64(p.MarkPrice)
	notional := size * mark
	if market != nil && market.Inverse && !market.Option {
		notional = size // USD
	} else if market != nil && market.Option {
		notional = size * float64(p.IndexPrice)
	}
	return &banexg.Position{
		Symbol:           symbol,
		Side:             side,
		Contracts:        size,
		ContractSize:     1,
		EntryPrice:       float64(p.AveragePrice),
		MarkPrice:        mark,
		Notional:         notional,
		Leverage:         int(p.Leverage),
		InitialMargin:    float64(p.InitialMargin),
		MaintMargin:      float64(p.MaintenanceMargin),
		UnrealizedPnl:    float64(p.FloatingProfitLoss),
		LiquidationPrice: float64(p.EstimatedLiquidationPx),
		MarginMode:       banexg.MarginCross,
		TimeStamp:        e.MilliSeconds(), // positions carry no exchange time field
		Info:             info,
	}
}

func (e *Deribit) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchPositions", symbols, params)
}

func (e *Deribit) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.fetchPositions("FetchAccountPositions", symbols, params)
}

// fetchPositions lists open positions of all currencies; symbols filters, params market selects a market type.
func (e *Deribit) fetchPositions(caller string, symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _ := args[banexg.ParamMarket].(string)
	delete(args, banexg.ParamMarket)
	delete(args, banexg.ParamSettleCoins)
	args["currency"] = "any"
	items, infos, err := utils.ListOf[PositionRsp](e.RequestData(caller, MethodGetPositions, args))
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	var res []*banexg.Position
	for i, it := range items {
		if it.Size == 0 {
			continue
		}
		pos := e.parsePosition(it, infos[i])
		if m := e.MarketByID(it.InstrumentName, ""); marketType != "" && m != nil && m.Type != marketType {
			continue
		}
		if _, ok := set[pos.Symbol]; set == nil || ok {
			res = append(res, pos)
		}
	}
	return res, nil
}

// FetchMyTrades returns the fills of a symbol ascending (symbol required). With since the oldest limit
// fills of the range are returned, otherwise the newest limit. Deribit serves the last 24 h of trades
// unless historical data is requested; since older than that also reads the historical window.
func (e *Deribit) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	end := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if end <= 0 {
		end = e.MilliSeconds()
	}
	if limit <= 0 {
		limit = 100
	}
	args["instrument_name"] = market.ID
	args["sorting"], args["count"] = "desc", min(limit, histPage)
	if since > 0 {
		args["sorting"] = "asc"
	}
	windows := []bool{false}
	if since > 0 && e.MilliSeconds()-since > tradeRecentMs {
		windows = append(windows, true)
	}
	var rows []*TradeRsp
	var infos []*banexg.Info
	seen := map[string]bool{}
	for _, hist := range windows {
		start, stop := since, end
		for len(rows) < limit {
			req := utils.SafeParams(args)
			req["start_timestamp"], req["end_timestamp"] = start, stop
			if hist {
				req["historical"] = true
			}
			raw, err := e.RequestData(banexg.ApiFetchMyTrades, MethodGetUserTrades, req)
			if err != nil {
				return nil, err
			}
			rsp, _, err := utils.DecodeItem[struct {
				Trades  []json.RawMessage `json:"trades"`
				HasMore bool              `json:"has_more"`
			}](raw)
			if err != nil {
				return nil, err
			}
			items, itemInfos, err := utils.DecodeRows[TradeRsp](rsp.Trades)
			if err != nil {
				return nil, err
			}
			fresh := 0
			for i, it := range items {
				if !seen[it.TradeID] {
					seen[it.TradeID] = true
					rows, infos = append(rows, it), append(infos, itemInfos[i])
					fresh++
				}
			}
			if !rsp.HasMore || fresh == 0 || len(items) == 0 {
				break
			}
			if since > 0 { // asc: continue from the newest row read
				start = int64(items[len(items)-1].Timestamp)
			} else {
				stop = int64(items[len(items)-1].Timestamp)
			}
		}
	}
	res := make([]*banexg.MyTrade, 0, len(rows))
	for i, it := range rows {
		res = append(res, e.parseMyTrade(it, infos[i]))
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	if len(res) > limit {
		if since > 0 {
			res = res[:limit]
		} else {
			res = res[len(res)-limit:]
		}
	}
	return res, nil
}
