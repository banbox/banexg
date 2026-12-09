package zerodha

import (
	"encoding/json"
	"math"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchBalance reports the INR equity margin segment: Free is the net available margin, Used the debits (utilised
// margin) and Total their sum. The commodity segment shares the funds since the segments were merged; the raw
// response stays in Info.
func (e *Zerodha) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	data, err := e.RequestData("FetchBalance", MethodMargins, banexg.AccParams(params))
	if err != nil {
		return nil, err
	}
	var segs map[string]*marginSeg
	if err = utils.UnmarshalTo(data, &segs); err != nil {
		return nil, err
	}
	eq := segs["equity"]
	if eq == nil {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "margins response has no equity segment")
	}
	free, used := float64(eq.Net), float64(eq.Utilised.Debits)
	return &banexg.Balances{
		TimeStamp: e.MilliSeconds(),
		Free:      map[string]float64{inrCode: free},
		Used:      map[string]float64{inrCode: used},
		Total:     map[string]float64{inrCode: free + used},
		Assets:    map[string]*banexg.Asset{inrCode: {Code: inrCode, Free: free, Used: used, Total: free + used}},
		Info:      banexg.NewInfo(data),
	}, nil
}

// FetchAccountPositions returns the net positions of the day and F&O (signed quantity: negative is short). With
// params[ParamHoldings] = true it returns the demat holdings instead (settled plus T+1 quantity, always long).
func (e *Zerodha) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	args := utils.SafeParams(params)
	method := MethodPositions
	if utils.PopMapVal(args, ParamHoldings, false) {
		method = MethodHoldings
	}
	data, err := e.RequestData("FetchPositions", method, banexg.AccParams(args))
	if err != nil {
		return nil, err
	}
	if method == MethodPositions { // {"net": [...], "day": [...]}
		var parts struct {
			Net json.RawMessage `json:"net"`
		}
		if err = utils.UnmarshalTo(data, &parts); err != nil {
			return nil, err
		}
		data = parts.Net
	}
	rows, infos, err := utils.DecodeList[positionRow](data)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	now := e.MilliSeconds()
	res := make([]*banexg.Position, 0, len(rows))
	for i, r := range rows {
		qty, t1 := float64(r.Quantity), 0.0
		if method == MethodHoldings {
			t1 = float64(r.T1Quantity) // the T+1 quantity is not sellable yet
			qty += t1
		}
		if qty == 0 {
			continue
		}
		m := e.marketByKey(r.Exchange, r.TradingSymbol)
		lot := lotOf(m)
		pos := &banexg.Position{
			Symbol: e.symbolOf(r.Exchange, r.TradingSymbol), TimeStamp: now, Side: banexg.PosSideLong,
			Contracts: math.Abs(qty) / lot, ContractSize: lot, EntryPrice: float64(r.AveragePrice), MarkPrice: float64(r.LastPrice),
			Notional: math.Abs(qty) * float64(r.LastPrice), UnrealizedPnl: float64(r.Pnl) - float64(r.Realised),
			MarginMode: banexg.MarginCross, Frozen: t1 / lot, Info: infos[i],
		}
		if qty < 0 {
			pos.Side = banexg.PosSideShort
		}
		if cost := math.Abs(qty) * float64(r.AveragePrice); cost > 0 {
			pos.Percentage = pos.UnrealizedPnl / cost * 100
		}
		if _, ok := set[pos.Symbol]; len(set) == 0 || ok {
			res = append(res, pos)
		}
	}
	return res, nil
}

func (e *Zerodha) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchAccountPositions(symbols, params)
}
