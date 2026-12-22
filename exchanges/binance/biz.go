package binance

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	neturl "net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// Binance may return a Retry-After of nearly an hour for a temporary IP ban.
// Keep the retry budget comfortably longer than that server-controlled wait.
var fetchOHLCVTimeout = 2 * time.Hour

func fetchOHLCVContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), fetchOHLCVTimeout)
}

var secretApis = map[string]bool{
	"private":         true,
	"eapiPrivate":     true,
	"sapiV2":          true,
	"sapiV3":          true,
	"sapiV4":          true,
	HostDApiPrivate:   true,
	HostDApiPrivateV2: true,
	"fapiPrivate":     true,
	"fapiPrivateV2":   true,
	"papi":            true,
}

func (e *Binance) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	utils.SetFieldBy(&e.RecvWindow, e.Options, banexg.OptRecvWindow, 30000)
	if e.CareMarkets == nil || len(e.CareMarkets) == 0 {
		e.CareMarkets = banexg.DefaultCareMarkets()
	}
	e.streamIndex = -1
	e.streamLimits = map[string]int{
		banexg.MarketSpot:    50,
		banexg.MarketMargin:  50,
		banexg.MarketLinear:  50,
		banexg.MarketInverse: 50,
		banexg.MarketOption:  50,
	}
	e.streamBySubHash = map[string]string{}
	e.wsRequestId = map[string]int{}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.regReplayHandles()
	e.CalcRateLimiterCost = makeCalcRateLimiterCost(e)
	e.MapApiError = mapBinanceError
	return nil
}

// signBinance signs text with the account secret: HMAC keys give hex, RSA/Ed25519 keys give url-encoded base64
func signBinance(secret, text string) (string, *errs.Error) {
	method, hash := "hmac", "sha256"
	switch utils.DetectPemKeyType(secret) {
	case "rsa":
		method, hash = "rsa", "sha256"
	case "ed25519":
		method, hash = "eddsa", "ed25519"
	}
	return utils.Signature(text, secret, method, hash, "hex")
}

// prepareApis marks the private endpoints, and the trading (Risky) ones by path; other non-GET ones are Safe.
func prepareApis(apis map[string]*banexg.Entry) {
	riskyPaths := []string{
		"order", "leverage", "margintype", "positionmargin", "positionside",
		"transfer", "withdraw", "loan", "repay", "cancel", "multiassetsmargin", "convert/acceptquote",
	}
	for _, api := range apis {
		path := api.Path
		api.Auth = path == "historicalTrades" || path == "listenKey" || path == "margin/listen-key" ||
			secretApis[api.Host] || api.Host == HostSApi && path != "system/status"
		if api.Method != http.MethodGet {
			lower := strings.ToLower(path)
			api.Risky = slices.ContainsFunc(riskyPaths, func(p string) bool { return strings.Contains(lower, p) })
			api.Safe = !api.Risky
		}
	}
}

// split hands the params of signed endpoints to auth, everything else is sent as query.
func split(api *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	// ParamSettleCoins is introduced for bybit; binance APIs do not support it.
	delete(params, banexg.ParamSettleCoins)
	if api.Auth && api.Path != "historicalTrades" {
		return nil, params
	}
	return params, nil
}

func makeAuth(e *Binance) banexg.FuncAuth {
	return func(r *banexg.Req) *errs.Error {
		r.Header.Del("Accept") // the default request headers carry it
		if r.Creds == nil {
			return nil
		}
		r.Header.Set("X-MBX-APIKEY", r.Creds.ApiKey)
		path, method := r.Api.Path, r.Api.Method
		if path == "historicalTrades" {
			return nil // api key only
		}
		r.Header.Del("Content-Type")
		r.Body = ""
		const formType = "application/x-www-form-urlencoded"
		if path == "listenKey" || path == "margin/listen-key" {
			//v1 special case for userDataStream
			r.Header.Set("Content-Type", formType)
			if method != http.MethodGet {
				r.Body = utils.UrlEncodeMap(r.Params, true)
			}
			return nil
		}
		params := map[string]interface{}{"timestamp": r.TS}
		maps.Copy(params, r.Params)
		if e.RecvWindow > 0 {
			params["recvWindow"] = e.RecvWindow
		}
		// Binance verifies signatures over the percent-encoded payload, so the signed text must be the encoded one
		query := utils.UrlEncodeMap(params, true)
		if method == http.MethodDelete && path == "batchOrders" {
			for key, name := range map[string]string{ParamOrderIds: "orderidlist", ParamOrigClientOrderIDs: "origclientorderidlist"} {
				if ids, ok := params[key].([]string); ok {
					query += "&" + name + "=" + neturl.QueryEscape("["+strings.Join(ids, ",")+"]")
				}
			}
		}
		sign, err := signBinance(r.Creds.Secret, query)
		if err != nil {
			return err
		}
		query += "&signature=" + sign
		if method == http.MethodGet || method == http.MethodDelete {
			r.Query = query
		} else {
			r.Body = query
			r.Header.Set("Content-Type", formType)
		}
		return nil
	}
}

/*
fetches all available currencies on an exchange
:see: https://binance-docs.github.io/apidocs/spot/en/#all-coins-39-information-user_data
:param dict [params]: extra parameters specific to the exchange API endpoint
:returns dict: an associative dictionary of currencies
*/
func makeFetchCurr(e *Binance) banexg.FuncFetchCurr {
	return func(params map[string]interface{}) (banexg.CurrencyMap, *errs.Error) {
		if e.Hosts.TestNet {
			//sandbox/testnet does not support sapi endpoints
			return nil, errs.NewMsg(errs.CodeSandboxNotSupport, "sandbox api not support")
		}
		tryNum := e.GetRetryNum("FetchCurr", 1)
		if params == nil {
			params = map[string]interface{}{banexg.ParamAccount: ":first"}
		} else if params[banexg.ParamAccount] == nil || params[banexg.ParamAccount] == "" {
			params[banexg.ParamAccount] = ":first"
		}
		res := e.RequestApiRetry(context.Background(), MethodSapiGetCapitalConfigGetall, params, tryNum)
		if res.Error != nil {
			return nil, res.Error
		}
		if !strings.HasPrefix(res.Content, "[") {
			return nil, errs.NewMsg(errs.CodeInvalidResponse, "FetchCurrencies api fail: %s", res.Content)
		}
		var currList []*BnbCurrency
		currArr, err := utils.UnmarshalStringMapArr(res.Content, &currList)
		if err != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err)
		}
		var result = make(banexg.CurrencyMap)
		for ic, item := range currList {
			isWithDraw, isDeposit := false, false
			raw := currArr[ic]
			var curr = banexg.Currency{
				ID:       item.Coin,
				Name:     item.Name,
				Code:     item.Coin,
				Networks: make([]*banexg.ChainNetwork, len(item.NetworkList)),
				Fee:      -1,
				Fees:     make(map[string]float64),
				Info:     raw,
			}
			var netRaws struct {
				Nets []json.RawMessage `json:"networkList"`
			}
			_ = raw.Decode(&netRaws)
			for i, net := range item.NetworkList {
				if !isWithDraw && net.WithdrawEnable {
					isWithDraw = true
				}
				if !isDeposit && net.DepositEnable {
					isDeposit = true
				}
				withDrawFee, err := strconv.ParseFloat(net.WithdrawFee, 64)
				if err == nil {
					curr.Fees[net.Network] = withDrawFee
					if net.IsDefault || curr.Fee == -1 {
						curr.Fee = withDrawFee
					}
				}
				precisionTick := utils.PrecisionFromString(net.WithdrawIntegerMultiple)
				if precisionTick != 0 {
					curr.Precision = precisionTick
					curr.PrecMode = banexg.PrecModeTickSize
				}
				curr.Networks[i] = &banexg.ChainNetwork{
					ID:        net.Network,
					Network:   net.Network,
					Name:      net.Name,
					Active:    net.DepositEnable || net.WithdrawEnable,
					Fee:       withDrawFee,
					Precision: precisionTick,
					Deposit:   net.DepositEnable,
					Withdraw:  net.WithdrawEnable,
					Info:      banexg.NewInfo(netRaws.Nets[i]),
				}
			}
			curr.Active = isDeposit && isWithDraw && item.Trading
			curr.Deposit = isDeposit
			curr.Withdraw = isWithDraw
			if curr.Fee == -1 {
				curr.Fee = 0
			}
			result[item.Coin] = &curr
		}
		return result, nil
	}
}

func makeGetRetryWait(e *Binance) func(e *errs.Error) int {
	return func(err *errs.Error) int {
		//https://binance-docs.github.io/apidocs/futures/cn/#rest
		if err == nil || err.Code <= 500 {
			// 无需重试
			return -1
		}
		msg := err.Message()
		if err.Code/100 == 5 && strings.Contains(msg, "Request occur unknown error") {
			return 2
		}
		if err.Code == 503 {
			if strings.Contains(msg, "Service Unavailable") {
				return 3
			} else if strings.Contains(msg, "Please try again") {
				// 立即重试
				return 1
			}
		}
		return -1
	}
}

var marketApiMap = map[string]string{
	banexg.MarketSpot:    MethodPublicGetExchangeInfo,
	banexg.MarketLinear:  MethodFapiPublicGetExchangeInfo,
	banexg.MarketInverse: MethodDapiPublicGetExchangeInfo,
	banexg.MarketOption:  MethodEapiPublicGetExchangeInfo,
}

func (e *Binance) mapMarket(mar *BnbMarket, info *banexg.Info) *banexg.Market {
	isSwap, isFuture, isOption := false, false, false
	var symParts = strings.Split(mar.Symbol, "-")
	var baseId = mar.BaseAsset
	if baseId == "" && mar.Underlying != "" {
		baseId = symParts[0] // option rows carry no baseAsset: BTC-261225-85000-C
	}
	var quoteId = mar.QuoteAsset
	var baseCode = e.SafeCurrency(baseId).Code
	var quote = e.SafeCurrency(quoteId).Code
	var symbol = fmt.Sprintf("%s/%s", baseCode, quote)
	var isContract = mar.ContractType != ""
	var expiry = max(mar.DeliveryDate, mar.ExpiryDate)
	var settleId = mar.MarginAsset
	if mar.ContractType == "PERPETUAL" || expiry == 4133404800000 {
		// Preserve announced perpetual delisting dates; only the venue's
		// open-ended delivery sentinel means there is no expiry.
		if expiry == 4133404800000 {
			expiry = 0
		}
		isSwap = true
	} else if mar.Underlying != "" {
		isContract = true
		isOption = true
		if settleId == "" {
			settleId = "USDT"
		}
	} else if expiry > 0 {
		isFuture = true
	}
	var settle = e.SafeCurrency(settleId).Code
	isSpot := !isContract
	contractSize := 0.0
	isLinear, isInverse := false, false
	fees := e.Fees.Main
	status := mar.Status
	if status == "" && mar.ContractStatus != "" {
		status = mar.ContractStatus
	}

	if isContract {
		if isSwap {
			symbol += ":" + settle
		} else if isFuture {
			symbol += ":" + settle + "-" + utils.YMD(expiry, "", false)
		} else if isOption {
			ymd := utils.YMD(expiry, "", false)
			last := "nil"
			if len(symParts) > 3 {
				last = symParts[3]
			}
			strike, _ := strconv.ParseFloat(mar.StrikePrice, 64)
			symbol = fmt.Sprintf("%s:%s-%s-%s-%s", symbol, settle, ymd, utils.FmtFloat(strike), last)
		}
		if mar.ContractSize != 0 {
			contractSize = float64(mar.ContractSize)
		} else if mar.Unit != 0 {
			contractSize = float64(mar.Unit)
		} else {
			contractSize = 1.0
		}
		isLinear = settle == quote
		isInverse = settle == baseCode
		if isLinear && e.Fees.Linear != nil {
			fees = e.Fees.Linear
		} else if !isLinear && e.Fees.Inverse != nil {
			fees = e.Fees.Inverse
		} else {
			fees = &banexg.TradeFee{}
		}
	}
	isActive := status == "TRADING"
	if isSpot {
		for _, pms := range mar.Permissions {
			if pms == "TRD_GRP_003" {
				isActive = false
				break
			}
		}
	}
	marketType := ""
	if isOption {
		marketType = banexg.MarketOption
	} else if isInverse {
		marketType = banexg.MarketInverse
	} else if isLinear {
		marketType = banexg.MarketLinear
	} else if isSpot {
		marketType = banexg.MarketSpot
	}
	strikePrice, _ := strconv.ParseFloat(mar.StrikePrice, 64)
	prec := mar.GetPrecision()
	limits := mar.GetMarketLimits(prec)
	var market = banexg.Market{
		ID:             mar.Symbol,
		LowercaseID:    strings.ToLower(mar.Symbol),
		Symbol:         symbol,
		Base:           baseCode,
		Quote:          quote,
		Settle:         settle,
		BaseID:         baseId,
		QuoteID:        quoteId,
		SettleID:       settleId,
		Type:           marketType,
		Spot:           isSpot,
		Margin:         isSpot && mar.IsMarginTradingAllowed,
		Swap:           isSwap,
		Future:         isFuture,
		Option:         isOption,
		Active:         isActive,
		Contract:       isContract,
		Linear:         isLinear,
		Inverse:        isInverse,
		Taker:          fees.Taker,
		Maker:          fees.Maker,
		ContractSize:   contractSize,
		Expiry:         expiry,
		ExpiryDatetime: utils.ISO8601(expiry),
		Strike:         strikePrice,
		OptionType:     strings.ToLower(mar.Side),
		Underlying:     mar.Underlying,
		Precision:      prec,
		Limits:         limits,
		Created:        mar.OnboardDate,
		Info:           info,
	}
	if isOption {
		market.Exercise = banexg.ExerciseEuropean // Binance options are European style and cash settled
		market.Rules = &banexg.TradeRules{Delivery: banexg.DeliveryCash}
	}
	return &market
}

/*
retrieves data on all markets for binance
:see: https://binance-docs.github.io/apidocs/spot/en/#exchange-information         # spot
:see: https://binance-docs.github.io/apidocs/futures/en/#exchange-information      # swap
:see: https://binance-docs.github.io/apidocs/delivery/en/#exchange-information     # future
:see: https://binance-docs.github.io/apidocs/voptions/en/#exchange-information     # option
:param dict [params]: extra parameters specific to the exchange API endpoint
:returns dict[]: an array of objects representing market data
*/
func makeFetchMarkets(e *Binance) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		var ctx = context.Background()
		var ch = make(chan *banexg.HttpRes)
		doReq := func(key string) {
			apiKey, ok := marketApiMap[key]
			if !ok {
				log.Error("unsupported market type", zap.String("key", key))
				ch <- &banexg.HttpRes{
					Error: errs.NewMsg(errs.CodeUnsupportMarket, "unsupported market type"),
				}
				return
			}
			tryNum := e.GetRetryNum("FetchMarkets", 1)
			rsp := e.RequestApiRetry(ctx, apiKey, params, tryNum)
			if rsp.Error == nil && rsp.IsCache {
				if _, err := marketPayloadRows(rsp.Content); err != nil {
					// a stored response without markets (a stub's reply, a truncated write) must not outlive its cache
					// ttl: fetch again and replace the stored file
					log.Warn("stored exchange info has no markets, refetch", zap.String("api", apiKey), zap.String("err", err.Short()))
					fresh := maps.Clone(params)
					if fresh == nil {
						fresh = map[string]interface{}{}
					}
					fresh[banexg.ParamNoCache] = true
					rsp = e.RequestApiRetry(ctx, apiKey, fresh, tryNum)
				}
			}
			ch <- rsp
		}
		watNum := 0
		for _, marketType := range marketTypes {
			if e.Hosts.TestNet && marketType == banexg.MarketOption {
				// option market not support in sandbox env
				continue
			}
			go doReq(marketType)
			watNum += 1
		}
		var err2 *errs.Error
		var result = make(banexg.MarketMap)
		for i := 0; i < watNum; i++ {
			rsp, ok := <-ch
			if !ok {
				break
			}
			if rsp.Error != nil {
				err2 = rsp.Error
				continue
			}
			rows, err := marketPayloadRows(rsp.Content)
			if err != nil {
				log.Error("bad exchange info", zap.String("url", rsp.Url), zap.String("err", err.Short()))
				err2 = err
				continue
			}
			bad := 0
			var firstBad error
			for _, raw := range rows {
				// one row the model cannot read must not drop the rest of the list
				var item BnbMarket
				if err := utils.Unmarshal(raw, &item, utils.JsonNumDefault); err != nil || item.Symbol == "" {
					if err == nil {
						err = fmt.Errorf("row without symbol")
					}
					if bad++; firstBad == nil {
						firstBad = err
					}
					continue
				}
				market := e.mapMarket(&item, banexg.NewInfo(raw))
				result[market.Symbol] = market
			}
			if bad > 0 {
				log.Warn("skip unreadable exchange info rows", zap.String("url", rsp.Url), zap.Int("bad", bad),
					zap.Int("total", len(rows)), zap.Error(firstBad))
			}
			if bad == len(rows) {
				err2 = errs.NewFull(errs.CodeInvalidData, firstBad, "no readable market in %s (%d rows)", rsp.Url, len(rows))
			}
		}
		if len(result) == 0 && err2 == nil && watNum > 0 {
			err2 = errs.NewMsg(errs.CodeInvalidData, "exchange info returned no markets")
		}
		return result, err2
	}
}

// marketPayloadRows lists the symbol rows of an exchangeInfo response (spot/futures: symbols, options:
// optionSymbols). A payload that is not JSON or carries no rows is an error: it is never an empty market list.
func marketPayloadRows(content string) ([]json.RawMessage, *errs.Error) {
	var list struct {
		Symbols       []json.RawMessage `json:"symbols"`
		OptionSymbols []json.RawMessage `json:"optionSymbols"`
	}
	if err := utils.UnmarshalString(content, &list, utils.JsonNumDefault); err != nil {
		return nil, errs.NewFull(errs.CodeUnmarshalFail, err, "decode exchange info fail")
	}
	rows := list.Symbols
	if len(list.OptionSymbols) > 0 { // options list under optionSymbols
		rows = list.OptionSymbols
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeInvalidData, "exchange info has no symbols (%d bytes)", len(content))
	}
	return rows, nil
}

func parseOptionOHLCV(rsp *banexg.HttpRes) ([]*banexg.Kline, *errs.Error) {
	var klines = make([]*BnbOptionKline, 0)
	err := utils.UnmarshalString(rsp.Content, &klines, utils.JsonNumDefault)
	if err != nil {
		return nil, errs.NewFull(errs.CodeUnmarshalFail, err, "decode option kline fail")
	}
	var res = make([]*banexg.Kline, len(klines))
	for i, bar := range klines {
		open, _ := strconv.ParseFloat(bar.Open, 64)
		high, _ := strconv.ParseFloat(bar.High, 64)
		low, _ := strconv.ParseFloat(bar.Low, 64)
		closeP, _ := strconv.ParseFloat(bar.Close, 64)
		volume, _ := strconv.ParseFloat(bar.Amount, 64)
		takerVolume, _ := strconv.ParseFloat(bar.TakerAmount, 64)
		res[i] = &banexg.Kline{
			Time:      bar.OpenTime,
			Open:      open,
			High:      high,
			Low:       low,
			Close:     closeP,
			Volume:    volume,
			BuyVolume: takerVolume,
		}
	}
	return res, nil
}

// parseBnbOHLCV parses klines; quoteMul scales bar[quoteIndex] into quote volume.
func parseBnbOHLCV(rsp *banexg.HttpRes, volIndex, buyVolIndex, quoteIndex int, quoteMul float64) ([]*banexg.Kline, *errs.Error) {
	var klines = make([][]interface{}, 0)
	err := utils.UnmarshalString(rsp.Content, &klines, utils.JsonNumAuto)
	if err != nil {
		return nil, errs.NewFull(errs.CodeUnmarshalFail, err, "parse bnb ohlcv fail")
	}
	if len(klines) == 0 {
		return nil, nil
	}
	var res = make([]*banexg.Kline, len(klines))
	for i, bar := range klines {
		barTime, _ := bar[0].(int64)
		openStr, _ := bar[1].(string)
		highStr, _ := bar[2].(string)
		lowStr, _ := bar[3].(string)
		closeStr, _ := bar[4].(string)
		volStr, _ := bar[volIndex].(string)
		buyVolStr, _ := bar[buyVolIndex].(string)
		// barTime, _ := strconv.ParseInt(timeText, 10, 64)
		open, _ := strconv.ParseFloat(openStr, 64)
		high, _ := strconv.ParseFloat(highStr, 64)
		low, _ := strconv.ParseFloat(lowStr, 64)
		closeP, _ := strconv.ParseFloat(closeStr, 64)
		volume, _ := strconv.ParseFloat(volStr, 64)
		buyVolume, _ := strconv.ParseFloat(buyVolStr, 64)
		quoteStr, _ := bar[quoteIndex].(string)
		quote, _ := strconv.ParseFloat(quoteStr, 64)
		quote *= quoteMul
		tradeNum, _ := bar[8].(int64)
		res[i] = &banexg.Kline{
			Time:      barTime,
			Open:      open,
			High:      high,
			Low:       low,
			Close:     closeP,
			Volume:    volume,
			Quote:     quote,
			BuyVolume: buyVolume,
			TradeNum:  tradeNum,
		}
	}
	return res, nil
}

func normalizeBinancePriceType(raw string) (string, *errs.Error) {
	switch strings.TrimSpace(raw) {
	case "":
		return "", nil
	case "mark":
		return "mark", nil
	case "index":
		return "index", nil
	case "premiumIndex", "premium", "premium_index":
		return "premiumIndex", nil
	default:
		return "", errs.NewMsg(errs.CodeParamInvalid, "unsupported kline price type: %s", raw)
	}
}

func binanceIndexPairID(market *banexg.Market) string {
	if market == nil {
		return ""
	}
	if market.Info != nil {
		if pair, ok := market.Info.Map()["pair"].(string); ok && strings.TrimSpace(pair) != "" {
			return strings.TrimSpace(pair)
		}
	}
	if market.BaseID != "" && market.QuoteID != "" {
		return market.BaseID + market.QuoteID
	}
	return strings.Split(market.ID, "_")[0]
}

func parseBnbPriceOHLCV(rsp *banexg.HttpRes) ([]*banexg.Kline, *errs.Error) {
	var klines = make([][]interface{}, 0)
	err := utils.UnmarshalString(rsp.Content, &klines, utils.JsonNumAuto)
	if err != nil {
		return nil, errs.NewFull(errs.CodeUnmarshalFail, err, "parse bnb price ohlcv fail")
	}
	if len(klines) == 0 {
		return nil, nil
	}
	res := make([]*banexg.Kline, 0, len(klines))
	for _, bar := range klines {
		if len(bar) < 5 {
			continue
		}
		var barTime int64
		switch v := bar[0].(type) {
		case int64:
			barTime = v
		case float64:
			barTime = int64(v)
		case string:
			barTime, _ = strconv.ParseInt(v, 10, 64)
		}
		openStr, _ := bar[1].(string)
		highStr, _ := bar[2].(string)
		lowStr, _ := bar[3].(string)
		closeStr, _ := bar[4].(string)
		open, _ := strconv.ParseFloat(openStr, 64)
		high, _ := strconv.ParseFloat(highStr, 64)
		low, _ := strconv.ParseFloat(lowStr, 64)
		closeP, _ := strconv.ParseFloat(closeStr, 64)
		res = append(res, &banexg.Kline{
			Time:  barTime,
			Open:  open,
			High:  high,
			Low:   low,
			Close: closeP,
		})
	}
	return res, nil
}

/*
fetches historical candlestick data containing the open, high, low, and close price, and the volume of a market
:see: https://binance-docs.github.io/apidocs/spot/en/#kline-candlestick-data
:see: https://binance-docs.github.io/apidocs/voptions/en/#kline-candlestick-data
:see: https://binance-docs.github.io/apidocs/futures/en/#index-price-kline-candlestick-data
:see: https://binance-docs.github.io/apidocs/futures/en/#mark-price-kline-candlestick-data
:see: https://binance-docs.github.io/apidocs/futures/en/#premium-index-kline-data
:see: https://binance-docs.github.io/apidocs/futures/en/#kline-candlestick-data
:see: https://binance-docs.github.io/apidocs/delivery/en/#index-price-kline-candlestick-data
:see: https://binance-docs.github.io/apidocs/delivery/en/#mark-price-kline-candlestick-data
:see: https://binance-docs.github.io/apidocs/delivery/en/#premium-index-kline-data
:see: https://binance-docs.github.io/apidocs/delivery/en/#kline-candlestick-data
:param str symbol: unified symbol of the market to fetch OHLCV data for
:param str timeframe: the length of time each candle represents
:param int [since]: timestamp in ms of the earliest candle to fetch
:param int [limit]: the maximum amount of candles to fetch
:param dict [params]: extra parameters specific to the exchange API endpoint
:param str [params.price]: "mark", "index", or "premiumIndex" ("premium") for mark/index/premium-index candles
:param int [params.until]: timestamp in ms of the latest candle to fetch
:param boolean [params.paginate]: default False, when True will automatically paginate by calling self endpoint multiple times. See in the docs all the [availble parameters](https://github.com/ccxt/ccxt/wiki/Manual#pagination-params)
:returns int[][]: A list of candles ordered, open, high, low, close, volume
*/
func (e *Binance) FetchOHLCV(symbol, timeframe string, since int64, limit int, params map[string]interface{}) ([]*banexg.Kline, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	rawPriceType := utils.PopMapVal(args, banexg.ParamPriceType, "")
	priceType, err := normalizeBinancePriceType(rawPriceType)
	if err != nil {
		return nil, err
	}
	if priceType != "" {
		if (!market.Linear && !market.Inverse) || market.Spot || market.Option {
			return nil, errs.NewMsg(errs.CodeNotSupport, "price=%s klines require linear or inverse contract market", priceType)
		}
		if priceType == "premiumIndex" && market.Future {
			return nil, errs.NewMsg(errs.CodeNotSupport, "premiumIndex klines require perpetual contract market")
		}
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	//binance docs say that the default limit 500, max 1500 for futures, max 1000 for spot markets
	//the reality is that the time range wider than 500 candles won't work right
	if limit == 0 {
		limit = 500
	} else {
		limit = min(limit, 1500)
	}
	interval, err := e.TimeFrame(timeframe)
	if err != nil {
		return nil, err
	}
	args["interval"] = interval
	args["limit"] = limit
	if priceType == "index" {
		args["pair"] = binanceIndexPairID(market)
	} else {
		args["symbol"] = market.ID
	}
	if since > 0 {
		args["startTime"] = since
		//It didn't work before without the endTime
		//https://github.com/ccxt/ccxt/issues/8454
		if market.Inverse {
			secs, err := utils.ParseTimeFrame(timeframe)
			if err != nil {
				return nil, err
			}
			endTime := since + int64(limit*secs*1000) - 1
			args["endTime"] = min(e.MilliSeconds(), endTime)
		}
	}
	if until > 0 {
		args["endTime"] = until
	}
	method := MethodPublicGetKlines
	if market.Option {
		method = MethodEapiPublicGetKlines
	} else if priceType == "mark" {
		if market.Inverse {
			method = MethodDapiPublicGetMarkPriceKlines
		} else {
			method = MethodFapiPublicGetMarkPriceKlines
		}
	} else if priceType == "index" {
		if market.Inverse {
			method = MethodDapiPublicGetIndexPriceKlines
		} else {
			method = MethodFapiPublicGetIndexPriceKlines
		}
	} else if priceType == "premiumIndex" {
		if market.Inverse {
			method = MethodDapiPublicGetPremiumIndexKlines
		} else {
			method = MethodFapiPublicGetPremiumIndexKlines
		}
	} else if market.Linear {
		method = MethodFapiPublicGetKlines
	} else if market.Inverse {
		method = MethodDapiPublicGetKlines
	}
	tryNum := e.GetRetryNum("FetchOHLCV", 8)
	ctx, cancel := fetchOHLCVContext()
	defer cancel()
	rsp := e.RequestApiRetry(ctx, method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	if market.Option {
		return parseOptionOHLCV(rsp)
	}
	if priceType != "" {
		return parseBnbPriceOHLCV(rsp)
	}
	volIndex, buyVolIdx, quoteIdx, quoteMul := 5, 9, 7, 1.0
	if market.Inverse {
		// dapi has no quote volume: bar[5] is contracts, each worth ContractSize quote units
		volIndex, buyVolIdx, quoteIdx = 7, 10, 5
		if market.ContractSize > 0 {
			quoteMul = market.ContractSize
		}
	}
	return parseBnbOHLCV(rsp, volIndex, buyVolIdx, quoteIdx, quoteMul)
}

/*
SetLeverage
set the level of leverage for a market

	:see: https://binance-docs.github.io/apidocs/futures/en/#change-initial-leverage-trade
	:see: https://binance-docs.github.io/apidocs/delivery/en/#change-initial-leverage-trade
	:param float leverage: the rate of leverage
	:param str symbol: unified market symbol
	:param dict [params]: extra parameters specific to the exchange API endpoint
	:returns dict: response from the exchange
*/
func (e *Binance) SetLeverage(leverage float64, symbol string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for %v.SetLeverage", e.Name)
	}
	if leverage < 1 || leverage > 125 {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%v leverage should be between 1 and 125", e.Name)
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	var method string
	if market.Linear {
		method = MethodFapiPrivatePostLeverage
	} else if market.Inverse {
		method = MethodDapiPrivatePostLeverage
	} else {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "%v SetLeverage supports linear and inverse contracts only", e.Name)
	}
	args["symbol"] = market.ID
	args["leverage"] = int(math.Round(leverage))
	tryNum := e.GetRetryNum("SetLeverage", 0)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var res = make(map[string]interface{})
	err2 := utils.UnmarshalString(rsp.Content, &res, utils.JsonNumAuto)
	if err2 != nil {
		return nil, errs.NewFull(errs.CodeUnmarshalFail, err2, "%s decode rsp fail", e.Name)
	}
	return res, nil
}

/*
SetMarginMode
set the margin mode (cross/isolated) of a USD-M or COIN-M contract symbol.
Already being in the requested mode (-4046) counts as success.

	:see: https://binance-docs.github.io/apidocs/futures/en/#change-margin-type-trade
	:param str symbol: unified market symbol
	:param str mode: banexg.MarginCross or banexg.MarginIsolated
*/
func (e *Binance) SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	if symbol == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbol is required for %v.SetMarginMode", e.Name)
	}
	mode, err := banexg.NormalizeMarginMode(mode)
	if err != nil {
		return nil, err
	}
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	var method string
	if market.Linear {
		method = MethodFapiPrivatePostMarginType
	} else if market.Inverse {
		method = MethodDapiPrivatePostMarginType
	} else {
		return nil, banexg.ErrMarginModeUnsupported(e.Name, "linear and inverse contracts only")
	}
	args["symbol"] = market.ID
	if mode == banexg.MarginIsolated {
		args["marginType"] = "ISOLATED"
	} else {
		args["marginType"] = "CROSSED"
	}
	tryNum := e.GetRetryNum("SetMarginMode", 0)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		if rsp.Error.Code == errs.CodeNoChange {
			return map[string]interface{}{"code": 200, "msg": "no change"}, nil
		}
		return nil, rsp.Error
	}
	var res = make(map[string]interface{})
	err2 := utils.UnmarshalString(rsp.Content, &res, utils.JsonNumAuto)
	if err2 != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err2)
	}
	return res, nil
}

func (e *Binance) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	if !reload && e.HasBrackets() {
		return nil
	}
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return err
	}
	var method string
	if marketType == banexg.MarketLinear {
		method = MethodFapiPrivateGetLeverageBracket
	} else if marketType == banexg.MarketInverse {
		method = MethodDapiPrivateV2GetLeverageBracket
	} else {
		return errs.NewMsg(errs.CodeUnsupportMarket, "LoadLeverageBrackets support linear/inverse contracts only")
	}
	retryNum := e.GetRetryNum("LoadLeverageBrackets", 1)
	rsp := e.RequestApiRetry(context.Background(), method, args, retryNum)
	if rsp.Error != nil {
		return rsp.Error
	}
	mapSymbol := func(id string) string {
		return e.MarketByID(id, marketType).SymbolOrEmpty()
	}
	var brackets map[string]*SymbolLvgBrackets
	if marketType == banexg.MarketLinear {
		brackets, err = parseLvgBrackets[*LinearSymbolLvgBrackets](mapSymbol, rsp)
	} else {
		brackets, err = parseLvgBrackets[*InversePairLvgBrackets](mapSymbol, rsp)
	}
	if err != nil {
		return err
	}
	e.MergeBrackets(brackets)
	return nil
}

func (e *Binance) InitLeverageBrackets() *errs.Error {
	if e.CachedBrackets("*") != nil {
		return nil
	}
	lvgArr := []int{125, 100, 75, 50, 25, 10, 5, 3, 2, 1}
	capRateArr := []float64{1, 10, 1.6, 5, 2, 5, 2, 5, 2, 1}
	maintRatios := []float64{0.005, 0.01, 0.015, 0.02, 0.03, 0.05, 0.1, 0.125, 0.25, 0.5}
	var brackets []*LvgBracket
	var cum = float64(0)
	var curCap = float64(10000)
	var curFloor = float64(0)
	for i, lvg := range lvgArr {
		curCap *= capRateArr[i]
		maintRate := maintRatios[i]
		brackets = append(brackets, &LvgBracket{
			BaseLvgBracket: BaseLvgBracket{
				Bracket:          i + 1,
				InitialLeverage:  lvg,
				MaintMarginRatio: maintRate,
				Cum:              cum,
			},
			Floor:    curFloor,
			Capacity: curCap,
		})
		cum += (curCap - curFloor) * maintRate // 这里不确定币安是如何计算的，暂时这样算
		curFloor = curCap
	}
	e.MergeBrackets(map[string]*SymbolLvgBrackets{"*": {Brackets: brackets}})
	return nil
}

func (e *Binance) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	maxVal := 0
	if row := e.CachedBrackets(symbol).BracketAt(notional); row != nil {
		maxVal = row.InitialLeverage
	}
	return float64(e.CurLeverage(account, symbol)), float64(maxVal)
}

/*
GetMaintMarginPct
获取指定名义价值的维持保证金比率
*/
func (e *Binance) GetMaintMarginPct(symbol string, notional float64) float64 {
	if row := e.CachedBrackets(symbol).BracketAt(notional); row != nil {
		return row.MaintMarginRatio
	}
	return 0
}

func (e *Binance) CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error) {
	if !e.HasBrackets() {
		return 0, errs.NewMsg(errs.CodeRunTime, "LeverageBrackets not load")
	}
	info := e.CachedBrackets(symbol)
	if info == nil {
		info = e.CachedBrackets("*")
	}
	return info.MaintMargin(cost)
}

func parseLvgBrackets[T ISymbolLvgBracket](mapSymbol func(string) string, rsp *banexg.HttpRes) (map[string]*SymbolLvgBrackets, *errs.Error) {
	var data = make([]T, 0)
	err := utils.UnmarshalString(rsp.Content, &data, utils.JsonNumDefault)
	if err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	var res = make(map[string]*SymbolLvgBrackets)
	for _, item := range data {
		symbol := mapSymbol(item.GetSymbol())
		if symbol == "" {
			continue
		}
		bracket := item.ToStdBracket()
		bracket.Symbol = symbol
		res[symbol] = bracket
	}
	return res, nil
}

func (e *Binance) Close() *errs.Error {
	err := e.Exchange.Close()
	if err != nil {
		return err
	}
	e.streamBySubHash = make(map[string]string)
	e.streamIndex = -1
	e.wsRequestId = map[string]int{}
	return nil
}

func (e *Binance) nextId(client *banexg.WsClient) int {
	requestId := e.wsRequestId[client.URL] + 1
	e.wsRequestId[client.URL] = requestId
	return requestId
}

/*
WriteWSMsg 向交易所写入ws消息。
isSub true订阅、false取消订阅
symbols 标准标的ID、或订阅字符串
cvt 不为空时，尝试对symbols进行标准化
getJobInfo 添加对返回结果的回调。会更新ID、symbols
*/
func (e *Binance) WriteWSMsg(client *banexg.WsClient, connID int, isSub bool, symbols []string, cvt func(m *banexg.Market, i int) string, getJobInfo banexg.FuncGetWsJob) *errs.Error {
	return e.writeWSMsg(client, connID, isSub, symbols, cvt, getJobInfo, false)
}

func (e *Binance) writeWSMsg(client *banexg.WsClient, connID int, isSub bool, symbols []string,
	cvt func(m *banexg.Market, i int) string, getJobInfo banexg.FuncGetWsJob, recovery bool) *errs.Error {
	leftSymbols := symbols
	batchNum := 100
	var err *errs.Error
	var offset int
	for len(leftSymbols) > 0 {
		// Subscription in batches, with a maximum of 100 per batch
		// 分批次订阅，每批最大100个
		curOff := offset
		if len(leftSymbols) > batchNum {
			symbols = leftSymbols[:batchNum]
			leftSymbols = leftSymbols[batchNum:]
			offset += batchNum
		} else {
			symbols = leftSymbols
			leftSymbols = nil
		}
		var exgParams []string
		if cvt != nil {
			exgParams, err = e.getExgWsParams(curOff, symbols, cvt)
			if err != nil {
				return err
			}
		} else {
			exgParams = symbols
		}
		if isSub {
			conn, err := client.AddSubs(connID, exgParams)
			if err != nil {
				return err
			}
			if err = e.sendWsSub(client, conn, "SUBSCRIBE", exgParams, symbols, getJobInfo, recovery); err != nil {
				if !recovery {
					client.DropSubs(exgParams) // never sent: keep them out of the next reconnect restore
				}
				return err
			}
			continue
		}
		for cid, held := range client.DropSubs(exgParams) {
			conns, lock := client.LockConns()
			conn := conns[cid]
			lock.Unlock()
			if err = e.sendWsSub(client, conn, "UNSUBSCRIBE", held, symbols, getJobInfo, recovery); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Binance) sendWsSub(client *banexg.WsClient, conn *banexg.AsyncConn, method string, keys, symbols []string,
	getJobInfo banexg.FuncGetWsJob, recovery bool) *errs.Error {
	id := e.nextId(client)
	var request = map[string]interface{}{
		"method": method,
		"params": keys,
		"id":     id,
	}
	var info *banexg.WsJobInfo
	if getJobInfo != nil {
		var err *errs.Error
		if info, err = getJobInfo(client); err != nil {
			return err
		}
		if info != nil {
			info.ID = strconv.Itoa(id)
			if len(info.Symbols) == 0 {
				info.Symbols = symbols
			}
		}
	}
	if recovery {
		return client.WriteRecovery(conn, request, info)
	}
	return client.Write(conn, request, info)
}

// ReSubsAll 对某个连接全部重新订阅
func (e *Binance) ReSubsAll(client *banexg.WsClient, connID int) *errs.Error {
	conn, err := client.AddSubs(connID, nil)
	if err != nil {
		return err
	}
	if conn.GetID() == connID {
		err := conn.ReConnect()
		if err != nil {
			return errs.New(errs.CodeRunTime, err)
		}
		return nil
	} else {
		// 连接失效，自动重新订阅
		keys := client.GetSubKeys(connID)
		return e.WriteWSMsg(client, 0, true, keys, nil, nil)
	}
}

func (e *Binance) regReplayHandles() {
	e.WsReplayFn = map[string]func(item *banexg.WsLog) *errs.Error{
		"WatchOrderBooks": func(item *banexg.WsLog) *errs.Error {
			var symbols = make([]string, 0)
			err_ := utils.UnmarshalString(item.Content, &symbols, utils.JsonNumDefault)
			if err_ != nil {
				return errs.New(errs.CodeUnmarshalFail, err_)
			}
			log.Debug("replay WatchOrderBooks", zap.Strings("codes", symbols))
			_, err := e.WatchOrderBooks(symbols, 100, nil)
			return err
		},
		"WatchTrades": func(item *banexg.WsLog) *errs.Error {
			var symbols = make([]string, 0)
			err_ := utils.UnmarshalString(item.Content, &symbols, utils.JsonNumDefault)
			if err_ != nil {
				return errs.New(errs.CodeUnmarshalFail, err_)
			}
			log.Debug("replay WatchTrades", zap.Strings("codes", symbols))
			_, err := e.WatchTrades(symbols, nil)
			return err
		},
		"WatchOHLCVs": func(item *banexg.WsLog) *errs.Error {
			var jobs = make([][2]string, 0)
			err_ := utils.UnmarshalString(item.Content, &jobs, utils.JsonNumDefault)
			if err_ != nil {
				return errs.New(errs.CodeUnmarshalFail, err_)
			}
			if log.GetLevel() > zap.DebugLevel {
				var symbols = make([]string, 0, len(jobs)*2)
				for _, j := range jobs {
					symbols = append(symbols, j[0], j[1])
				}
				log.Debug("replay WatchOHLCVs", zap.Strings("codes", symbols))
			}
			_, err := e.WatchOHLCVs(jobs, nil)
			return err
		},
		"WatchMarkPrices": func(item *banexg.WsLog) *errs.Error {
			var symbols = make([]string, 0)
			err_ := utils.UnmarshalString(item.Content, &symbols, utils.JsonNumDefault)
			if err_ != nil {
				return errs.New(errs.CodeUnmarshalFail, err_)
			}
			log.Debug("replay WatchMarkPrices", zap.Strings("codes", symbols))
			_, err := e.WatchMarkPrices(symbols, nil)
			return err
		},
		"OdBookShot": func(item *banexg.WsLog) *errs.Error {
			var pak = &OdBookShotLog{}
			err_ := utils.UnmarshalString(item.Content, pak, utils.JsonNumDefault)
			if err_ != nil {
				return errs.New(errs.CodeUnmarshalFail, err_)
			}
			log.Debug("replay OdBookShot", zap.String("code", pak.Symbol))
			return e.applyOdBookSnapshot(pak.MarketType, pak.Symbol, pak.ChanKey, pak.Book)
		},
	}
}

var rateCostMap = map[string]string{
	"noCoin":   "coin",
	"noSymbol": "symbol",
	"noPoolId": "poolId",
}

func makeCalcRateLimiterCost(e *Binance) banexg.FuncCalcRateLimiterCost {
	return func(api *banexg.Entry, params map[string]interface{}) float64 {
		if api.More != nil {
			for key, val := range rateCostMap {
				if noVal, ok1 := api.More[key]; ok1 {
					if _, ok1_ := params[val]; !ok1_ {
						noValI, ok1_ := noVal.(int)
						if ok1_ {
							return float64(noValI)
						} else {
							noValF, ok1_ := noVal.(float64)
							if ok1_ {
								return noValF
							} else {
								log.Warn(fmt.Sprintf("bad cost type: binance.%v.%s", api.Path, key))
							}
						}
					}
				}
			}
			if byLimitV, ok := api.More["byLimit"]; ok {
				if limitV, ok2 := params["limit"]; ok2 {
					byLimitF, ok_ := byLimitV.([]int)
					limitF, ok2_ := limitV.(int)
					if ok_ && ok2_ {
						for i := 0; i+1 < len(byLimitF); i += 2 {
							level, cost := byLimitF[i], byLimitF[i+1]
							if limitF <= level {
								return float64(cost)
							}
						}
					} else {
						log.Warn(fmt.Sprintf("bad cost type: binance.%v byLimit: %v limit: %v",
							api.Path, ok_, ok2_))
					}
				}
			}
		}
		return api.Cost
	}
}

func (e *Binance) FetchFundingRate(symbol string, params map[string]interface{}) (*banexg.FundingRateCur, *errs.Error) {
	args, market, err := e.LoadArgsMarket(symbol, params)
	if err != nil {
		return nil, err
	}
	args["symbol"] = market.ID
	var method string
	if market.Linear {
		method = MethodFapiPublicGetPremiumIndex
	} else if market.Inverse {
		method = MethodDapiPublicGetPremiumIndex
	} else {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "unsupport market: %v", market.Type)
	}
	tryNum := e.GetRetryNum("FetchFundingRate", 1)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	// dapi answers with an array even for a single symbol, fapi with an object
	if strings.HasPrefix(strings.TrimSpace(rsp.Content), "[") {
		var items []*FundingRateCur
		raws, err_ := utils.UnmarshalStringMapArr(rsp.Content, &items)
		if err_ != nil {
			return nil, errs.NewFull(errs.CodeUnmarshalFail, err_, "decode fail")
		}
		for i, it := range items {
			if it.Symbol == market.ID {
				return it.ToStd(e, market.Type, raws[i]), nil
			}
		}
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no funding rate for %s", market.ID)
	}
	var ft = FundingRateCur{}
	raw, err_ := utils.UnmarshalStringMap(rsp.Content, &ft)
	if err_ != nil {
		return nil, errs.NewFull(errs.CodeUnmarshalFail, err_, "decode fail")
	}
	return ft.ToStd(e, market.Type, raw), nil
}

func (e *Binance) FetchFundingRates(symbols []string, params map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	var method string
	if marketType == banexg.MarketLinear {
		method = MethodFapiPublicGetPremiumIndex
	} else if marketType == banexg.MarketInverse {
		method = MethodDapiPublicGetPremiumIndex
	} else {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "unsupport market: %v", marketType)
	}
	tryNum := e.GetRetryNum("FetchFundingRates", 1)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var items = make([]*FundingRateCur, 0)
	raws, err_ := utils.UnmarshalStringMapArr(rsp.Content, &items)
	if err_ != nil {
		return nil, errs.NewFull(errs.CodeUnmarshalFail, err_, "decode fail")
	}
	var list = make([]*banexg.FundingRateCur, 0, len(items))
	for i, it := range items {
		item := it.ToStd(e, marketType, raws[i])
		if item.Symbol != "" {
			list = append(list, item)
		}
	}
	return list, nil
}

const maxFundRateBatch = 1000 // 一次最多返回1000个

func (e *Binance) FetchFundingRateHistory(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, *errs.Error) {
	args := utils.SafeParams(params)
	ctx := context.Background()
	if rawCtx, ok := args[banexg.ParamContext].(context.Context); ok && rawCtx != nil {
		ctx = rawCtx
		delete(args, banexg.ParamContext)
	}
	var marketType string
	var err *errs.Error
	if symbol != "" {
		mar, ok := e.GetMarketBy(symbol)
		if !ok {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "symbol invalid: %v", symbol)
		}
		args["symbol"] = mar.ID
		marketType = mar.Type
	} else {
		marketType, _, err = e.LoadArgsMarketType(args)
		if err != nil {
			return nil, err
		}
	}
	var method string
	if marketType == banexg.MarketLinear {
		method = MethodFapiPublicGetFundingRate
	} else if marketType == banexg.MarketInverse {
		method = MethodDapiPublicGetFundingRate
	} else {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "market not support: %s", marketType)
	}
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	if since > 0 && until > 0 && since > until {
		return []*banexg.FundingRate{}, nil
	}
	unlimited := limit <= 0 && since > 0 && until > 0
	maxItems := limit
	if !unlimited && maxItems <= 0 {
		maxItems = maxFundRateBatch
	}
	if until > 0 {
		args["endTime"] = until
	}
	curSince := since
	seen := make(map[string]int)
	items := make([]*banexg.FundingRate, 0)
	for {
		reqLimit := maxFundRateBatch
		if !unlimited {
			remaining := maxItems - len(items)
			if remaining <= 0 {
				break
			}
			reqLimit = min(remaining, maxFundRateBatch)
		}
		args["limit"] = reqLimit
		if curSince > 0 {
			args["startTime"] = curSince
		} else {
			delete(args, "startTime")
		}
		list, rawCount, maxRawStamp, err := e.getFundRateHis(ctx, marketType, method, args)
		if err != nil {
			return nil, err
		}
		for _, item := range list {
			if since > 0 && item.Timestamp < since {
				continue
			}
			if until > 0 && item.Timestamp > until {
				continue
			}
			rateType, _ := item.Info.Map()["rateType"].(string)
			key := fmt.Sprintf("%s|%d|%s", item.Symbol, item.Timestamp, rateType)
			if idx, exists := seen[key]; exists {
				items[idx] = item
				continue
			}
			seen[key] = len(items)
			items = append(items, item)
		}
		if curSince <= 0 || rawCount < reqLimit || maxRawStamp < curSince {
			break
		}
		if until > 0 && maxRawStamp >= until {
			break
		}
		curSince = maxRawStamp + 1
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Timestamp < items[j].Timestamp })
	if !unlimited && len(items) > maxItems {
		if since <= 0 && until > 0 {
			items = items[len(items)-maxItems:]
		} else {
			items = items[:maxItems]
		}
	}
	return items, nil
}

func (e *Binance) getFundRateHis(ctx context.Context, marketType, method string, args map[string]interface{}) ([]*banexg.FundingRate, int, int64, *errs.Error) {
	tryNum := e.GetRetryNum("FetchFundingRateHistory", 1)
	rsp := e.RequestApiRetry(ctx, method, args, tryNum)
	if rsp.Error != nil {
		return nil, 0, 0, rsp.Error
	}
	var items = make([]*FundingRate, 0)
	rawList, err := utils.UnmarshalStringMapArr(rsp.Content, &items)
	if err != nil {
		return nil, 0, 0, errs.NewFull(errs.CodeUnmarshalFail, err, "decode funding rate history fail")
	}
	var lastMS int64
	var list = make([]*banexg.FundingRate, 0, len(items))
	for i, it := range items {
		code := e.MarketByID(it.Symbol, marketType).SymbolOrEmpty()
		stamp := it.FundingTime
		if stamp > lastMS {
			lastMS = stamp
		}
		if code == "" {
			continue
		}
		rate, parseErr := strconv.ParseFloat(it.FundingRate, 64)
		if parseErr != nil {
			return nil, 0, 0, errs.NewFull(errs.CodeUnmarshalFail, parseErr, "parse funding rate %q", it.FundingRate)
		}
		list = append(list, &banexg.FundingRate{
			Symbol:      code,
			FundingRate: rate,
			Timestamp:   stamp,
			Info:        rawList[i],
		})
	}
	return list, len(items), lastMS, nil
}

func (f *FundingRateCur) ToStd(e *Binance, marketType string, info *banexg.Info) *banexg.FundingRateCur {
	code := e.MarketByID(f.Symbol, marketType).SymbolOrEmpty()
	markPrice, _ := strconv.ParseFloat(f.MarkPrice, 64)
	indexPrice, _ := strconv.ParseFloat(f.IndexPrice, 64)
	estSettlePrice, _ := strconv.ParseFloat(f.EstimatedSettlePrice, 64)
	lastRate, _ := strconv.ParseFloat(f.LastFundingRate, 64)
	interestRate, _ := strconv.ParseFloat(f.InterestRate, 64)
	return &banexg.FundingRateCur{
		Symbol:               code,
		FundingRate:          lastRate,
		Timestamp:            f.Time,
		Info:                 info,
		MarkPrice:            markPrice,
		IndexPrice:           indexPrice,
		EstimatedSettlePrice: estSettlePrice,
		InterestRate:         interestRate,
		NextFundingTimestamp: f.NextFundingTime,
	}
}

func (e *Binance) FetchLastPrices(symbols []string, params map[string]interface{}) ([]*banexg.LastPrice, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	var method string
	if marketType == banexg.MarketLinear {
		method = MethodFapiPublicV2GetTickerPrice
	} else if marketType == banexg.MarketInverse {
		method = MethodDapiPublicGetTickerPrice
	} else if marketType == banexg.MarketSpot {
		method = MethodPublicGetTickerPrice
	} else if marketType == banexg.MarketOption { // no price-only endpoint
		args[banexg.ParamMarket] = marketType
		tickers, err := e.FetchTickers(symbols, args)
		if err != nil {
			return nil, err
		}
		return banexg.TickersToLastPrices(tickers, nil), nil
	} else {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "unsupported market: %v", marketType)
	}
	tryNum := e.GetRetryNum("FetchLastPrices", 1)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	var items = make([]*LastPrice, 0)
	raws, err_ := utils.UnmarshalStringMapArr(rsp.Content, &items)
	if err_ != nil {
		return nil, errs.NewFull(errs.CodeUnmarshalFail, err_, "decode fail")
	}
	var list = make([]*banexg.LastPrice, 0, len(items))
	for i, it := range items {
		code := e.MarketByID(it.Symbol, marketType).SymbolOrEmpty()
		price, _ := strconv.ParseFloat(it.Price, 64)
		list = append(list, &banexg.LastPrice{
			Symbol:    code,
			Timestamp: it.Time,
			Price:     price,
			Info:      raws[i],
		})
	}
	return list, nil
}

/*
定期检查公开ws数据消息是否超时（每个订阅key都应该定期收到数据推送，最长不超过3s），超时则自动重新连接
Regularly check whether the public ws data messages are timed out (each subscription key should receive data push regularly, with a maximum interval of 3 seconds). If a timeout occurs, automatically reconnect.
*/
func makeCheckWsTimeout(e *Binance) func() {
	return func() {
		if e.wsTimeout < 3100 {
			log.Warn("WsTimeout for binance must >= 3100")
			e.wsTimeout = 3100
		}
		// 以超时时间的1/3作为轮询间隔
		loopIntv := time.Duration(e.wsTimeout) * time.Millisecond / 3
		for e.WaitWsCheck(loopIntv) {
			for _, client := range e.WSClientSnapshot() {
				if client.AccName != "" {
					// 跳过订阅账户数据推送（因不是定期稳定推送）
					// Skip the data push for subscription account data (as it is not regularly and stably pushed).
					continue
				}
				stats := client.GetConnSubStats(e.wsTimeout)
				connKeys := make([]string, 0, 4)
				for _, stat := range stats {
					allNum := len(stat.Stamps)
					if allNum == 0 || len(stat.Timeouts) == 0 {
						continue
					}
					failRate := float64(len(stat.Timeouts)) / float64(allNum)
					if failRate >= 0.5 && allNum >= 5 || failRate >= 0.8 && allNum >= 2 {
						// 失败过多，重新连接并订阅
						err := e.ReSubsAll(client, stat.ConnId)
						if err != nil {
							log.Error("reconnect ws fail", zap.String("url", client.LogURL), zap.Error(err))
						} else {
							log.Info("reconnect ws success", zap.String("url", client.LogURL), zap.Int("num", allNum))
						}
					} else {
						keys := utils.KeysOfMap(stat.Timeouts)
						connKeys = append(connKeys, keys...)
						err := e.WriteWSMsg(client, stat.ConnId, true, keys, nil, nil)
						if err != nil {
							log.Error("re-subscribe timeout keys fail", zap.Int("conn", stat.ConnId),
								zap.String("url", client.LogURL), zap.Error(err))
						}
					}
				}
				if len(connKeys) > 0 {
					log.Info("Found websocket timeout keys", zap.String("url", client.LogURL),
						zap.Any("keys", connKeys))
				}
			}
		}
	}
}
