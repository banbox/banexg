package kraken

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Kraken) Init() *errs.Error {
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

func failReq(err *errs.Error, private bool) *banexg.HttpReq {
	return &banexg.HttpReq{Error: err, Private: private}
}

// makeSign routes by api.Host: Spot (nonce in the form body, API-Key/API-Sign headers) or
// Futures (APIKey/Nonce/Authent headers; GET query, POST/PUT form body).
func makeSign(e *Kraken) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		accID := e.PopAccName(params)
		private := api.Auth
		if e.GetHost(api.Host) == "" {
			return failReq(errs.NewMsg(errs.CodeSandboxNotSupport, "kraken %s has no test environment", api.Host), private)
		}
		if err := e.CheckRiskyAllowed(api, accID); err != nil {
			return failReq(err, private)
		}
		reqUrl, err := utils.FillPath(api.Url, params)
		if err != nil {
			return failReq(err, private)
		}
		headers := http.Header{}
		headers.Set("Accept", "application/json")
		if !private {
			if q := encodeParams(params); q != "" {
				reqUrl += "?" + q
			}
			return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: api.Method, Headers: headers}
		}
		parsed, err_ := url.Parse(reqUrl)
		if err_ != nil {
			return failReq(errs.New(errs.CodeInvalidRequest, err_), true)
		}
		req := &banexg.HttpReq{Method: api.Method, Headers: headers, Private: true}
		if api.Host == HostFutures {
			accID, apiKey, secret, err := e.futCreds(accID)
			if err != nil {
				return failReq(err, true)
			}
			nonce := strconv.FormatInt(e.nextNonce(), 10)
			data := encodeParams(params)
			sign, err := signFutures(secret, parsed.EscapedPath(), nonce, data)
			if err != nil {
				return failReq(err, true)
			}
			if api.Method != "POST" { // GET and PUT carry their parameters in the query string
				if data != "" {
					reqUrl += "?" + data
				}
			} else {
				req.Body = data
				headers.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			headers.Set("APIKey", apiKey)
			headers.Set("Nonce", nonce)
			headers.Set("Authent", sign)
			req.AccName, req.Url = accID, reqUrl
			return req
		}
		accID, creds, err := e.GetAccountCreds(accID)
		if err != nil {
			return failReq(err, true)
		}
		nonce := strconv.FormatInt(e.nextNonce(), 10)
		params["nonce"] = nonce
		body := encodeParams(params)
		sign, err := signSpot(creds.Secret, parsed.EscapedPath(), nonce, body)
		if err != nil {
			return failReq(err, true)
		}
		headers.Set("Content-Type", "application/x-www-form-urlencoded")
		headers.Set("API-Key", creds.ApiKey)
		headers.Set("API-Sign", sign)
		req.AccName, req.Url, req.Body = accID, reqUrl, body
		return req
	}
}

// unwrap returns the payload: the `result` of Spot responses, or the whole body of Futures responses.
// API-level errors (HTTP 200 with an error field) are mapped here.
func unwrap(api *banexg.Entry, content string) (string, *errs.Error) {
	if api.Host == HostFutures {
		var env futEnvelope
		if err := json.Unmarshal([]byte(content), &env); err != nil {
			return "", errs.New(errs.CodeUnmarshalFail, err)
		}
		if env.Result == "error" || env.Error != "" {
			return "", mapFutError(env.Error)
		}
		return content, nil
	}
	var env spotEnvelope
	if err := json.Unmarshal([]byte(content), &env); err != nil {
		return "", errs.New(errs.CodeUnmarshalFail, err)
	}
	if len(env.Error) > 0 {
		return "", mapSpotError(env.Error)
	}
	return string(env.Result), nil
}

func requestTo[T any](e *Kraken, caller, method string, params map[string]interface{}) (*T, *errs.Error) {
	raw, err := e.RequestData(caller, method, params)
	if err != nil {
		return nil, err
	}
	var out T
	return &out, utils.UnmarshalTo(raw, &out)
}

func makeFetchMarkets(e *Kraken) banexg.FuncFetchMarkets {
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
				raw, err := e.RequestData("FetchMarkets", MethodSpotAssetPairs, nil)
				if err != nil {
					return nil, err
				}
				pairs, infos, err := decodeMap[AssetPair](raw)
				if err != nil {
					return nil, err
				}
				for key, p := range pairs {
					if m := parseSpotPair(e, key, p); m != nil {
						m.Info = infos[key]
						result[m.Symbol] = m
					}
				}
			case banexg.MarketLinear:
				var rsp struct {
					Instruments []json.RawMessage `json:"instruments"`
				}
				raw, err := e.RequestData("FetchMarkets", MethodFutInstruments, nil)
				if err != nil {
					return nil, err
				}
				if err = utils.UnmarshalTo(raw, &rsp); err != nil {
					return nil, err
				}
				for _, row := range rsp.Instruments {
					var inst Instrument
					if err = utils.UnmarshalTo(row, &inst); err != nil {
						return nil, err
					}
					if m := parseInstrument(&inst); m != nil {
						_ = json.Unmarshal(row, &m.Info)
						result[m.Symbol] = m
					}
				}
			}
		}
		return result, nil
	}
}

func parseSpotPair(e *Kraken, key string, p *AssetPair) *banexg.Market {
	if strings.HasSuffix(key, ".d") || p.Base == "" || p.Quote == "" {
		return nil // ".d" pairs are dark pool duplicates
	}
	base, quote := codeOf(p.Base), codeOf(p.Quote)
	taker, maker := e.Fees.Main.Taker, e.Fees.Main.Maker
	if len(p.Fees) > 0 && len(p.Fees[0]) > 1 {
		taker = float64(p.Fees[0][1]) / 100
	}
	if len(p.FeesMaker) > 0 && len(p.FeesMaker[0]) > 1 {
		maker = float64(p.FeesMaker[0][1]) / 100
	}
	tick := float64(p.TickSize)
	if tick <= 0 {
		tick = math.Pow10(-p.PairDecimals)
	}
	return &banexg.Market{
		ID:      key,
		Symbol:  base + "/" + quote,
		Base:    base,
		Quote:   quote,
		BaseID:  p.Base,
		QuoteID: p.Quote,
		Type:    banexg.MarketSpot,
		Spot:    true,
		Margin:  len(p.LeverageBuy) > 0,
		Active:  p.Status == "online",
		Taker:   taker,
		Maker:   maker,
		FeeSide: "quote",
		Precision: &banexg.Precision{
			Price:      tick,
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     float64(p.LotDecimals),
			ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: float64(p.Ordermin)},
			Cost:   banexg.LimitRange{Min: float64(p.Costmin)},
		},
	}
}

// parseInstrument builds a linear market from a flexible futures instrument (PF_ perpetual, FF_ dated).
// Amounts are base units (contractSize 1); the amount step is 10^-contractValueTradePrecision.
func parseInstrument(inst *Instrument) *banexg.Market {
	if inst.Type != "flexible_futures" {
		return nil // inverse/vanilla (PI_/FI_) instruments are not listed by the API any more
	}
	base, quote := codeOf(inst.Base), codeOf(inst.Quote)
	id := strings.ToUpper(inst.Symbol)
	perp := strings.HasPrefix(id, "PF_")
	symbol := base + "/" + quote + ":" + quote
	var expiry int64
	if !perp {
		expiry = utils.ParseTimeMs(inst.LastTradingTime)
		symbol += "-" + utils.YMD(expiry, "", false)
	}
	cs := float64(inst.ContractSize)
	if cs <= 0 {
		cs = 1
	}
	step := math.Pow10(-int(inst.ContractValueTradePrecision))
	m := &banexg.Market{
		ID:           id,
		Symbol:       symbol,
		Base:         base,
		Quote:        quote,
		Settle:       quote,
		BaseID:       inst.Base,
		QuoteID:      inst.Quote,
		SettleID:     inst.Quote,
		Type:         banexg.MarketLinear,
		Swap:         perp,
		Future:       !perp,
		Contract:     true,
		Linear:       true,
		ContractSize: cs,
		Expiry:       expiry,
		Active:       inst.Tradeable && !inst.Suspended && !inst.IsExpired,
		Taker:        0.0005,
		Maker:        0.0002,
		FeeSide:      "quote",
		Created:      utils.ParseTimeMs(inst.OpeningDate),
		Precision: &banexg.Precision{
			Price:      float64(inst.TickSize),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     step,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: step},
		},
	}
	if !perp {
		m.ExpiryDatetime = time.UnixMilli(expiry).UTC().Format(time.RFC3339)
	}
	return m
}
