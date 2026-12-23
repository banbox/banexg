package bitget

import (
	"slices"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Bitget) FetchBalance(params map[string]interface{}) (*banexg.Balances, *errs.Error) {
	args := utils.SafeParams(params)
	if ccy := utils.PopMapVal(args, banexg.ParamCurrency, ""); ccy != "" {
		args["coin"] = ccy
		args["marginCoin"] = ccy
	}
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, err
	}
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	if marketType == banexg.MarketSpot || marketType == banexg.MarketMargin {
		delete(args, "marginCoin")
		data, err := request[any](e, MethodSpotGetAssets, args)
		if err != nil {
			return nil, err
		}
		arr, raws, err := decodeItems[SpotAsset](data)
		if err != nil {
			return nil, err
		}
		res.Info = banexg.InfoOf(map[string]interface{}{"data": infoMaps(raws)})
		for _, item := range arr {
			code := e.SafeCurrencyCode(item.Coin)
			free, used := utils.StrToFloat(item.Available), utils.StrToFloat(item.Frozen)+utils.StrToFloat(item.Locked)
			res.Assets[code] = &banexg.Asset{Code: code, Free: free, Used: used, Total: free + used}
			res.TimeStamp = max(res.TimeStamp, parseInt(item.UTime))
		}
		return res.Init(), nil
	}
	delete(args, "coin")
	var all []*banexg.Info
	for _, pt := range e.argProductTypes(args, marketType) {
		query := utils.SafeParams(args)
		query["productType"] = pt
		data, err := request[any](e, MethodMixGetAccounts, query)
		if err != nil {
			return nil, err
		}
		arr, raws, err := decodeItems[MixAccount](data)
		if err != nil {
			return nil, err
		}
		all = append(all, raws...)
		for _, item := range arr {
			code := e.SafeCurrencyCode(item.MarginCoin)
			free, used := utils.StrToFloat(item.Available), utils.StrToFloat(item.Locked)
			total := utils.StrToFloat(item.AccountEquity)
			if total == 0 {
				total = free + used
			}
			res.Assets[code] = (&banexg.Asset{Code: code, Free: free, Used: used, Total: total, UPol: utils.StrToFloat(item.UnrealizedPL)}).UsedFromTotal()
		}
	}
	res.Info = banexg.InfoOf(map[string]interface{}{"data": infoMaps(all)})
	return res.Init(), nil
}

func (e *Bitget) FetchPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot || marketType == banexg.MarketMargin {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "FetchPositions only supports contract markets")
	}
	var productTypes []string
	if len(symbols) > 0 {
		seen := map[string]bool{}
		for _, sym := range symbols {
			market, err := e.GetMarket(sym)
			if err != nil {
				return nil, err
			}
			if pt := productTypeOf(market); !seen[pt] {
				seen[pt] = true
				productTypes = append(productTypes, pt)
			}
		}
	} else {
		productTypes = e.argProductTypes(args, marketType)
	}
	var result []*banexg.Position
	for _, pt := range productTypes {
		query := utils.SafeParams(args)
		query["productType"] = pt
		data, err := request[any](e, MethodMixGetAllPosition, query)
		if err != nil {
			return nil, err
		}
		arr, raws, err := decodeItems[Position](data)
		if err != nil {
			return nil, err
		}
		for i := range arr {
			if pos := e.parsePosition(&arr[i], raws[i], marketTypeOfProduct(pt), false); pos != nil {
				result = append(result, pos)
			}
		}
	}
	if len(symbols) == 0 {
		return result, nil
	}
	symbolSet := banexg.BuildSymbolSet(symbols)
	filtered := make([]*banexg.Position, 0, len(result))
	for _, pos := range result {
		if _, ok := symbolSet[pos.Symbol]; ok {
			filtered = append(filtered, pos)
		}
	}
	return filtered, nil
}

func (e *Bitget) FetchAccountPositions(symbols []string, params map[string]interface{}) ([]*banexg.Position, *errs.Error) {
	return e.FetchPositions(symbols, params)
}

func (e *Bitget) parsePosition(p *Position, info *banexg.Info, marketType string, keepEmpty bool) *banexg.Position {
	total := utils.StrToFloat(p.Total)
	if total == 0 && !keepEmpty {
		return nil
	}
	id := p.Symbol
	if id == "" {
		id = p.InstId
	}
	mode := banexg.MarginCross
	if p.MarginMode == "isolated" {
		mode = banexg.MarginIsolated
	}
	leverage, _ := strconv.Atoi(p.Leverage)
	ts := parseInt(p.UTime)
	if ts == 0 {
		ts = parseInt(p.CTime)
	}
	mark := utils.StrToFloat(p.MarkPrice)
	return &banexg.Position{
		ID: p.PosId, Symbol: e.symbolOf(id, marketType), TimeStamp: ts,
		Isolated: mode == banexg.MarginIsolated, Hedged: p.PosMode == "hedge_mode",
		Side: p.HoldSide, Contracts: total, ContractSize: 1, EntryPrice: utils.StrToFloat(p.OpenPriceAvg),
		MarkPrice: mark, Notional: total * mark, Leverage: leverage, Collateral: utils.StrToFloat(p.MarginSize),
		UnrealizedPnl: utils.StrToFloat(p.UnrealizedPL), LiquidationPrice: utils.StrToFloat(p.LiquidationPx),
		MarginMode: mode, MarginRatio: utils.StrToFloat(p.MarginRatio), MaintMarginPct: utils.StrToFloat(p.KeepMarginRate),
		Info: info,
	}
}

// FetchIncomeHistory returns the account bills. inType is the exchange businessType (e.g. contract_settle_fee).
func (e *Bitget) FetchIncomeHistory(inType, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Income, *errs.Error) {
	args := utils.SafeParams(params)
	if ccy := utils.PopMapVal(args, banexg.ParamCurrency, ""); ccy != "" {
		args["coin"] = ccy
	}
	var market *banexg.Market
	marketType, method := "", ""
	if symbol != "" {
		var err *errs.Error
		args, market, err = e.LoadArgsMarket(symbol, args)
		if err != nil {
			return nil, err
		}
		marketType = market.Type
	} else {
		var err *errs.Error
		if marketType, _, err = e.LoadArgsMarketType(args); err != nil {
			return nil, err
		}
	}
	if marketType == banexg.MarketSpot {
		method = MethodSpotGetAccountBill
		if inType != "" {
			args["businessType"] = inType
		}
	} else {
		method = MethodMixGetAccountBill
		pts := e.argProductTypes(args, marketType)
		if market != nil {
			pts = []string{productTypeOf(market)}
		}
		args["productType"] = pts[0]
		if inType != "" {
			args["businessType"] = inType
		}
	}
	if since > 0 {
		args["startTime"] = strconv.FormatInt(since, 10)
	}
	if until := utils.PopMapVal(args, banexg.ParamUntil, int64(0)); until > 0 {
		args["endTime"] = strconv.FormatInt(until, 10)
	}
	args["limit"] = "100"
	var result []*banexg.Income
	for {
		data, err := request[any](e, method, args)
		if err != nil {
			return nil, err
		}
		var rows any = data
		if m, ok := data.(map[string]interface{}); ok { // mix: {bills: [...], endId}
			rows = m["bills"]
		}
		arr, _, err := decodeItems[Bill](rows)
		if err != nil {
			return nil, err
		}
		for _, item := range arr {
			inc := e.parseBill(&item, marketType)
			if symbol == "" || inc.Symbol == symbol {
				result = append(result, inc)
			}
		}
		// bills come newest first: with since the whole range is needed to find its oldest rows
		if len(arr) < 100 || (since <= 0 && limit > 0 && len(result) >= limit) {
			break
		}
		args["idLessThan"] = arr[len(arr)-1].BillId
	}
	slices.Reverse(result)
	return banexg.PageIncomes(result, since, limit), nil
}

func (e *Bitget) parseBill(b *Bill, marketType string) *banexg.Income {
	typ := b.BusinessType
	if typ == "" {
		typ = b.GroupType
	}
	symbol := ""
	if b.Symbol != "" {
		symbol = e.symbolOf(b.Symbol, marketType)
	}
	return &banexg.Income{
		Symbol: symbol, IncomeType: typ, Income: utils.StrToFloat(b.Amount), Asset: e.SafeCurrencyCode(b.Coin),
		Time: parseInt(b.CTime), TranID: b.BillId,
	}
}
