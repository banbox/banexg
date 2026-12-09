package htx

import (
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *HTX) Init() *errs.Error {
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

// split is Exchange.Split: auth builds the query and the body from all parameters.
func split(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	return nil, params
}

// auth is Exchange.Auth. Public requests carry params as query; signed GET requests sign every param, signed POST
// requests sign only the auth params and send the other params as a JSON body.
func auth(r *banexg.Req) *errs.Error {
	r.Header.Set("User-Agent", "banexg")
	query := r.Params
	if r.Api.Method == "POST" {
		query = map[string]interface{}{}
		var payload interface{} = r.Params
		if v, ok := r.Params[paramBody]; ok {
			payload = v
		}
		r.Body, _ = utils.MarshalString(payload)
		r.Header.Set("Content-Type", "application/json")
	} else {
		r.Body = ""
		r.Header.Del("Content-Type")
	}
	if r.Creds != nil {
		for k, v := range authParams(r.Creds.ApiKey, time.UnixMilli(r.TS).UTC().Format(wsTsLayout)) {
			query[k] = v
		}
		parsed, err := url.Parse(r.Url)
		if err != nil {
			return errs.New(errs.CodeInvalidRequest, err)
		}
		sig, serr := signQuery(r.Creds.Secret, r.Api.Method, parsed.Host, r.Path(), sortedQuery(query))
		if serr != nil {
			return serr
		}
		query["Signature"] = sig
	}
	r.Query = sortedQuery(query)
	return nil
}

// unwrap is Exchange.Unwrap: HTX answers errors with HTTP 200, the payload shapes differ per endpoint.
func unwrap(_ *banexg.Entry, content string) (string, *errs.Error) {
	return content, bodyError(content)
}

// reqData requests and decodes the `data` field of the response.
func reqData[T any](e *HTX, caller, method string, params map[string]interface{}) (T, *errs.Error) {
	var out struct {
		Data T `json:"data"`
	}
	raw, err := e.RequestData(caller, method, params)
	if err == nil {
		if err_ := json.Unmarshal(raw, &out); err_ != nil {
			err = errs.New(errs.CodeUnmarshalFail, err_)
		}
	}
	return out.Data, err
}

// reqList requests a `data` array, keeping each raw object as Info.
func reqList[T any](e *HTX, caller, method string, params map[string]interface{}) ([]*T, []*banexg.Info, *errs.Error) {
	raw, err := reqData[json.RawMessage](e, caller, method, params)
	if err != nil {
		return nil, nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, nil
	}
	return utils.DecodeList[T](raw)
}

func makeFetchMarkets(e *HTX) banexg.FuncFetchMarkets {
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
				items, infos, err := reqList[SpotSymbol](e, "FetchMarkets", MethodSpotGetSymbols, nil)
				if err != nil {
					return nil, err
				}
				for i, it := range items {
					m := parseSpotSymbol(e, it)
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			case banexg.MarketInverse:
				items, infos, err := reqList[LinContract](e, "FetchMarkets", MethodInvGetContracts, nil)
				if err != nil {
					return nil, err
				}
				for i, it := range items {
					m := parseInvContract(e, it)
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			case banexg.MarketLinear:
				items, infos, err := reqList[LinContract](e, "FetchMarkets", MethodLinGetContracts, nil)
				if err != nil {
					return nil, err
				}
				for i, it := range items {
					if it.ContractType != "swap" {
						continue // delivery contracts are not supported
					}
					m := parseLinContract(e, it)
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

func parseSpotSymbol(e *HTX, s *SpotSymbol) *banexg.Market {
	base, quote := e.SafeCurrencyCode(strings.ToUpper(s.Base)), e.SafeCurrencyCode(strings.ToUpper(s.Quote))
	fee := e.Fees.Main
	return &banexg.Market{
		ID:      s.Symbol,
		Symbol:  base + "/" + quote,
		Base:    base,
		Quote:   quote,
		BaseID:  s.Base,
		QuoteID: s.Quote,
		Type:    banexg.MarketSpot,
		Spot:    true,
		Active:  s.State == "online",
		Taker:   fee.Taker,
		Maker:   fee.Maker,
		FeeSide: "get",
		Precision: &banexg.Precision{
			Price:      float64(s.PricePr),
			ModePrice:  banexg.PrecModeDecimalPlace,
			Amount:     float64(s.AmtPr),
			ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: float64(s.MinAmt), Max: float64(s.MaxAmt)},
			Cost:   banexg.LimitRange{Min: float64(s.MinVal)},
		},
	}
}

// parseLinContract builds a USDT-margined perpetual; volume is counted in contracts of ContractSize base units.
func parseLinContract(e *HTX, c *LinContract) *banexg.Market {
	base := e.SafeCurrencyCode(strings.ToUpper(c.Symbol))
	cs := float64(c.ContractSize)
	if cs <= 0 {
		cs = 1
	}
	var created int64
	if t, err := time.Parse("20060102", c.CreateDate); err == nil {
		created = t.UnixMilli()
	}
	fee := e.Fees.Linear
	return &banexg.Market{
		ID:           c.ContractCode,
		Symbol:       base + "/USDT:USDT",
		Base:         base,
		Quote:        "USDT",
		Settle:       "USDT",
		BaseID:       c.Symbol,
		QuoteID:      "USDT",
		SettleID:     "USDT",
		Type:         banexg.MarketLinear,
		Swap:         true,
		Contract:     true,
		Linear:       true,
		ContractSize: cs,
		Active:       c.Status == 1,
		Taker:        fee.Taker,
		Maker:        fee.Maker,
		FeeSide:      "quote",
		Precision: &banexg.Precision{
			Price:      float64(c.PriceTick),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     cs,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: cs},
		},
		Created: created,
	}
}

// parseInvContract builds a coin-margined perpetual: volume counts contracts worth ContractSize USD each, so
// amounts stay in contracts (banexg.SizeMul is 1) and the cost of a fill is the USD face value.
func parseInvContract(e *HTX, c *LinContract) *banexg.Market {
	base := e.SafeCurrencyCode(strings.ToUpper(c.Symbol))
	var created int64
	if t, err := time.Parse("20060102", c.CreateDate); err == nil {
		created = t.UnixMilli()
	}
	fee := e.Fees.Inverse
	return &banexg.Market{
		ID:           c.ContractCode,
		Symbol:       base + "/USD:" + base,
		Base:         base,
		Quote:        "USD",
		Settle:       base,
		BaseID:       c.Symbol,
		QuoteID:      "USD",
		SettleID:     c.Symbol,
		Type:         banexg.MarketInverse,
		Swap:         true,
		Contract:     true,
		Inverse:      true,
		ContractSize: float64(c.ContractSize),
		Active:       c.Status == 1,
		Taker:        fee.Taker,
		Maker:        fee.Maker,
		FeeSide:      fee.FeeSide,
		Precision: &banexg.Precision{
			Price:      float64(c.PriceTick),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     1,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits:  banexg.MarketLimits{Amount: banexg.LimitRange{Min: 1}},
		Created: created,
	}
}

// spotAccID returns the spot account-id of the credential account (cached).
func (e *HTX) spotAccID(args map[string]interface{}) (string, *errs.Error) {
	name := e.GetAccName(args)
	e.lockAcc.Lock()
	id, ok := e.spotIDs[name]
	e.lockAcc.Unlock()
	if ok {
		return id, nil
	}
	items, _, err := reqList[spotAccount](e, "FetchAccounts", MethodSpotGetAccounts, banexg.AccParams(args))
	if err != nil {
		return "", err
	}
	for _, it := range items {
		if it.Type == acctTypeSpot {
			e.lockAcc.Lock()
			e.spotIDs[name] = string(it.Id)
			e.lockAcc.Unlock()
			return string(it.Id), nil
		}
	}
	return "", errs.NewMsg(errs.CodeAccountRestricted, "no spot account found for the credentials")
}
