package kis

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// fetchHoldings pages the balance API and returns the stocks held (with their raw rows) and the account summary.
func (e *Kis) fetchHoldings(caller string, params map[string]interface{}) ([]*holding, []*banexg.Info, *accountSum, *banexg.Info, *errs.Error) {
	var items []*holding
	var infos []*banexg.Info
	var sum *accountSum
	var sumInfo *banexg.Info
	next := map[string]interface{}{"CTX_AREA_FK100": "", "CTX_AREA_NK100": "", paramTrCont: ""}
	for {
		args, err := e.acctParams(params, "AFHR_FLPR_YN", "N", "OFL_YN", "", "INQR_DVSN", "02", "UNPR_DVSN", "01",
			"FUND_STTL_ICLD_YN", "N", "FNCG_AMT_AUTO_RDPT_YN", "N", "PRCS_DVSN", "00")
		if err != nil {
			return nil, nil, nil, nil, err
		}
		for k, v := range next {
			args[k] = v
		}
		rsp, hdr, err := e.call(caller, MethodBalance, trBalance, args)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		page, pageInfos, err := utils.DecodeList[holding](rsp.Output1)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		for i, h := range page {
			if float64(h.Qty) > 0 { // a position closed today stays listed with quantity 0
				items, infos = append(items, h), append(infos, pageInfos[i])
			}
		}
		if sum == nil {
			var rows []json.RawMessage
			if err = utils.UnmarshalTo(rsp.Output2, &rows); err == nil && len(rows) > 0 {
				sum, sumInfo, err = utils.DecodeItem[accountSum](rows[0])
			}
			if err != nil {
				return nil, nil, nil, nil, err
			}
		}
		if !morePages(hdr) {
			break
		}
		next = map[string]interface{}{"CTX_AREA_FK100": rsp.CtxFK100, "CTX_AREA_NK100": rsp.CtxNK100, paramTrCont: "N"}
	}
	if sum == nil {
		sum = &accountSum{}
	}
	return items, infos, sum, sumInfo, nil
}

// FetchBalance reports the KRW account: Total is the total evaluation (securities plus the D+2 deposit), Free is the D+2
// deposit and Used the securities value. The deposit now, the D+1 deposit and the like stay in Info.
func (e *Kis) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	_, _, sum, info, err := e.fetchHoldings("FetchBalance", params)
	if err != nil {
		return nil, err
	}
	total, free := float64(sum.TotalAmt), float64(sum.CashD2)
	return (&banexg.Balances{
		TimeStamp: e.MilliSeconds(),
		Assets:    map[string]*banexg.Asset{krwCode: {Code: krwCode, Free: free, Used: total - free, Total: total}},
		Info:      info,
	}).Init(), nil
}

func (e *Kis) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	items, infos, _, _, err := e.fetchHoldings("FetchPositions", params)
	if err != nil {
		return nil, err
	}
	set := banexg.BuildSymbolSet(symbols)
	res := make([]*banexg.Position, 0, len(items))
	for i, h := range items {
		pos := &banexg.Position{
			Symbol: e.SymbolByID(h.Code, ""), TimeStamp: e.MilliSeconds(), Side: banexg.PosSideLong, Contracts: float64(h.Qty),
			ContractSize: 1, EntryPrice: float64(h.AvgPrice), MarkPrice: float64(h.Price), Notional: float64(h.EvluAmt),
			Frozen: max(float64(h.Qty)-float64(h.Orderable), 0), UnrealizedPnl: float64(h.PnlAmt), Percentage: float64(h.PnlRate), MarginMode: banexg.MarginCross, Info: infos[i],
		}
		if _, ok := set[pos.Symbol]; len(set) == 0 || ok {
			res = append(res, pos)
		}
	}
	return res, nil
}

func (e *Kis) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchAccountPositions(symbols, params)
}
