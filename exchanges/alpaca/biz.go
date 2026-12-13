package alpaca

import (
	"slices"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var (
	_ banexg.PriceSymbolCapability = (*Alpaca)(nil)
	_ banexg.CalendarProvider      = (*Alpaca)(nil)
	_ banexg.CorpActionFetcher     = (*Alpaca)(nil)
)

func (e *Alpaca) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot}
	}
	e.MapApiError = mapApiError
	e.feed = utils.GetMapVal(e.Options, banexg.OptFeed, "")
	return nil
}

func auth(r *banexg.Req) *errs.Error {
	r.Header.Set("APCA-API-KEY-ID", r.Creds.ApiKey)
	r.Header.Set("APCA-API-SECRET-KEY", r.Creds.Secret)
	return nil
}

// dataArgs applies the market data feed: the per-call banexg.ParamFeed, else the banexg.OptFeed default, else the account default.
func (e *Alpaca) dataArgs(args map[string]interface{}) map[string]interface{} {
	if feed := utils.PopMapVal(args, banexg.ParamFeed, e.feed); feed != "" {
		args["feed"] = feed
	}
	return args
}

func makeFetchMarkets(e *Alpaca) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		for _, mt := range marketTypes {
			if mt != banexg.MarketSpot {
				continue
			}
			assets, infos, err := banexg.RequestList[Asset](e.Exchange, "FetchMarkets", MethodGetAssets,
				map[string]interface{}{"status": "active", "asset_class": "us_equity"})
			if err != nil {
				return nil, err
			}
			for i, a := range assets {
				m := parseAsset(a)
				m.Info = infos[i]
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

// parseAsset builds a US stock market. Alpaca does not flag ETFs, so every asset is AssetStock.
// Orders are in shares (whole, or up to 9 decimals for fractionable assets) and prices in USD
// (cent ticks; sub-dollar prices may use 4 decimals, which orders handle).
func parseAsset(a *Asset) *banexg.Market {
	step, minCost := 1.0, 0.0
	if a.Fractionable {
		step, minCost = 1e-9, 1
	}
	mic, ok := micMap[a.Exchange]
	if !ok {
		mic = a.Exchange
	}
	m := &banexg.Market{
		ID:       a.Symbol,
		Symbol:   a.Symbol + symbolSufix,
		Base:     a.Symbol,
		Quote:    usdCode,
		Settle:   usdCode,
		BaseID:   a.Symbol,
		QuoteID:  usdCode,
		SettleID: usdCode,
		Type:     banexg.MarketSpot,
		Asset:    banexg.AssetStock,
		Spot:     true,
		Active:   a.Tradable && a.Status == "active",
		FeeSide:  "quote",
		Precision: &banexg.Precision{
			Price:      0.01,
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     step,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Names:      banexg.NamesOf(banexg.LangEn, a.Name),
		MarginRate: float64(a.MarginLong) / 100,
		Stock:      &banexg.StockSpec{LotSize: 1, Fractional: a.Fractionable},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: step},
			Cost:   banexg.LimitRange{Min: minCost},
		},
	}
	// Alpaca charges no commission on US equities, so the zero Maker/Taker are real (regulatory fees on sells are
	// not part of them)
	m.FeeSpec = &banexg.FeeSpec{RatesKnown: true, Currency: usdCode, Source: banexg.FeeSourceVenue}
	if a.Shortable != nil {
		m.Rules = &banexg.TradeRules{ShortSell: banexg.TriOf(*a.Shortable)}
	}
	// margin_requirement_long/short replace the deprecated maintenance_margin_requirement: maintenance rates
	if a.MarginLong > 0 || a.MarginShort > 0 {
		m.MarginSpec = &banexg.MarginSpec{MaintLong: float64(a.MarginLong) / 100, MaintShort: float64(a.MarginShort) / 100,
			Source: banexg.MarginSourceVenue}
	}
	banexg.SetMic(m, "XNYS") // zone and regular session of every US venue
	m.ExgReal = mic
	// extended hours of the calendar's normal days (real_calendar.json); the overnight session is not added: the
	// calendar of a normal day does not list it, only half days and Alpaca's own fixture differ.
	m.Sessions = append(slices.Clone(m.Sessions), banexg.SessionSpec{Kind: banexg.SessionPre, Start: banexg.USPreStartMin, End: banexg.USOpenMin},
		banexg.SessionSpec{Kind: banexg.SessionPost, Start: banexg.USCloseMin, End: banexg.USPostEndMin})
	return m
}

// PriceSymbolParts returns base, quote, settlement currency and contract ID of a stock symbol such as AAPL.US.
func (e *Alpaca) PriceSymbolParts(symbol string) ([4]string, *errs.Error) {
	if symbol == "" {
		return [4]string{}, errs.NewMsg(errs.CodeParamRequired, "symbol is required")
	}
	m, err := e.GetMarket(symbol)
	if err != nil {
		return [4]string{}, err
	}
	return [4]string{m.Base, usdCode, usdCode, ""}, nil
}
