package mexc

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/shopspring/decimal"
)

// paramJsonBody is an internal key: its value replaces the params as the futures POST body (raw JSON arrays).
const paramJsonBody = "jsonBody"

func (e *MEXC) Init() *errs.Error {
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
	return nil
}

func isFutApi(api *banexg.Entry) bool {
	return strings.HasPrefix(api.Path, futPre)
}

// split leaves in the body what auth signs and encodes itself: the parameters of spot requests (a signed query for
// every method) and of futures writes (a JSON body).
func split(api *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	if !api.Auth || isFutApi(api) && api.Method == "GET" {
		return params, nil
	}
	return nil, params
}

// auth signs requests. Spot (api/v3): every parameter goes to the query string followed by
// `signature` = HMAC-SHA256(secret, query) in hex, header X-MEXC-APIKEY. Futures (api/v1): GET sends a query
// string, POST a JSON body; headers ApiKey/Request-Time/Signature with signature HMAC-SHA256(secret,
// apiKey + timestamp + (query | json body)) in hex.
func auth(r *banexg.Req) *errs.Error {
	if r.Creds == nil {
		return nil
	}
	ts := strconv.FormatInt(r.TS, 10)
	if !isFutApi(r.Api) {
		params := r.Params
		params["timestamp"] = ts
		query := utils.UrlEncodeMap(params, true)
		sign, err := hmacHex(r.Creds.Secret, query)
		if err != nil {
			return err
		}
		r.Query, r.Body = query+"&signature="+sign, ""
		r.Header.Del("Content-Type")
		r.Header.Set("X-MEXC-APIKEY", r.Creds.ApiKey)
		return nil
	}
	payload := r.Query
	if r.Api.Method != "GET" {
		var body interface{} = r.Params
		if raw, ok := r.Params[paramJsonBody]; ok {
			body = raw
		}
		buf, jerr := json.Marshal(body)
		if jerr != nil {
			return errs.New(errs.CodeMarshalFail, jerr)
		}
		r.Body, payload = string(buf), string(buf)
		r.Header.Set("Content-Type", "application/json")
	}
	sign, err := hmacHex(r.Creds.Secret, r.Creds.ApiKey+ts+payload)
	if err != nil {
		return err
	}
	r.Header.Set("ApiKey", r.Creds.ApiKey)
	r.Header.Set("Request-Time", ts)
	r.Header.Set("Signature", sign)
	return nil
}

// unwrap reports failures carried in HTTP 2xx bodies and returns the payload: the body for spot, `data` for futures.
func unwrap(api *banexg.Entry, content string) (string, *errs.Error) {
	if err := checkBody(content); err != nil || !isFutApi(api) {
		return content, err
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	err := utils.UnmarshalTo([]byte(content), &env)
	return string(env.Data), err
}

// requestRows lists rows that are either the payload itself or under its resultList.
func requestRows[T any](e *MEXC, caller, method string, params map[string]interface{}) ([]*T, []*banexg.Info, *errs.Error) {
	raw, err := e.RequestData(caller, method, params)
	if err != nil {
		return nil, nil, err
	}
	return utils.DecodeList[T](unwrapList(raw))
}

func makeFetchMarkets(e *MEXC) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		want := map[string]bool{}
		for _, mt := range marketTypes {
			want[mt] = true
		}
		if want[banexg.MarketSpot] {
			raw, err := e.RequestData("FetchMarkets", MethodSpotGetInfo, nil)
			if err != nil {
				return nil, err
			}
			var rsp struct {
				Symbols json.RawMessage `json:"symbols"`
			}
			if err = utils.UnmarshalTo(raw, &rsp); err != nil {
				return nil, err
			}
			items, infos, err := utils.DecodeList[SpotSymbol](rsp.Symbols)
			if err != nil {
				return nil, err
			}
			for i, s := range items {
				m := parseSpotSymbol(e, s)
				m.Info = infos[i]
				result[m.Symbol] = m
			}
		}
		if want[banexg.MarketLinear] || want[banexg.MarketInverse] {
			items, infos, err := requestRows[Contract](e, "FetchMarkets", MethodFutGetDetail, nil)
			if err != nil {
				return nil, err
			}
			for i, c := range items {
				if m := parseContract(e, c); m != nil && want[m.Type] {
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

func parseSpotSymbol(e *MEXC, s *SpotSymbol) *banexg.Market {
	base, quote := e.SafeCurrencyCode(s.BaseAsset), e.SafeCurrencyCode(s.QuoteAsset)
	// baseSizePrecision is documented as the minimum order quantity; use the coarser of it and
	// baseAssetPrecision as the quantity decimals so orders satisfy either reading.
	amtDec := min(s.BaseAssetPrecision, decimals(float64(s.BaseSizePrecision)))
	return &banexg.Market{
		ID:      s.Symbol,
		Symbol:  base + "/" + quote,
		Base:    base,
		Quote:   quote,
		BaseID:  s.BaseAsset,
		QuoteID: s.QuoteAsset,
		Type:    banexg.MarketSpot,
		Spot:    true,
		Active:  s.Status == "1" && s.IsSpotTradingAllowed,
		Taker:   float64(s.TakerCommission),
		Maker:   float64(s.MakerCommission),
		FeeSide: "get",
		Precision: &banexg.Precision{
			Price:      float64(s.QuoteAssetPrecision),
			ModePrice:  banexg.PrecModeDecimalPlace,
			Amount:     float64(amtDec),
			ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: float64(s.BaseSizePrecision)},
			Cost:   banexg.LimitRange{Min: float64(s.QuoteAmountPrecision), Max: float64(s.MaxQuoteAmount)},
		},
		Created: int64(s.FirstOpenTime),
	}
}

// parseContract builds a perpetual market (nil for delivery contracts). Linear contracts (settled in the
// quote currency) hold contractSize base units per contract; inverse contracts (settled in the base coin)
// are sized in USD per contract, so amounts of inverse markets are contract counts.
func parseContract(e *MEXC, c *Contract) *banexg.Market {
	if c.FutureType != 1 {
		return nil
	}
	base, quote, settle := e.SafeCurrencyCode(c.BaseCoin), e.SafeCurrencyCode(c.QuoteCoin), e.SafeCurrencyCode(c.SettleCoin)
	linear := c.SettleCoin == c.QuoteCoin
	marketType, feeSide := banexg.MarketLinear, "quote"
	if !linear {
		marketType, feeSide = banexg.MarketInverse, "base"
	}
	m := &banexg.Market{
		ID:           c.Symbol,
		Symbol:       base + "/" + quote + ":" + settle,
		Base:         base,
		Quote:        quote,
		Settle:       settle,
		BaseID:       c.BaseCoin,
		QuoteID:      c.QuoteCoin,
		SettleID:     c.SettleCoin,
		Type:         marketType,
		Swap:         true,
		Contract:     true,
		Linear:       linear,
		Inverse:      !linear,
		ContractSize: float64(c.ContractSize),
		Active:       c.State == 0 && c.ApiAllowed,
		Taker:        float64(c.TakerFeeRate),
		Maker:        float64(c.MakerFeeRate),
		FeeSide:      feeSide,
		Created:      int64(c.CreateTime),
	}
	mul := banexg.SizeMul(m)
	maxVol := max(float64(c.MaxVol), float64(c.LimitMaxVol))
	m.Precision = &banexg.Precision{
		Price:      float64(c.PriceUnit),
		ModePrice:  banexg.PrecModeTickSize,
		Amount:     mulFloat(float64(c.VolUnit), mul),
		ModeAmount: banexg.PrecModeTickSize,
	}
	m.Limits = banexg.MarketLimits{
		Amount:   banexg.LimitRange{Min: mulFloat(float64(c.MinVol), mul), Max: mulFloat(maxVol, mul)},
		Leverage: banexg.LimitRange{Min: float64(c.MinLeverage), Max: float64(c.MaxLeverage)},
	}
	return m
}

// mulFloat multiplies without binary float noise (0.0001*3 style products stay short decimals).
func mulFloat(a, b float64) float64 {
	v, _ := decimal.NewFromFloat(a).Mul(decimal.NewFromFloat(b)).Float64()
	return v
}
