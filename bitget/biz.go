package bitget

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Bitget) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = banexg.DefaultCareMarkets()
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapBitgetHTTPError
	for _, ent := range e.Apis {
		ent.Risky = ent.Method != "GET"
	}
	return nil
}

// signPayload builds the string to sign: timestamp + METHOD + requestPath + ?query + body.
func signPayload(timestamp, method, requestPath, query, body string) string {
	if query != "" {
		requestPath += "?" + query
	}
	return timestamp + method + requestPath + body
}

// encodeQuery encodes params sorted by key so that the signed and the sent query are identical.
func encodeQuery(params map[string]interface{}) string {
	vals := url.Values{}
	for k, v := range params {
		if f, ok := v.(float64); ok {
			v = fmtFloat(f)
		}
		vals.Set(k, fmt.Sprint(v))
	}
	return vals.Encode()
}

func makeSign(e *Bitget) banexg.FuncSign {
	return func(ent *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		accID := e.PopAccName(params)
		if err := e.CheckRiskyAllowed(ent, accID); err != nil {
			return &banexg.HttpReq{Error: err, Private: true}
		}
		reqUrl := ent.Url
		headers := http.Header{}
		if e.Hosts.TestNet {
			// demo trading shares the production REST host and is selected by this header
			headers.Set("paptrading", "1")
		}
		isPrivate := ent.Host == HostPrivate
		query, body := "", ""
		if ent.Method == "GET" {
			query = encodeQuery(params)
		} else if len(params) > 0 {
			body, _ = utils.MarshalString(params)
		}
		if query != "" {
			reqUrl += "?" + query
		}
		if isPrivate {
			var creds *banexg.Credential
			var err *errs.Error
			accID, creds, err = e.GetAccountCreds(accID)
			if err != nil {
				return &banexg.HttpReq{Error: err, Private: true}
			}
			timestamp := strconv.FormatInt(e.MilliSeconds(), 10)
			payload := signPayload(timestamp, ent.Method, "/api/v2/"+ent.Path, query, body)
			sign, _ := utils.Signature(payload, creds.Secret, "hmac", "sha256", "base64")
			headers.Set("ACCESS-KEY", creds.ApiKey)
			headers.Set("ACCESS-SIGN", sign)
			headers.Set("ACCESS-TIMESTAMP", timestamp)
			headers.Set("ACCESS-PASSPHRASE", creds.Password)
			headers.Set("locale", "en-US")
		}
		if ent.Method == "POST" {
			headers.Set("Content-Type", "application/json")
		}
		return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: ent.Method, Headers: headers, Body: body, Private: isPrivate}
	}
}

// requestRetry calls an endpoint and returns the "data" payload of a successful response.
func requestRetry[T any](e *Bitget, method string, params map[string]interface{}, tryNum int) *banexg.ApiRes[T] {
	noCache := utils.PopMapVal(params, banexg.ParamNoCache, false)
	httpRes := e.RequestApiRetryAdv(context.Background(), method, params, tryNum, !noCache, false)
	res := &banexg.ApiRes[T]{HttpRes: httpRes}
	if res.Error != nil {
		return res
	}
	var rsp = struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
		Data T      `json:"data"`
	}{}
	if err := utils.UnmarshalString(res.Content, &rsp, utils.JsonNumDefault); err != nil {
		res.Error = errs.New(errs.CodeUnmarshalFail, err)
		return res
	}
	if rsp.Code != successCode {
		res.Error = newBitgetError(rsp.Code, rsp.Msg)
		return res
	}
	res.Result = rsp.Data
	e.CacheApiRes(method, httpRes)
	return res
}

// request is requestRetry with the per-method retry setting.
func request[T any](e *Bitget, method string, params map[string]interface{}) (T, *errs.Error) {
	res := requestRetry[T](e, method, params, e.GetRetryNum(method, 1))
	return res.Result, res.Error
}

func makeFetchMarkets(e *Bitget) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		seen := map[string]bool{}
		for _, mt := range marketTypes {
			if seen[mt] {
				continue
			}
			seen[mt] = true
			if mt == banexg.MarketSpot && !e.Hosts.TestNet { // demo trading has no spot
				items, err := request[[]SpotSymbol](e, MethodSpotGetSymbols, map[string]interface{}{})
				if err != nil {
					return nil, err
				}
				for i := range items {
					market := parseSpotSymbol(e, &items[i])
					result[market.Symbol] = market
				}
			}
			for _, pt := range e.productTypes(mt, []string{"USDT", "USDC"}) {
				items, err := request[[]Contract](e, MethodMixGetContracts, map[string]interface{}{"productType": pt})
				if err != nil {
					return nil, err
				}
				for i := range items {
					market := parseContract(e, &items[i], pt)
					result[market.Symbol] = market
				}
			}
		}
		return result, nil
	}
}

// applyMarketFees lets the OptFees override of the user win over the rates reported per symbol.
func applyMarketFees(e *Bitget, market *banexg.Market) {
	if e.Fees == nil {
		return
	}
	fee := e.Fees.Main
	if market.Linear {
		fee = e.Fees.Linear
	} else if market.Inverse {
		fee = e.Fees.Inverse
	}
	if fee != nil && (fee.Taker > 0 || fee.Maker > 0) {
		market.Taker, market.Maker = fee.Taker, fee.Maker
	}
}

func parseSpotSymbol(e *Bitget, s *SpotSymbol) *banexg.Market {
	base, quote := e.SafeCurrencyCode(s.BaseCoin), e.SafeCurrencyCode(s.QuoteCoin)
	market := &banexg.Market{
		ID: s.Symbol, Symbol: base + "/" + quote,
		Base: base, Quote: quote, BaseID: s.BaseCoin, QuoteID: s.QuoteCoin,
		Type: banexg.MarketSpot, Spot: true, Active: s.Status == "online",
		Taker: parseFloat(s.TakerFeeRate), Maker: parseFloat(s.MakerFeeRate), FeeSide: "get",
		ContractSize: 1,
		Precision: &banexg.Precision{
			Price: parseFloat(s.PricePrecision), ModePrice: banexg.PrecModeDecimalPlace,
			Amount: parseFloat(s.QuantityPrecision), ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: &banexg.MarketLimits{
			Amount:   &banexg.LimitRange{Min: parseFloat(s.MinTradeAmount), Max: parseFloat(s.MaxTradeAmount)},
			Cost:     &banexg.LimitRange{Min: parseFloat(s.MinTradeUSDT), Max: parseFloat(s.MaxMarketOrderCost)},
			Leverage: &banexg.LimitRange{}, Price: &banexg.LimitRange{}, Market: &banexg.LimitRange{},
		},
		Created: parseInt(s.OpenTime),
		Info:    map[string]interface{}{"productType": ""},
	}
	applyMarketFees(e, market)
	return market
}

func parseContract(e *Bitget, c *Contract, productType string) *banexg.Market {
	mktType := marketTypeOfProduct(productType)
	settleID := c.QuoteCoin
	if mktType == banexg.MarketInverse {
		settleID = c.BaseCoin
	}
	if len(c.SupportMarginCoins) > 0 {
		settleID = c.SupportMarginCoins[0]
	}
	base, quote, settle := e.SafeCurrencyCode(c.BaseCoin), e.SafeCurrencyCode(c.QuoteCoin), e.SafeCurrencyCode(settleID)
	symbol := base + "/" + quote + ":" + settle
	isFuture := c.SymbolType == "delivery"
	expiry := int64(0)
	if isFuture {
		expiry = parseInt(c.DeliveryTime)
		if expiry > 0 {
			symbol += "-" + time.UnixMilli(expiry).UTC().Format("060102") // YYMMDD
		} else {
			symbol += "-" + c.Symbol
		}
	}
	priceTick := parseFloat(c.PriceEndStep + "e-" + c.PricePlace)
	market := &banexg.Market{
		ID: c.Symbol, Symbol: symbol, Base: base, Quote: quote, Settle: settle,
		BaseID: c.BaseCoin, QuoteID: c.QuoteCoin, SettleID: settleID,
		Type: mktType, Swap: !isFuture, Future: isFuture, Contract: true,
		Linear: mktType == banexg.MarketLinear, Inverse: mktType == banexg.MarketInverse,
		Active: c.SymbolStatus == "normal", Expiry: expiry, ContractSize: 1,
		Taker: parseFloat(c.TakerFeeRate), Maker: parseFloat(c.MakerFeeRate), FeeSide: "quote",
		Precision: &banexg.Precision{
			Price: priceTick, ModePrice: banexg.PrecModeTickSize,
			Amount: parseFloat(c.SizeMultiplier), ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: &banexg.MarketLimits{
			Amount:   &banexg.LimitRange{Min: parseFloat(c.MinTradeNum), Max: parseFloat(c.MaxOrderQty)},
			Market:   &banexg.LimitRange{Max: parseFloat(c.MaxMarketOrderQty)},
			Leverage: &banexg.LimitRange{Min: parseFloat(c.MinLever), Max: parseFloat(c.MaxLever)},
			Cost:     &banexg.LimitRange{Min: parseFloat(c.MinTradeUSDT)},
			Price:    &banexg.LimitRange{},
		},
		Created: parseInt(c.LaunchTime),
		Info:    map[string]interface{}{"productType": productType},
	}
	applyMarketFees(e, market)
	return market
}
