package tiger

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Tiger) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot}
	}
	e.MapApiError = mapApiError
	e.Unwrap = unwrap
	return nil
}

// markets lists the Tiger markets LoadMarkets covers: those of the MICs in banexg.OptExchanges.
func (e *Tiger) markets() ([]string, *errs.Error) {
	var res []string
	for _, mic := range utils.GetMapVal(e.Options, banexg.OptExchanges, []string(nil)) {
		mkt := marketOfMic(mic)
		if mkt == "" {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "tiger does not list exchange %q", mic)
		}
		if !slices.Contains(res, mkt) {
			res = append(res, mkt)
		}
	}
	if len(res) == 0 {
		res = []string{MktUS}
	}
	return res, nil
}

// makeFetchMarkets lists instruments. Without banexg.OptSymbols it lists all_symbol_names of banexg.OptExchanges: those entries
// carry no lot size, tick size or exchange (use banexg.OptSymbols to load full contract details for the symbols you trade).
func makeFetchMarkets(e *Tiger) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if !slices.Contains(marketTypes, banexg.MarketSpot) {
			return result, nil
		}
		if syms := utils.GetMapVal(e.Options, banexg.OptSymbols, []string(nil)); len(syms) > 0 {
			return result, e.loadContracts(syms, result)
		}
		mkts, err := e.markets()
		if err != nil {
			return nil, err
		}
		for _, mkt := range mkts {
			args, err := e.quoteParams(map[string]interface{}{"market": mkt})
			if err != nil {
				return nil, err
			}
			rows, err := requestTo[[]SymbolName](e, "FetchMarkets", MethodSymbolNames, args)
			if err != nil {
				return nil, err
			}
			for _, r := range *rows {
				if r.Symbol != "" {
					m := newMarket(mkt, r.Symbol, r.Name)
					m.SetName(e.nameLang(), r.Name)
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

// loadContracts loads full details of standard symbols through `contracts`.
func (e *Tiger) loadContracts(symbols []string, result banexg.MarketMap) *errs.Error {
	byMkt := map[string][]string{}
	for _, s := range symbols {
		i := strings.LastIndexByte(s, '.')
		if i <= 0 {
			return errs.NewMsg(errs.CodeParamInvalid, "invalid symbol %q, want CODE.MARKET", s)
		}
		mkt := marketOfSymbol(s)
		byMkt[mkt] = append(byMkt[mkt], tigerID(mkt, s[:i]))
	}
	for mkt, ids := range byMkt {
		for chunk := range slices.Chunk(ids, contractChunk) {
			args := map[string]interface{}{"symbols": chunk, "sec_type": "STK"}
			if uid := e.configuredAccount(); uid != "" {
				args[ParamAccountID] = uid
			}
			raw, err := e.RequestData("FetchMarkets", MethodContracts, args)
			if err != nil {
				return err
			}
			rows, err := decodeContracts(raw)
			if err != nil {
				return err
			}
			for i := range rows {
				c := &rows[i]
				if c.Market == "" {
					c.Market = mkt
				}
				m := parseContract(c)
				m.SetName(e.nameLang(), c.Name)
				result[m.Symbol] = m
			}
		}
	}
	return nil
}

// decodeContracts reads the data of `contracts`: {"items":[..]}, a bare array or one contract.
func decodeContracts(raw json.RawMessage) ([]Contract, *errs.Error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var rows []Contract
	switch raw[0] {
	case '[':
		return rows, utils.UnmarshalTo(raw, &rows)
	default:
		var page struct {
			Items []Contract `json:"items"`
		}
		if err := utils.UnmarshalTo(raw, &page); err != nil {
			return nil, err
		}
		if page.Items != nil {
			return page.Items, nil
		}
		var one Contract
		if err := utils.UnmarshalTo(raw, &one); err != nil {
			return nil, err
		}
		if one.Symbol != "" {
			return []Contract{one}, nil
		}
		return nil, nil
	}
}

// nameLang is the language tag of the names the venue returns: the lang option of requests (en_US, zh_CN, zh_TW).
func (e *Tiger) nameLang() string {
	switch lang := utils.GetMapVal(e.Options, OptLang, defLang); strings.ToLower(lang) {
	case "en_us":
		return banexg.LangEn
	case "zh_cn":
		return banexg.LangZh
	default:
		return strings.ReplaceAll(lang, "_", "-")
	}
}

// newMarket builds the part of a market that depends on the Tiger market only.
func newMarket(mkt, id, name string) *banexg.Market {
	info := marketInfos[mkt]
	sym := stdSymbol(mkt, id)
	code := sym[:strings.LastIndexByte(sym, '.')]
	asset := banexg.AssetStock
	if strings.HasPrefix(id, ".") {
		asset = banexg.AssetIndex
	}
	mic := info.mic // the US exchange is only known from the contract
	if mkt == MktUS {
		mic = ""
	} else if strings.HasSuffix(sym, ".SZ") {
		mic = "XSHE"
	}
	m := &banexg.Market{
		ID: id, Symbol: sym, Base: code, BaseID: id, Quote: info.currency, QuoteID: info.currency,
		Settle: info.currency, SettleID: info.currency, Type: banexg.MarketSpot, Asset: asset, Spot: true,
		Active: asset != banexg.AssetIndex, FeeSide: "quote",
		Precision: &banexg.Precision{Price: info.tick, ModePrice: banexg.PrecModeTickSize, Amount: 1, ModeAmount: banexg.PrecModeTickSize},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: 1},
			Market: banexg.LimitRange{},
		},
		Info: banexg.InfoOf(map[string]interface{}{"market": mkt, "name": name}),
	}
	banexg.SetMic(m, info.mic)
	m.ExgReal = mic
	if asset == banexg.AssetIndex { // an index is not listed anywhere; it follows the calendar of the market it is quoted in
		m.ExgReal, m.Calendar = "", info.mic
	}
	return m
}

// parseContract builds a market from `contracts`: lot size, smallest tick, exchange MIC, tradability.
func parseContract(c *Contract) *banexg.Market {
	m := newMarket(c.Market, c.Symbol, c.Name)
	if c.Currency != "" {
		m.Quote, m.QuoteID, m.Settle, m.SettleID = c.Currency, c.Currency, c.Currency, c.Currency
	}
	if mic := micMap[strings.ToUpper(c.PrimaryExchange)]; mic != "" {
		m.ExgReal = mic
	}
	if c.IsEtf {
		m.Asset = banexg.AssetETF
	}
	if c.Tradeable != nil {
		m.Active = *c.Tradeable
	}
	lot := max(float64(c.LotSize), 1) // the board lot; amounts stay shares (Precision.Amount 1)
	m.Limits.Amount.Min = lot
	if tick := minTick(c.TickSizes); tick > 0 {
		m.Precision.Price = tick
	}
	m.Ticks = tickBands(c.TickSizes)
	m.Stock = &banexg.StockSpec{LotSize: lot, Fractional: c.Fractional}
	if m.Asset == banexg.AssetStock {
		m.Stock.Board = banexg.CNBoardOf(m.ExgReal, m.Base)
	}
	switch v := c.Shortable.(type) { // what the broker reports for this account; absent = unknown
	case bool:
		m.Rules = &banexg.TradeRules{ShortSell: banexg.TriOf(v)}
	case float64:
		m.Rules = &banexg.TradeRules{ShortSell: banexg.TriOf(v > 0)}
	}
	if li, lm, si, sm := float64(c.LongInitialMargin), float64(c.LongMaintenanceMargin), float64(c.ShortInitialMargin),
		float64(c.ShortMaintenanceMargin); li > 0 || lm > 0 || si > 0 || sm > 0 {
		m.MarginSpec = &banexg.MarginSpec{InitLong: li, InitShort: si, MaintLong: lm, MaintShort: sm, Source: banexg.MarginSourceAccount}
		m.MarginRate = li
	}
	info := map[string]interface{}{"fractional": c.Fractional, "primaryExchange": c.PrimaryExchange}
	for k, v := range m.Info.Map() {
		info[k] = v
	}
	m.Info = banexg.InfoOf(info)
	return m
}

// tickBands converts the tick table to price bands (price < Upto). The table lists [begin, end] ranges: the end of
// a range is the begin of the next one and the last end is Infinity. Nil when there is a single tick.
func tickBands(rows []TickSize) []banexg.PriceTick {
	if len(rows) < 2 {
		return nil
	}
	rows = slices.Clone(rows)
	sort.SliceStable(rows, func(i, j int) bool {
		return utils.StrToFloat(string(rows[i].Begin)) < utils.StrToFloat(string(rows[j].Begin))
	})
	bands := make([]banexg.PriceTick, len(rows))
	for i, r := range rows {
		bands[i].Tick = float64(r.TickSize)
		if i+1 < len(rows) {
			bands[i].Upto = utils.StrToFloat(string(rows[i+1].Begin))
		}
	}
	return bands
}

// minTick is the finest price step of the tick table.
func minTick(rows []TickSize) float64 {
	tick := 0.0
	for _, r := range rows {
		if v := float64(r.TickSize); v > 0 && (tick == 0 || v < tick) {
			tick = v
		}
	}
	return tick
}

// PriceSymbolParts returns base, quote, settlement currency and contract ID of a symbol such as AAPL.US.
func (e *Tiger) PriceSymbolParts(symbol string) ([4]string, *errs.Error) {
	if symbol == "" {
		return [4]string{}, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	m, err := e.GetMarket(symbol)
	if err != nil {
		return [4]string{}, err
	}
	return [4]string{m.Base, m.Quote, m.Settle, ""}, nil
}
