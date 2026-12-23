package backpack

import (
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Backpack) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot, banexg.MarketLinear}
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapApiError
	return nil
}

// encodeQuery builds the query string; the values are the same strings that go into the signing string.
func encodeQuery(params map[string]interface{}) string {
	keys := slices.Sorted(maps.Keys(params))
	var parts []string
	for _, k := range keys {
		for _, v := range signValues(params[k]) {
			parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(v))
		}
	}
	return strings.Join(parts, "&")
}

// makeSign: GET parameters go to the query string; other methods send them as a JSON body. A signed request carries
// X-API-Key / X-Signature / X-Timestamp / X-Window, the signature covering the same parameters.
func makeSign(e *Backpack) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		accID := e.PopAccName(params)
		private := api.Auth
		if err := e.CheckRiskyAllowed(api, accID); err != nil {
			return &banexg.HttpReq{Error: err, Private: private}
		}
		for k, v := range params {
			if v == nil {
				delete(params, k)
			}
		}
		reqUrl, body := api.Url, ""
		headers := http.Header{}
		headers.Set("Accept", "application/json")
		if api.Method == "GET" {
			if q := encodeQuery(params); q != "" {
				reqUrl += "?" + q
			}
		} else if len(params) > 0 {
			body, _ = utils.MarshalString(params)
			headers.Set("Content-Type", "application/json")
		}
		if private {
			var creds *banexg.Credential
			var err *errs.Error
			if accID, creds, err = e.GetAccountCreds(accID); err != nil {
				return &banexg.HttpReq{Error: err, Private: true}
			}
			ts, window := e.VenueMilliSeconds(), e.window()
			instruction, _ := api.More[moreInstruction].(string)
			sign, err := signMessage(creds.Secret, signPayload(instruction, params, ts, window))
			if err != nil {
				return &banexg.HttpReq{Error: err, Private: true}
			}
			headers.Set("X-API-Key", creds.ApiKey)
			headers.Set("X-Signature", sign)
			headers.Set("X-Timestamp", strconv.FormatInt(ts, 10))
			headers.Set("X-Window", strconv.FormatInt(window, 10))
		}
		return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: api.Method, Headers: headers, Body: body, Private: private}
	}
}

func makeFetchMarkets(e *Backpack) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		want := map[string]bool{}
		for _, mt := range marketTypes {
			want[mt] = true
		}
		items, infos, err := banexg.RequestList[Market](e.Exchange, "FetchMarkets", MethodGetMarkets, nil)
		if err != nil {
			return nil, err
		}
		result := make(banexg.MarketMap)
		for i, it := range items {
			if m := parseMarket(e, it); m != nil && want[m.Type] {
				m.Info = infos[i]
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

// parseMarket builds a spot (SOL_USDC) or perpetual (SOL_USDC_PERP, USDC margined) market; other
// market types (dated, prediction, RFQ) are skipped.
func parseMarket(e *Backpack, it *Market) *banexg.Market {
	if it.MarketType != TypeSpot && it.MarketType != TypePerp {
		return nil
	}
	base, quote := e.SafeCurrencyCode(it.BaseSymbol), e.SafeCurrencyCode(it.QuoteSymbol)
	f := &it.Filters
	m := &banexg.Market{
		ID:      it.Symbol,
		Symbol:  base + "/" + quote,
		Base:    base,
		Quote:   quote,
		BaseID:  it.BaseSymbol,
		QuoteID: it.QuoteSymbol,
		Type:    banexg.MarketSpot,
		Spot:    true,
		Active:  it.OrderBookState == stateOpen || it.OrderBookState == "LimitOnly" || it.OrderBookState == "PostOnly",
		Precision: &banexg.Precision{
			Price:      float64(f.Price.TickSize),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     float64(f.Quantity.StepSize),
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: float64(f.Quantity.MinQuantity), Max: float64(f.Quantity.MaxQuantity)},
			Price:  banexg.LimitRange{Min: float64(f.Price.MinPrice), Max: float64(f.Price.MaxPrice)},
		},
		Created: int64(it.CreatedAt),
	}
	fee := e.Fees.Main
	if it.MarketType == TypePerp {
		m.Symbol += ":" + quote
		m.Settle, m.SettleID = quote, it.QuoteSymbol
		m.Type, m.Spot = banexg.MarketLinear, false
		m.Swap, m.Contract, m.Linear = true, true, true
		m.ContractSize = 1 // quantities are in base units
		fee = e.Fees.Linear
		if it.ImfFunction != nil && it.ImfFunction.Base > 0 {
			m.Limits.Leverage.Max = math.Floor(1/float64(it.ImfFunction.Base) + 1e-6)
		}
	}
	if fee != nil {
		m.Maker, m.Taker, m.FeeSide = fee.Maker, fee.Taker, fee.FeeSide
	}
	return m
}
