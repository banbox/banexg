package okx

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *OKX) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = banexg.DefaultCareMarkets()
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapOKXHTTPError
	return nil
}

func makeAuth(e *OKX) banexg.FuncAuth {
	return func(r *banexg.Req) *errs.Error {
		r.Header.Del("Accept") // the default request headers carry it
		if e.Hosts.TestNet {
			// Demo Trading shares the production REST host and is selected by this header
			r.Header.Set("x-simulated-trading", "1")
		}
		if r.Creds == nil {
			return nil
		}
		if r.Body != "" && r.Api.Path == "trade/cancel-algos" {
			r.Body, _ = utils.MarshalString([]map[string]interface{}{r.Params})
		}
		timestamp := time.UnixMilli(r.TS).UTC().Format("2006-01-02T15:04:05.000Z")
		requestPath := "/api/v5/" + r.Api.Path
		if r.Query != "" {
			requestPath += "?" + r.Query
		}
		sign, err := utils.Signature(timestamp+r.Api.Method+requestPath+r.Body, r.Creds.Secret, "hmac", "sha256", "base64")
		if err != nil {
			return err
		}
		r.Header.Set("OK-ACCESS-KEY", r.Creds.ApiKey)
		r.Header.Set("OK-ACCESS-SIGN", sign)
		r.Header.Set("OK-ACCESS-TIMESTAMP", timestamp)
		r.Header.Set("OK-ACCESS-PASSPHRASE", r.Creds.Password)
		if r.Api.Method == http.MethodPost {
			r.Header.Set("Content-Type", "application/json")
		}
		return nil
	}
}

// unwrap checks the OKX envelope and returns its data.
func unwrap(_ *banexg.Entry, content string) (string, *errs.Error) {
	var rsp struct {
		Code string          `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := utils.UnmarshalString(content, &rsp, utils.JsonNumDefault); err != nil {
		return "", errs.New(errs.CodeUnmarshalFail, err)
	}
	if rsp.Code != "0" {
		if code, msg := extractDetailError(content); msg != "" {
			return "", newOKXError(code, msg)
		}
		return "", newOKXError(rsp.Code, rsp.Msg)
	}
	return cmp.Or(string(rsp.Data), "null"), nil
}

// requestRetry calls an endpoint and decodes the envelope data as T.
func requestRetry[T any](e *OKX, api string, params map[string]interface{}, tryNum int) *banexg.ApiRes[T] {
	noCache := utils.PopMapVal(params, banexg.ParamNoCache, false)
	res_ := e.RequestApiRetryAdv(context.Background(), api, params, tryNum, !noCache, true)
	res := &banexg.ApiRes[T]{HttpRes: res_}
	if res.Error == nil {
		if err := utils.UnmarshalString(res.Data, &res.Result, utils.JsonNumDefault); err != nil {
			res.Error = errs.New(errs.CodeUnmarshalFail, err)
		}
	}
	return res
}

// extractDetailError extracts detailed error from OKX response's data[0].sCode/sMsg
func extractDetailError(content string) (string, string) {
	var resp struct {
		Data []struct {
			SCode string `json:"sCode"`
			SMsg  string `json:"sMsg"`
		} `json:"data"`
	}
	if utils.UnmarshalString(content, &resp, utils.JsonNumDefault) == nil {
		if len(resp.Data) > 0 && resp.Data[0].SMsg != "" {
			return resp.Data[0].SCode, resp.Data[0].SMsg
		}
	}
	return "", ""
}

func makeFetchMarkets(e *OKX) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		if len(marketTypes) == 0 {
			return result, nil
		}
		instTypes := collectInstTypes(marketTypes)
		tryNum := e.GetRetryNum("FetchMarkets", 1)
		for _, instType := range instTypes {
			// OKX only lists OPTION instruments per underlying
			ulys := []string{""}
			if instType == InstTypeOption {
				res := requestRetry[[][]string](e, MethodPublicGetUnderlying, map[string]interface{}{"instType": instType}, tryNum)
				if res.Error != nil {
					return nil, res.Error
				}
				ulys = nil
				for _, row := range res.Result {
					ulys = append(ulys, row...)
				}
			}
			for _, uly := range ulys {
				args := map[string]interface{}{"instType": instType}
				if uly != "" {
					args[FldUly] = uly
				}
				res := requestRetry[[]Instrument](e, MethodPublicGetInstruments, args, tryNum)
				if res.Error != nil {
					return nil, res.Error
				}
				for _, inst := range res.Result {
					market := parseInstrument(e, &inst)
					applyMarketFees(e, market)
					result[market.Symbol] = market
				}
			}
		}
		return result, nil
	}
}

func collectInstTypes(marketTypes []string) []string {
	seen := make(map[string]struct{})
	for _, mkt := range marketTypes {
		if instType := marketToInstType[mkt]; instType != "" {
			seen[instType] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func applyMarketFees(e *OKX, market *banexg.Market) {
	if market == nil || e.Fees == nil {
		return
	}
	if market.Spot || market.Margin {
		if e.Fees.Main != nil {
			market.Taker = e.Fees.Main.Taker
			market.Maker = e.Fees.Main.Maker
			market.FeeSide = e.Fees.Main.FeeSide
		}
		return
	}
	if market.Contract {
		fee := e.Fees.Linear
		if market.Inverse && e.Fees.Inverse != nil {
			fee = e.Fees.Inverse
		}
		if fee != nil {
			market.Taker = fee.Taker
			market.Maker = fee.Maker
			market.FeeSide = fee.FeeSide
		}
	}
}

var optionTypes = map[string]string{"C": "call", "P": "put"}

func parseInstrument(e *OKX, inst *Instrument) *banexg.Market {
	tickSz := parseFloat(inst.TickSz)
	lotSz := parseFloat(inst.LotSz)
	minSz := parseFloat(inst.MinSz)
	ctVal := parseFloat(inst.CtVal)
	if ctMult := parseFloat(inst.CtMult); ctMult > 0 { // one contract is ctVal x ctMult (BTC options: 1 x 0.01 BTC)
		ctVal = math.Round(ctVal*ctMult*1e10) / 1e10
	}
	created := parseInt(inst.ListTime)

	mktType := parseMarketType(inst.InstType, inst.CtType)
	isSwap := inst.InstType == InstTypeSwap
	isFuture := inst.InstType == InstTypeFutures
	isOption := inst.InstType == InstTypeOption
	isSpot := inst.InstType == InstTypeSpot
	isMargin := inst.InstType == InstTypeMargin
	symbol := inst.InstId
	if e != nil {
		if mktType == banexg.MarketOption {
			// options have no baseCcy/quoteCcy: take them from the family, e.g. BTC-USD or BTC-USD_UM
			base, quote := e.SafeCurrencyCode(inst.BaseCcy), e.SafeCurrencyCode(inst.QuoteCcy)
			fam := strings.Split(strings.Split(cmp.Or(inst.InstFamily, inst.Uly), "_")[0], "-")
			if base == "" && len(fam) >= 2 {
				base, quote = e.SafeCurrencyCode(fam[0]), e.SafeCurrencyCode(fam[1])
			}
			if base != "" {
				symbol = base
				if quote != "" {
					symbol = base + "/" + quote
				}
			}
			settle := e.SafeCurrencyCode(inst.SettleCcy)
			if settle == "" {
				settle = inst.SettleCcy
			}
			if settle != "" && symbol != "" {
				symbol = symbol + ":" + settle
			}
			parts := strings.Split(inst.InstId, "-")
			expTime := parseInt(inst.ExpTime)
			if expTime > 0 {
				symbol = symbol + "-" + utils.YMD(expTime, "", false)
			} else if len(parts) >= 3 {
				symbol = symbol + "-" + parts[2]
			}
			if len(parts) >= 4 {
				symbol = symbol + "-" + parts[3]
			}
			if len(parts) >= 5 {
				symbol = symbol + "-" + parts[4]
			}
		} else if mktType == banexg.MarketLinear || mktType == banexg.MarketInverse {
			base := e.SafeCurrencyCode(inst.BaseCcy)
			quote := e.SafeCurrencyCode(inst.QuoteCcy)
			// For derivatives, OKX may not set baseCcy/quoteCcy; parse from instFamily or uly instead
			if base == "" || quote == "" {
				familyOrUly := inst.InstFamily
				if familyOrUly == "" {
					familyOrUly = inst.Uly
				}
				if familyOrUly != "" {
					parts := strings.Split(familyOrUly, "-")
					if len(parts) >= 2 {
						if base == "" {
							base = e.SafeCurrencyCode(parts[0])
						}
						if quote == "" {
							quote = e.SafeCurrencyCode(parts[1])
						}
					}
				}
			}
			if base != "" {
				symbol = base
				if quote != "" {
					symbol = base + "/" + quote
				}
			}
			settle := e.SafeCurrencyCode(inst.SettleCcy)
			if settle == "" {
				settle = inst.SettleCcy
			}
			if settle != "" && symbol != "" {
				symbol = symbol + ":" + settle
			}
			// For futures (not perpetual swaps), append the expiry date
			if isFuture && inst.InstId != "" {
				parts := strings.Split(inst.InstId, "-")
				if len(parts) >= 3 {
					expTime := parseInt(inst.ExpTime)
					if expTime > 0 {
						symbol = symbol + "-" + utils.YMD(expTime, "", false)
					} else {
						symbol = symbol + "-" + parts[2]
					}
				}
			}
		} else if isSpot || isMargin {
			base := e.SafeCurrencyCode(inst.BaseCcy)
			quote := e.SafeCurrencyCode(inst.QuoteCcy)
			if base != "" && quote != "" {
				symbol = base + "/" + quote
			}
		}
	}

	// OKX leaves baseCcy/quoteCcy empty for derivatives, so take the codes from the unified symbol
	baseCode, quoteCode, settleCode := inst.BaseCcy, inst.QuoteCcy, inst.SettleCcy
	if base, rest, ok := strings.Cut(symbol, "/"); ok {
		quote, settle, _ := strings.Cut(rest, ":")
		settle, _, _ = strings.Cut(settle, "-")
		baseCode, quoteCode = base, quote
		if settle != "" {
			settleCode = settle
		}
	}

	var info map[string]interface{}
	if isOption {
		info = map[string]interface{}{FldInstFamily: cmp.Or(inst.InstFamily, inst.Uly)}
	}
	if len(inst.TradeQuoteCcyList) > 0 {
		ccyMap := make(map[string]bool, len(inst.TradeQuoteCcyList))
		for _, ccy := range inst.TradeQuoteCcyList {
			ccyMap[ccy] = true
		}
		if info == nil {
			info = map[string]interface{}{}
		}
		info["tradeQuoteCcyList"] = ccyMap
	}
	market := &banexg.Market{
		ID:           inst.InstId,
		Symbol:       symbol,
		Base:         baseCode,
		Quote:        quoteCode,
		Settle:       settleCode,
		Type:         mktType,
		Spot:         isSpot,
		Margin:       isMargin,
		Swap:         isSwap,
		Future:       isFuture,
		Option:       isOption,
		Contract:     isSwap || isFuture || isOption,
		Linear:       inst.CtType == "linear",
		Inverse:      inst.CtType == "inverse",
		ContractSize: ctVal,
		Precision: &banexg.Precision{
			Price:      tickSz,
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     lotSz,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: minSz},
		},
		Active:  inst.State == "live" || inst.State == "post_only",
		Created: created,
		Info:    banexg.InfoOf(info),
	}
	if isFuture || isOption {
		if market.Expiry = parseInt(inst.ExpTime); market.Expiry > 0 {
			market.ExpiryDatetime = utils.ISO8601(market.Expiry)
		}
	}
	if isOption {
		market.Strike = parseFloat(inst.Stk)
		market.OptionType = optionTypes[inst.OptType]
		market.Exercise = banexg.ExerciseEuropean // OKX options are European style and cash settled
		market.Rules = &banexg.TradeRules{Delivery: banexg.DeliveryCash}
		market.Underlying = cmp.Or(inst.Uly, inst.InstFamily)
	}
	if scaledByCtVal(market) { // lotSz/minSz count contracts: step and minimum in base units like every amount
		market.Precision.Amount = contractsToCoins(market, lotSz)
		market.Limits.Amount.Min = contractsToCoins(market, minSz)
	}
	return market
}
