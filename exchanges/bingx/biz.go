package bingx

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *BingX) Init() *errs.Error {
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

// split leaves every parameter to auth, which renders the query of all methods.
func split(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	return nil, params
}

// auth: every parameter travels in the query string; signed requests add `timestamp` and `signature`
// (HMAC-SHA256 hex over the sorted, unencoded parameters) and the X-BX-APIKEY header.
func auth(r *banexg.Req) *errs.Error {
	r.Header.Set("User-Agent", "banexg")
	r.Header.Del("Content-Type")
	r.Body = ""
	if r.Creds == nil {
		r.Query = sendQuery(r.Params)
		return nil
	}
	r.Params["timestamp"] = r.TS
	query, err := signedQuery(r.Creds.Secret, r.Params)
	if err != nil {
		return err
	}
	r.Query = query
	r.Header.Set("X-BX-APIKEY", r.Creds.ApiKey)
	return nil
}

// unwrap returns the `data` field of a response (empty when absent) or its business error ({"code":N,"msg":...} in
// HTTP 200 bodies). The listen key endpoints have no envelope.
func unwrap(api *banexg.Entry, content string) (string, *errs.Error) {
	if err := bodyError(api, content); err != nil || strings.HasSuffix(api.Path, "userDataStream") {
		return content, err
	}
	var rsp envelope
	if err := json.Unmarshal([]byte(content), &rsp); err != nil {
		return "", errs.New(errs.CodeUnmarshalFail, err)
	}
	return string(rsp.Data), nil
}

// reqData requests and decodes the `data` field of the response.
func reqData[T any](e *BingX, caller, method string, params map[string]interface{}) (T, *errs.Error) {
	var out T
	raw, err := e.RequestData(caller, method, params)
	if err != nil || len(raw) == 0 || string(raw) == "null" {
		return out, err
	}
	return out, utils.UnmarshalTo(raw, &out)
}

// reqList requests a `data` array (or an object whose `key` field is the array), keeping each raw item as Info.
func reqList[T any](e *BingX, caller, method, key string, params map[string]interface{}) ([]*T, []*banexg.Info, *errs.Error) {
	raw, err := e.RequestData(caller, method, params)
	if err != nil || len(raw) == 0 || string(raw) == "null" {
		return nil, nil, err
	}
	if key != "" {
		var obj map[string]json.RawMessage
		if err_ := json.Unmarshal(raw, &obj); err_ != nil {
			return nil, nil, errs.New(errs.CodeUnmarshalFail, err_)
		}
		if raw = obj[key]; len(raw) == 0 || string(raw) == "null" {
			return nil, nil, nil
		}
	}
	return decodeRows[T](raw)
}

// reqItem requests a `data` object (or its `key` field) and returns it typed plus as a generic map.
func reqItem[T any](e *BingX, caller, method, key string, params map[string]interface{}) (*T, *banexg.Info, *errs.Error) {
	raw, err := e.RequestData(caller, method, params)
	if err != nil {
		return nil, nil, err
	}
	if key != "" {
		var obj map[string]json.RawMessage
		if err_ := json.Unmarshal(raw, &obj); err_ != nil {
			return nil, nil, errs.New(errs.CodeUnmarshalFail, err_)
		}
		raw = obj[key]
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, errs.NewMsg(errs.CodeDataNotFound, "empty response of %s", method)
	}
	return utils.DecodeItem[T](raw)
}

func makeFetchMarkets(e *BingX) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		seen := map[string]bool{}
		for _, mt := range marketTypes {
			if seen[mt] {
				continue
			}
			seen[mt] = true
			switch mt {
			case banexg.MarketSpot:
				items, infos, err := reqList[spotSymbol](e, "FetchMarkets", MethodSpotGetSymbols, "symbols", nil)
				if err != nil {
					return nil, err
				}
				for i, it := range items {
					m := parseSpotSymbol(e, it)
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			case banexg.MarketLinear:
				items, infos, err := reqList[contract](e, "FetchMarkets", MethodLinGetContracts, "", nil)
				if err != nil {
					return nil, err
				}
				for i, it := range items {
					m := parseContract(e, it)
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

func parseSpotSymbol(e *BingX, s *spotSymbol) *banexg.Market {
	baseID, quoteID := splitSymbol(s.Symbol)
	base, quote := e.SafeCurrencyCode(baseID), e.SafeCurrencyCode(quoteID)
	fee := e.Fees.Main
	return &banexg.Market{
		ID:      s.Symbol,
		Symbol:  base + "/" + quote,
		Base:    base,
		Quote:   quote,
		BaseID:  baseID,
		QuoteID: quoteID,
		Type:    banexg.MarketSpot,
		Spot:    true,
		Active:  s.Status == 1 && (s.ApiBuy == nil || *s.ApiBuy) && (s.ApiSell == nil || *s.ApiSell),
		Taker:   fee.Taker,
		Maker:   fee.Maker,
		FeeSide: "get",
		Created: s.TimeOnline,
		Precision: &banexg.Precision{
			Price:      float64(s.TickSize),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     float64(s.StepSize),
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			// minQty/maxQty are deprecated (price dependent, minNotional/price); the notional limits apply
			Cost: banexg.LimitRange{Min: float64(s.MinNotional), Max: float64(s.MaxNotional)},
		},
	}
}

// parseContract builds a linear perpetual. Quantities are in base-coin units (ContractSize 1);
// the settlement currency (USDT or USDC) comes from the `currency` field.
func parseContract(e *BingX, c *contract) *banexg.Market {
	baseID, quoteID := splitSymbol(c.Symbol)
	if c.Asset != "" {
		baseID = c.Asset
	}
	if c.Currency != "" {
		quoteID = c.Currency
	}
	base, quote := e.SafeCurrencyCode(baseID), e.SafeCurrencyCode(quoteID)
	taker, maker := float64(c.TakerFee), float64(c.MakerFee)
	if taker == 0 && maker == 0 {
		taker, maker = e.Fees.Linear.Taker, e.Fees.Linear.Maker
	}
	return &banexg.Market{
		ID:           c.Symbol,
		Symbol:       base + "/" + quote + ":" + quote,
		Base:         base,
		Quote:        quote,
		Settle:       quote,
		BaseID:       baseID,
		QuoteID:      quoteID,
		SettleID:     quoteID,
		Type:         banexg.MarketLinear,
		Swap:         true,
		Contract:     true,
		Linear:       true,
		ContractSize: 1,
		Active:       c.Status == 1,
		Taker:        taker,
		Maker:        maker,
		FeeSide:      "quote",
		Created:      c.LaunchTime,
		Precision: &banexg.Precision{
			Price:      float64(c.PricePrec),
			ModePrice:  banexg.PrecModeDecimalPlace,
			Amount:     float64(c.QtyPrec),
			ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: float64(c.MinQty)},
			Cost:   banexg.LimitRange{Min: float64(c.MinUSDT)},
		},
	}
}
