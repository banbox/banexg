package eodhd

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func makeFetchMarkets(e *EODHD) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		codes := utils.GetMapVal(e.Options, banexg.OptExchanges, []string{"US"})
		delisted := utils.GetMapVal(e.Options, OptDelisted, false)
		result := make(banexg.MarketMap)
		for _, code := range codes {
			code = strings.ToUpper(code)
			details, err := e.fetchDetails("FetchMarkets", code)
			if err != nil && err.Code != errs.CodeForbidden && err.Code != errs.CodeDataNotFound {
				return nil, err
			}
			var sessions []banexg.SessionSpec // one template shared by the exchange's markets
			if details != nil {
				sessions = details.sessionSpecs()
			}
			for _, gone := range []bool{false, true} {
				if gone && !delisted {
					break
				}
				content, err := e.get("FetchMarkets", MethodSymbolList, code, params, "delisted", boolInt(gone))
				if err != nil {
					return nil, err
				}
				items, infos, err := utils.DecodeList[listing](json.RawMessage(content))
				if err != nil {
					return nil, err
				}
				for i, it := range items {
					if m := parseListing(it, code, sessions); m != nil {
						m.Active, m.Info = !gone, infos[i]
						result[m.Symbol] = m
					}
				}
			}
		}
		return result, nil
	}
}

// fetchDetails loads the trading hours and holidays of an exchange.
func (e *EODHD) fetchDetails(caller, code string) (*exchangeDetails, *errs.Error) {
	content, err := e.get(caller, MethodExchangeInfo, code, nil)
	if err != nil {
		return nil, err
	}
	var rsp struct {
		Data json.RawMessage `json:"data"`
	}
	if err = utils.UnmarshalTo([]byte(content), &rsp); err != nil {
		return nil, err
	}
	d, _, err := utils.DecodeItem[exchangeDetails](rsp.Data)
	return d, err
}

// parseListing builds a market of an exchange listing; types that are not stock, ETF or index are skipped. Orders
// are not placed here, so the amount step is a whole share and the price tick is left to the caller (unknown).
func parseListing(l *listing, code string, sessions []banexg.SessionSpec) *banexg.Market {
	asset, ok := assetTypes[l.Type]
	if !ok || l.Code == "" {
		return nil
	}
	id := l.Code + "." + code
	m := &banexg.Market{
		ID: id, Symbol: symbolOf(id), Base: l.Code, Quote: l.Currency, Settle: l.Currency,
		BaseID: l.Code, QuoteID: l.Currency, SettleID: l.Currency,
		Type: banexg.MarketSpot, Asset: asset, Spot: true, FeeSide: "quote",
		Precision: &banexg.Precision{Amount: 1, ModeAmount: banexg.PrecModeTickSize},
		Limits: banexg.MarketLimits{Amount: banexg.LimitRange{Min: 1},
			Market: banexg.LimitRange{}},
	}
	m.SetName(banexg.LangEn, l.Name)
	if ex, ok := byCode[code]; ok {
		m.ExgReal, m.TimeZone = ex.MIC, ex.TimeZone
		if code == "US" { // one suffix, many MICs: unknown venues stay empty
			m.ExgReal = usMICs[strings.ToUpper(l.Exchange)]
		}
	}
	m.Sessions = sessions
	if asset != banexg.AssetIndex {
		m.Stock = &banexg.StockSpec{ISIN: l.Isin}
	}
	return m
}

// clockMS parses HH:MM[:SS] into milliseconds after midnight; ok is false when empty or invalid.
func clockMS(s string) (int64, bool) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 {
		return 0, false
	}
	var ms int64
	for i, p := range parts[:min(len(parts), 3)] {
		v, err := strconv.Atoi(p)
		if err != nil {
			return 0, false
		}
		ms += int64(v) * []int64{3600000, 60000, 1000}[i]
	}
	return ms, true
}

// sessionSpecs is the trading day template in local minutes: pre-market, the regular session (split at the lunch
// break) and after-hours. The calendar and Market.Sessions share it.
func (d *exchangeDetails) sessionSpecs() []banexg.SessionSpec {
	h := &d.TradingHours
	var res []banexg.SessionSpec
	add := func(kind string, start, stop int64) {
		res = append(res, banexg.SessionSpec{Kind: kind, Start: int(start / 60000), End: int(stop / 60000)})
	}
	extended := func(kind, open, close string) {
		if s, ok := clockMS(open); ok {
			if p, ok := clockMS(close); ok && s < p {
				add(kind, s, p)
			}
		}
	}
	extended(banexg.SessionPre, h.PreMarketOpen, h.PreMarketClose)
	for _, iv := range d.dayTimes() {
		add(banexg.SessionRegular, iv[0], iv[1])
	}
	extended(banexg.SessionPost, h.AfterHoursOpen, h.AfterHoursClose)
	return res
}

// dayTimes are the regular trading intervals as offsets from local midnight: open to close, split at the lunch break.
func (d *exchangeDetails) dayTimes() [][2]int64 {
	h := &d.TradingHours
	open, ok1 := clockMS(h.Open)
	end, ok2 := clockMS(h.Close)
	if !ok1 || !ok2 {
		return nil
	}
	if end <= open {
		end += 24 * 3600000
	}
	ls, ok1 := clockMS(h.LunchBreakStart)
	le, ok2 := clockMS(h.LunchBreakEnd)
	if ok1 && ok2 && open < ls && ls < le && le < end {
		return [][2]int64{{open, ls}, {le, end}}
	}
	return [][2]int64{{open, end}}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
