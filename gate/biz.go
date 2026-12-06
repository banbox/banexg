package gate

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Gate) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = banexg.DefaultCareMarkets()
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapApiError
	for _, api := range e.Apis {
		api.Risky = api.Method != "GET" && api.More["auth"] == true
	}
	return nil
}

// fillPath substitutes {name} segments of the url from params (removing them from params).
func fillPath(rawUrl string, params map[string]interface{}) (string, *errs.Error) {
	for {
		i := strings.IndexByte(rawUrl, '{')
		if i < 0 {
			return rawUrl, nil
		}
		j := strings.IndexByte(rawUrl[i:], '}') + i
		key := rawUrl[i+1 : j]
		val, ok := params[key]
		if !ok {
			return "", errs.NewMsg(errs.CodeParamRequired, "missing path parameter: %s", key)
		}
		delete(params, key)
		rawUrl = rawUrl[:i] + url.PathEscape(fmt.Sprint(val)) + rawUrl[j+1:]
	}
}

func makeSign(e *Gate) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		accID := e.PopAccName(params)
		if v, ok := params[ParamAccountType]; ok { // Gate's own `account` field, renamed after the credential account is popped
			delete(params, ParamAccountType)
			params["account"] = v
		}
		private := api.More["auth"] == true
		if err := e.CheckRiskyAllowed(api, accID); err != nil {
			return &banexg.HttpReq{Error: err, Private: private}
		}
		reqUrl, err := fillPath(api.Url, params)
		if err != nil {
			return &banexg.HttpReq{Error: err, Private: private}
		}
		query := map[string]interface{}{}
		if api.Method == "GET" || api.Method == "DELETE" {
			query = params
			params = nil
		} else if keys, ok := api.More["query"].([]string); ok {
			for _, k := range keys {
				if v, ok := params[k]; ok {
					query[k] = v
					delete(params, k)
				}
			}
		}
		queryStr := utils.UrlEncodeMap(query, true)
		if queryStr != "" {
			reqUrl += "?" + queryStr
		}
		body := ""
		headers := http.Header{}
		headers.Set("Accept", "application/json")
		if len(params) > 0 {
			body, _ = utils.MarshalString(params)
			headers.Set("Content-Type", "application/json")
		}
		if private {
			var creds *banexg.Credential
			accID, creds, err = e.GetAccountCreds(accID)
			if err != nil {
				return &banexg.HttpReq{Error: err, Private: true}
			}
			parsed, err_ := url.Parse(reqUrl)
			if err_ != nil {
				return &banexg.HttpReq{Error: errs.New(errs.CodeInvalidRequest, err_), Private: true}
			}
			ts := time.Now().Unix()
			sign, err := signRequest(creds.Secret, api.Method, parsed.EscapedPath(), queryStr, body, ts)
			if err != nil {
				return &banexg.HttpReq{Error: err, Private: true}
			}
			headers.Set("KEY", creds.ApiKey)
			headers.Set("Timestamp", fmt.Sprint(ts))
			headers.Set("SIGN", sign)
		}
		return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: api.Method, Headers: headers, Body: body, Private: private}
	}
}

// request calls a Gate endpoint and returns the raw JSON body.
func request(e *Gate, caller, method string, params map[string]interface{}) (json.RawMessage, *errs.Error) {
	def := 1
	if api := e.Apis[method]; api != nil && api.Risky {
		def = 0 // never auto-retry trading requests
	}
	res := e.RequestApiRetryAdv(context.Background(), method, params, e.GetRetryNum(caller, def), false, false)
	if res.Error != nil {
		return nil, res.Error
	}
	return json.RawMessage(res.Content), nil
}

func requestItem[T any](e *Gate, caller, method string, params map[string]interface{}) (*T, map[string]interface{}, *errs.Error) {
	raw, err := request(e, caller, method, params)
	if err != nil {
		return nil, nil, err
	}
	return decodeItem[T](raw)
}

func requestList[T any](e *Gate, caller, method string, params map[string]interface{}) ([]*T, []map[string]interface{}, *errs.Error) {
	raw, err := request(e, caller, method, params)
	if err != nil {
		return nil, nil, err
	}
	return decodeList[T](raw)
}

func makeFetchMarkets(e *Gate) banexg.FuncFetchMarkets {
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
				pairs, _, err := requestList[SpotPair](e, "FetchMarkets", MethodSpotGetPairs, nil)
				if err != nil {
					return nil, err
				}
				for _, p := range pairs {
					m := parseSpotPair(e, p)
					result[m.Symbol] = m
				}
			case banexg.MarketLinear, banexg.MarketInverse:
				settle, _ := settleOfType(mt)
				items, infos, err := requestList[Contract](e, "FetchMarkets", MethodFutGetContracts, map[string]interface{}{"settle": settle})
				if err != nil {
					return nil, err
				}
				for i, c := range items {
					m := parseContract(e, c, mt)
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

func parseSpotPair(e *Gate, p *SpotPair) *banexg.Market {
	base, quote := e.SafeCurrencyCode(p.Base), e.SafeCurrencyCode(p.Quote)
	fee := float64(p.Fee) / 100
	return &banexg.Market{
		ID:      p.Id,
		Symbol:  base + "/" + quote,
		Base:    base,
		Quote:   quote,
		BaseID:  p.Base,
		QuoteID: p.Quote,
		Type:    banexg.MarketSpot,
		Spot:    true,
		Active:  p.TradeStatus == "tradable",
		Taker:   fee,
		Maker:   fee,
		FeeSide: "get",
		Precision: &banexg.Precision{
			Price:      float64(p.Precision),
			ModePrice:  banexg.PrecModeDecimalPlace,
			Amount:     float64(p.AmountPrecision),
			ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: &banexg.MarketLimits{
			Amount:   &banexg.LimitRange{Min: float64(p.MinBaseAmount)},
			Cost:     &banexg.LimitRange{Min: float64(p.MinQuoteAmount), Max: float64(p.MaxQuoteAmount)},
			Leverage: &banexg.LimitRange{},
			Price:    &banexg.LimitRange{},
			Market:   &banexg.LimitRange{},
		},
		Created: int64(p.BuyStart) * 1000,
	}
}

// parseContract builds a perpetual market. Linear (USDT) contracts hold quanto_multiplier base units per
// contract; inverse (BTC) contracts are denominated in quote (USD) per contract, so ContractSize is 1 and
// amounts of inverse markets are contract counts.
func parseContract(e *Gate, c *Contract, marketType string) *banexg.Market {
	baseID, quoteID, _ := strings.Cut(c.Name, "_")
	base, quote := e.SafeCurrencyCode(baseID), e.SafeCurrencyCode(quoteID)
	linear := marketType == banexg.MarketLinear
	settle, feeSide, cs := quote, "quote", float64(c.QuantoMultiplier)
	if !linear || cs <= 0 {
		cs = 1
	}
	if !linear {
		settle, feeSide = base, "base"
	}
	step := cs // smallest order step in base units: one contract, or order_size_min for enable_decimal contracts
	if c.EnableDecimal && c.OrderSizeMin > 0 {
		step = float64(c.OrderSizeMin) * cs
	}
	return &banexg.Market{
		ID:           c.Name,
		Symbol:       base + "/" + quote + ":" + settle,
		Base:         base,
		Quote:        quote,
		Settle:       settle,
		BaseID:       baseID,
		QuoteID:      quoteID,
		SettleID:     settle,
		Type:         marketType,
		Swap:         true,
		Contract:     true,
		Linear:       linear,
		Inverse:      !linear,
		ContractSize: cs,
		Active:       c.Status == "trading" && !c.InDelisting,
		Taker:        float64(c.TakerFeeRate),
		Maker:        float64(c.MakerFeeRate),
		FeeSide:      feeSide,
		Precision: &banexg.Precision{
			Price:      float64(c.OrderPriceRound),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     step,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: &banexg.MarketLimits{
			Amount:   &banexg.LimitRange{Min: float64(c.OrderSizeMin) * cs, Max: float64(c.OrderSizeMax) * cs},
			Leverage: &banexg.LimitRange{Min: float64(c.LeverageMin), Max: float64(c.LeverageMax)},
			Price:    &banexg.LimitRange{},
			Cost:     &banexg.LimitRange{},
			Market:   &banexg.LimitRange{},
		},
		Created: secToMs(c.CreateTime),
	}
}
