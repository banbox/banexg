package bitget

import (
	"encoding/json"
	"strconv"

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
	return nil
}

// signPayload builds the string to sign: timestamp + METHOD + requestPath + ?query + body.
func signPayload(timestamp, method, requestPath, query, body string) string {
	if query != "" {
		requestPath += "?" + query
	}
	return timestamp + method + requestPath + body
}

// auth is Exchange.Auth: it signs private requests.
func (e *Bitget) auth(r *banexg.Req) *errs.Error {
	r.Header.Del("Accept")
	if r.Api.Method == "POST" {
		r.Header.Set("Content-Type", "application/json")
	}
	if e.Hosts.TestNet {
		// demo trading shares the production REST host and is selected by this header
		r.Header.Set("paptrading", "1")
	}
	if r.Creds == nil {
		return nil
	}
	timestamp := strconv.FormatInt(r.TS, 10)
	payload := signPayload(timestamp, r.Api.Method, "/api/v2/"+r.Api.Path, r.Query, r.Body)
	sign, err := utils.Signature(payload, r.Creds.Secret, "hmac", "sha256", "base64")
	if err != nil {
		return err
	}
	r.Header.Set("ACCESS-KEY", r.Creds.ApiKey)
	r.Header.Set("ACCESS-SIGN", sign)
	r.Header.Set("ACCESS-TIMESTAMP", timestamp)
	r.Header.Set("ACCESS-PASSPHRASE", r.Creds.Password)
	r.Header.Set("locale", "en-US")
	return nil
}

// unwrap is Exchange.Unwrap: the "data" payload of a successful response.
func unwrap(_ *banexg.Entry, content string) (string, *errs.Error) {
	var rsp struct {
		Code string          `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(content), &rsp); err != nil {
		return "", errs.New(errs.CodeUnmarshalFail, err)
	}
	if rsp.Code != successCode {
		return "", newBitgetError(rsp.Code, rsp.Msg)
	}
	return string(rsp.Data), nil
}

// request calls an endpoint and decodes the payload of a successful response.
func request[T any](e *Bitget, method string, params map[string]interface{}) (T, *errs.Error) {
	var res T
	data, err := e.RequestData(method, method, params)
	if err == nil && len(data) > 0 {
		if err_ := utils.UnmarshalString(string(data), &res, utils.JsonNumDefault); err_ != nil {
			err = errs.New(errs.CodeUnmarshalFail, err_)
		}
	}
	return res, err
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
		Taker: utils.StrToFloat(s.TakerFeeRate), Maker: utils.StrToFloat(s.MakerFeeRate), FeeSide: "get",
		ContractSize: 1,
		Precision: &banexg.Precision{
			Price: utils.StrToFloat(s.PricePrecision), ModePrice: banexg.PrecModeDecimalPlace,
			Amount: utils.StrToFloat(s.QuantityPrecision), ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: utils.StrToFloat(s.MinTradeAmount), Max: utils.StrToFloat(s.MaxTradeAmount)},
			Cost:   banexg.LimitRange{Min: utils.StrToFloat(s.MinTradeUSDT), Max: utils.StrToFloat(s.MaxMarketOrderCost)},
			Market: banexg.LimitRange{},
		},
		Created: parseInt(s.OpenTime),
		Ext:     marketExt{},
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
			symbol += "-" + utils.YMD(expiry, "", false) // YYMMDD
		} else {
			symbol += "-" + c.Symbol
		}
	}
	priceTick := utils.StrToFloat(c.PriceEndStep + "e-" + c.PricePlace)
	market := &banexg.Market{
		ID: c.Symbol, Symbol: symbol, Base: base, Quote: quote, Settle: settle,
		BaseID: c.BaseCoin, QuoteID: c.QuoteCoin, SettleID: settleID,
		Type: mktType, Swap: !isFuture, Future: isFuture, Contract: true,
		Linear: mktType == banexg.MarketLinear, Inverse: mktType == banexg.MarketInverse,
		Active: c.SymbolStatus == "normal", Expiry: expiry, ContractSize: 1,
		Taker: utils.StrToFloat(c.TakerFeeRate), Maker: utils.StrToFloat(c.MakerFeeRate), FeeSide: "quote",
		Precision: &banexg.Precision{
			Price: priceTick, ModePrice: banexg.PrecModeTickSize,
			Amount: utils.StrToFloat(c.SizeMultiplier), ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: utils.StrToFloat(c.MinTradeNum), Max: utils.StrToFloat(c.MaxOrderQty)},
			Market:   banexg.LimitRange{Max: utils.StrToFloat(c.MaxMarketOrderQty)},
			Leverage: banexg.LimitRange{Min: utils.StrToFloat(c.MinLever), Max: utils.StrToFloat(c.MaxLever)},
			Cost:     banexg.LimitRange{Min: utils.StrToFloat(c.MinTradeUSDT)},
		},
		Created: parseInt(c.LaunchTime),
		Ext:     marketExt{productType: productType},
	}
	applyMarketFees(e, market)
	return market
}
