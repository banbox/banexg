package webull

import (
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Webull) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot}
	}
	e.MapApiError = mapApiError
	return nil
}

func requestTo[T any](e *Webull, caller, method string, params map[string]interface{}) (*T, *errs.Error) {
	raw, err := e.RequestData(caller, method, params)
	if err != nil {
		return nil, err
	}
	var out T
	return &out, utils.UnmarshalTo(raw, &out)
}

// accountID resolves the Webull account_id of a call: params[ParamAccountID], else Credential.UID, else the first
// cash/margin account of GET /trading/accounts/list (cached per account name).
func (e *Webull) accountID(params map[string]interface{}) (string, *errs.Error) {
	if id := utils.GetMapVal(params, ParamAccountID, ""); id != "" {
		return id, nil
	}
	accName, creds, err := e.GetAccountCreds(e.GetAccName(params))
	if err != nil {
		return "", err
	}
	if creds.UID != "" {
		return creds.UID, nil
	}
	e.accLock.Lock()
	defer e.accLock.Unlock()
	if id := e.accIDs[accName]; id != "" {
		return id, nil
	}
	list, err := requestTo[[]AccountInfo](e, "accountID", MethodGetAccounts, map[string]interface{}{banexg.ParamAccount: accName})
	if err != nil {
		return "", err
	}
	if len(*list) == 0 {
		return "", errs.NewMsg(errs.CodeDataNotFound, "webull: no account bound to the app key")
	}
	id := (*list)[0].AccountID
	for _, a := range *list {
		if a.AccountType == "CASH" || a.AccountType == "MARGIN" {
			id = a.AccountID
			break
		}
	}
	e.accIDs[accName] = id
	return id, nil
}

// withAccount returns a copy of params with account_id set.
func (e *Webull) withAccount(params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	args := utils.SafeParams(params)
	id, err := e.accountID(args)
	if err != nil {
		return nil, err
	}
	args[ParamAccountID] = id
	return args, nil
}

// categories are the instrument lists LoadMarkets covers: the regions of banexg.OptExchanges (default by site) in
// the asset classes of banexg.OptAssets (default stock). CN has no ETF list.
func (e *Webull) categories() ([]string, *errs.Error) {
	var regions []string
	for _, mic := range utils.GetMapVal(e.Options, banexg.OptExchanges, []string(nil)) {
		info := banexg.MicOf(mic)
		if info == nil || !slices.Contains([]string{"US", "HK", "SH", "SZ"}, info.Suffix) {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "webull does not list exchange %q", mic)
		}
		regions = append(regions, marketCode("."+info.Suffix))
	}
	if len(regions) == 0 {
		if regions = defRegions[utils.GetMapVal(e.Options, banexg.OptSite, "")]; regions == nil {
			regions = defRegions[""]
		}
	}
	assets := utils.GetMapVal(e.Options, banexg.OptAssets, []string{banexg.AssetStock})
	var res []string
	for _, region := range regions {
		for _, asset := range assets {
			cat := map[string]string{banexg.AssetStock: "_STOCK", banexg.AssetETF: "_ETF"}[asset]
			if cat == "" {
				return nil, errs.NewMsg(errs.CodeParamInvalid, "webull lists stock and etf, not %q", asset)
			}
			if cat = region + cat; cat != "CN_ETF" && !slices.Contains(res, cat) {
				res = append(res, cat)
			}
		}
	}
	return res, nil
}

// categoryOfSymbol is the instrument list category of a standard symbol (for banexg.OptSymbols).
func categoryOfSymbol(symbol string) string {
	switch marketCode(symbol) {
	case "HK":
		return CatHKStock
	case "CN":
		return CatCNStock
	}
	return CatUSStock
}

func makeFetchMarkets(e *Webull) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if !slices.Contains(marketTypes, banexg.MarketSpot) {
			return result, nil
		}
		var jobs [][2]string // category, comma separated webull symbols ("" lists the whole category)
		if syms := utils.GetMapVal(e.Options, banexg.OptSymbols, []string(nil)); len(syms) > 0 {
			byCat := map[string][]string{}
			for _, s := range syms {
				cat := categoryOfSymbol(s)
				code := s[:strings.LastIndexByte(s, '.')]
				if cat == CatHKStock {
					code = utils.PadZero(code, 5)
				}
				byCat[cat] = append(byCat[cat], code)
			}
			for cat, codes := range byCat {
				for chunk := range slices.Chunk(codes, instrumentPage) {
					jobs = append(jobs, [2]string{cat, strings.Join(chunk, ",")})
				}
			}
		} else {
			cats, err := e.categories()
			if err != nil {
				return nil, err
			}
			for _, cat := range cats {
				jobs = append(jobs, [2]string{cat, ""})
			}
		}
		for _, job := range jobs {
			args := map[string]interface{}{"category": job[0]}
			if job[1] != "" {
				args["symbols"] = job[1]
			}
			for {
				page, err := requestTo[InstrumentPage](e, "FetchMarkets", MethodGetInstruments, utils.SafeParams(args))
				if err != nil {
					return nil, err
				}
				for _, row := range page.Data {
					ins, info, err := utils.DecodeItem[Instrument](row)
					if err != nil {
						return nil, err
					}
					m := parseInstrument(ins, info, job[0])
					result[m.Symbol] = m
				}
				if page.PaginationKey == "" || len(page.Data) == 0 {
					break
				}
				args["pagination_key"] = page.PaginationKey
			}
		}
		return result, nil
	}
}

// parseInstrument builds a stock market. Info["category"] is the category market data requests must send (US ETFs: US_ETF).
// Orders are in shares: lot_size is both the step and the minimum (HK board lots; fractional US orders go through
// params[banexg.ParamCost] or a market order below one share). Tradable means status OC; CO is liquidate-only.
func parseInstrument(ins *Instrument, info *banexg.Info, reqCat string) *banexg.Market {
	cat := reqCat
	if ins.Category != "" {
		cat = ins.Category
	}
	asset := banexg.AssetStock
	if ins.SubCategory == "ETF" || strings.HasSuffix(cat, "_ETF") {
		asset = banexg.AssetETF
		if cat == CatUSStock {
			cat = CatUSETF
		}
	}
	sym := stdSymbol(cat, ins.Symbol)
	code, mkt := sym[:strings.LastIndexByte(sym, '.')], sym[strings.LastIndexByte(sym, '.')+1:]
	cur := ins.Currency
	mic := micMap[ins.ExchangeCode]
	lot, tick := float64(ins.LotSize), 0.01
	if lot <= 0 {
		lot = 1
	}
	m := &banexg.Market{
		ID: ins.Symbol, Symbol: sym, Base: code, BaseID: ins.Symbol, Type: banexg.MarketSpot, Asset: asset,
		Spot: true, Active: ins.Status == "OC" || ins.Status == "", FeeSide: "quote",
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: lot},
			Market: banexg.LimitRange{},
		},
	}
	defMic := map[string]string{"HK": "XHKG", "SH": "XSHG", "SZ": "XSHE"}[mkt] // empty: US, the exchange is not guessed
	switch mkt {
	case "HK": // the tick depends on the price band, 0.001 is the finest one
		cur, tick = defStr(cur, "HKD"), 0.001
	case "SH", "SZ":
		cur = defStr(cur, "CNH")
	default: // below $1 the tick is 0.0001 (handled when ordering)
		cur = defStr(cur, "USD")
	}
	m.SetName(banexg.LangEn, ins.Name)
	m.Stock = &banexg.StockSpec{LotSize: lot, Fractional: ins.Fractionable}
	banexg.SetMic(m, defStr(defMic, "XNYS")) // zone and regular session of the market
	m.ExgReal = defStr(mic, defMic)
	if asset == banexg.AssetStock {
		m.Stock.Board = banexg.CNBoardOf(m.ExgReal, code)
	}
	m.Quote, m.QuoteID, m.Settle, m.SettleID = cur, cur, cur, cur
	m.Precision = &banexg.Precision{Price: tick, ModePrice: banexg.PrecModeTickSize, Amount: 1, ModeAmount: banexg.PrecModeTickSize} // shares; the board lot is Stock.LotSize
	merged := map[string]interface{}{}
	for k, v := range info.Map() {
		merged[k] = v
	}
	merged["category"] = cat
	m.Info = banexg.InfoOf(merged)
	return m
}

func defStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// PriceSymbolParts returns base, quote, settlement currency and contract ID of a symbol such as AAPL.US.
func (e *Webull) PriceSymbolParts(symbol string) ([4]string, *errs.Error) {
	if symbol == "" {
		return [4]string{}, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	m, err := e.GetMarket(symbol)
	if err != nil {
		return [4]string{}, err
	}
	return [4]string{m.Base, m.Quote, m.Settle, ""}, nil
}
