package kraken

import (
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	fillsPageSize = 100 // the fills endpoint returns the 100 fills before lastFillTime
	maxFillPages  = 100 // bounds the rows read for one call to 10000
)

// isoOf formats unix milliseconds the way the futures API takes and returns timestamps.
func isoOf(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
}

// FetchMyTrades returns futures fills ascending by time. The endpoint cannot filter: it lists all contracts newest
// first, 100 per call, before lastFillTime (ParamUntil, exclusive), so pages are walked back until since (inclusive)
// or, without since, until `limit` fills of the symbol are read (at most 10000 rows). With since the oldest `limit`
// fills of the range are returned, without it the newest. Fills of one millisecond that straddle a page boundary
// may be missed (the paging is strictly before). The endpoint reports no fee, so Fee is nil; Filled is the
// cumulative size of the order among the read fills.
func (e *Kraken) FetchMyTrades(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.MyTrade, *errs.Error) {
	args, marketType, market, err := e.orderQuery(symbol, params)
	if err != nil {
		return nil, err
	}
	if marketType != banexg.MarketLinear {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "kraken FetchMyTrades supports linear (futures) only, got: %s", marketType)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	seen := map[string]bool{}
	var res []*banexg.MyTrade
	for page := 0; page < maxFillPages; page++ {
		req := maps.Clone(args)
		if until > 0 {
			req["lastFillTime"] = isoOf(until)
		}
		rsp, err := requestTo[struct {
			Fills []json.RawMessage `json:"fills"`
		}](e, banexg.ApiFetchMyTrades, MethodFutFills, req)
		if err != nil {
			return nil, err
		}
		fills, infos, err := utils.DecodeRows[FutFill](rsp.Fills)
		if err != nil {
			return nil, err
		}
		oldest, reached := int64(0), false
		for i, f := range fills {
			t := e.parseFill(f, infos[i])
			if oldest == 0 || t.Timestamp < oldest {
				oldest = t.Timestamp
			}
			if since > 0 && t.Timestamp < since {
				reached = true
			} else if !seen[t.ID] && (market == nil || t.Symbol == market.Symbol) {
				seen[t.ID] = true
				res = append(res, t)
			}
		}
		if len(fills) < fillsPageSize || reached || oldest == 0 || until > 0 && oldest >= until ||
			since <= 0 && limit > 0 && len(res) >= limit {
			break
		}
		until = oldest
	}
	slices.SortStableFunc(res, func(a, b *banexg.MyTrade) int { return int(a.Timestamp - b.Timestamp) })
	cums := map[string]float64{}
	for _, t := range res {
		cums[t.Order] += t.Amount
		t.Filled = cums[t.Order]
	}
	if limit > 0 && len(res) > limit {
		if since > 0 {
			return res[:limit], nil
		}
		return res[len(res)-limit:], nil
	}
	return res, nil
}

// parseFill converts a REST fill or a WebSocket fills item (see FutFill) into a MyTrade; Filled and State are left
// to the caller. The amount is in base units (flexible futures have a contract size of 1). A negative WebSocket
// fee_paid is a maker rebate, which is also how banexg expresses it.
func (e *Kraken) parseFill(f *FutFill, info *banexg.Info) *banexg.MyTrade {
	id, side := f.Symbol, f.Side
	if id == "" {
		id = f.Instrument
	}
	if f.Instrument != "" { // WebSocket
		side = banexg.OdSideSell
		if f.Buy {
			side = banexg.OdSideBuy
		}
	}
	ts := f.Time
	if ts == 0 {
		ts = utils.ParseTimeMs(f.FillTime)
	}
	amount, price := float64(max(f.Size, f.Qty)), float64(f.Price)
	m := e.marketByID(id, banexg.MarketLinear)
	symbol := id
	if m != nil {
		symbol = m.Symbol
	}
	fillType, cid := f.FillType, f.CliOrdId
	if fillType == "" {
		fillType = f.FillTypeWs
	}
	if cid == "" {
		cid = f.CliOrdIdWs
	}
	maker := fillType == "maker"
	var fee *banexg.Fee
	if f.FeeCurrency != "" {
		fee = &banexg.Fee{Currency: codeOf(f.FeeCurrency), Cost: float64(f.FeePaid), IsMaker: maker}
	}
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: f.FillId, Symbol: symbol, Side: side, Type: f.OrderType, Amount: amount, Price: price,
			Cost: banexg.FillCost(m, amount, price), Order: f.OrderId, Timestamp: ts, Maker: maker, Fee: fee, Info: info},
		ClientID: cid,
		Average:  price,
		PosSide:  banexg.PosSideBoth,
		Info:     info,
	}
}
