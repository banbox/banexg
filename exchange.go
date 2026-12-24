package banexg

import (
	"maps"
	"net/http"
	"net/url"
	"reflect"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

func (e *Exchange) Init() *errs.Error {
	e.HttpClient = &http.Client{}
	e.wsCheckStop = make(chan struct{})
	// 代理解析：优先传入Proxy(no表示禁用)，其次全局代理(含env/system自动检测)
	proxyUrl := utils.GetMapVal(e.Options, OptProxy, "")
	if proxyUrl == "no" {
		// 显式禁用代理
	} else if proxyUrl != "" {
		proxy, err := url.Parse(proxyUrl)
		if err != nil {
			return errs.New(errs.CodeParamInvalid, err)
		}
		e.Proxy = http.ProxyURL(proxy)
		e.HttpClient.Transport = &http.Transport{Proxy: e.Proxy}
	} else {
		// 空字符串：尝试触发全局自动检测，然后使用全局代理
		_ = SetProxy("")
		if globalProxy != nil {
			e.Proxy = globalProxy
			e.HttpClient.Transport = &http.Transport{Proxy: globalProxy}
		}
	}
	if err := e.parseOptCreds(); err != nil {
		return err
	}
	if e.Sign == nil && e.Auth != nil {
		e.Sign = e.signRest
	}
	for _, api := range e.Apis {
		if api.Auth && api.Method != http.MethodGet && !api.Safe {
			api.Risky = true
		}
	}
	utils.SetFieldBy(&e.UserAgent, e.Options, OptUserAgent, "")
	timeSync := DefaultTimeSync
	utils.SetFieldBy(&timeSync, e.Options, OptTimeSync, DefaultTimeSync)
	e.clock.off = !timeSync
	utils.SetFieldBy(&e.RateLimit, e.Options, OptMinIntervalMs, e.RateLimit)
	if e.EnableRateLimit == BoolNull {
		e.EnableRateLimit = BoolTrue
	}
	e.CalcRateLimiterCost = makeCalcRateLimiterCost(e)
	e.ReqHeaders = maps.Clone(DefReqHeaders)
	reqHeaders := utils.GetMapVal(e.Options, OptReqHeaders, map[string]string{})
	for k, v := range reqHeaders {
		e.ReqHeaders[k] = v
	}
	e.Retries = maps.Clone(DefRetries)
	retries := utils.GetMapVal(e.Options, OptRetries, map[string]int{})
	for k, v := range retries {
		e.Retries[k] = v
	}
	// 更新api缓存时间
	apiCaches := utils.GetMapVal(e.Options, OptApiCaches, map[string]int{})
	var failCaches []string
	for k, v := range apiCaches {
		if api, ok := e.Apis[k]; ok {
			api.CacheSecs = v
		} else {
			failCaches = append(failCaches, k)
		}
	}
	if len(failCaches) > 0 {
		log.Error("invalid api keys for OptApiCaches", zap.Strings("keys", failCaches))
	}
	err := e.SetDump(utils.GetMapVal(e.Options, OptDumpPath, ""))
	if err != nil {
		return err
	}
	err = e.SetReplay(utils.GetMapVal(e.Options, OptReplayPath, ""))
	if err != nil {
		return err
	}
	env, err := utils.StrictMapVal(e.Options, OptEnv, "") // a bad Env must not fall back to production
	if err != nil {
		return err
	}
	site, err := utils.StrictMapVal(e.Options, OptSite, "")
	if err != nil {
		return err
	}
	if err := e.Hosts.Select(env, site, e.Options[OptHosts]); err != nil {
		return err
	}
	// 更新手续费比率
	fees := utils.GetMapVal(e.Options, OptFees, map[string]map[string]float64{})
	e.SetFees(fees)
	utils.SetFieldBy(&e.CareMarkets, e.Options, OptCareMarkets, nil)
	utils.SetFieldBy(&e.MarketType, e.Options, OptMarketType, MarketSpot)
	utils.SetFieldBy(&e.ContractType, e.Options, OptContractType, "")
	utils.SetFieldBy(&e.TimeInForce, e.Options, OptTimeInForce, DefTimeInForce)
	utils.SetFieldBy(&e.DebugWS, e.Options, OptDebugWs, false)
	utils.SetFieldBy(&e.DebugAPI, e.Options, OptDebugApi, false)
	utils.SetFieldBy(&e.WsBatchSize, e.Options, OptDumpBatchSize, 1000)
	utils.SetFieldBy(&e.HttpTimeout, e.Options, OptHttpTimeout, 60000)
	e.CurrByCodeLock.Lock()
	e.CurrByIdLock.Lock()
	e.CurrCodeMap = DefCurrCodeMap
	e.CurrenciesById = map[string]*Currency{}
	e.CurrenciesByCode = map[string]*Currency{}
	e.WSClients = map[string]*WsClient{}
	e.WsOutChans = map[string]interface{}{}
	e.WsChanRefs = map[string]map[string]struct{}{}
	e.OrderBooks = map[string]*OrderBook{}
	e.MarkPrices = map[string]map[string]float64{}
	e.ExgInfo.Min1mHole = 1
	e.CurrByIdLock.Unlock()
	e.CurrByCodeLock.Unlock()
	return nil
}

func (e *Exchange) Info() *ExgInfo {
	return e.ExgInfo
}

func (e *Exchange) SetOnWsChan(cb FuncOnWsChan) {
	e.OnWsChan = cb
}

func (e *Exchange) MilliSeconds() int64 {
	if e.Clock != nil {
		return e.Clock()
	}
	if e.WsDecoder != nil {
		return e.WsReplayTo
	}
	return bntp.UTCStamp()
}

// Nonce is the venue clock in ms, see VenueMilliSeconds.
func (e *Exchange) Nonce() int64 {
	return e.VenueMilliSeconds()
}

func (e *Exchange) SetOnHost(cb func(n string) string) {
	e.onHost = cb
}

func (e *Exchange) GetHost(name string) string {
	var result string
	if e.onHost != nil {
		result = e.onHost(name)
	}
	if result == "" {
		result = e.Hosts.GetHost(name)
	}
	return result
}

// TimeFrame returns the venue name of timeframe. TimeFrames is the full set a venue supports; a venue that declares
// none has the timeframe passed through.
func (e *Exchange) TimeFrame(timeframe string) (string, *errs.Error) {
	if len(e.TimeFrames) == 0 {
		return timeframe, nil
	}
	if val, ok := e.TimeFrames[timeframe]; ok {
		return val, nil
	}
	return "", errs.NewMsg(errs.CodeInvalidTimeFrame, "%s does not support timeframe %q", e.Name, timeframe)
}

func (e *Exchange) GetID() string {
	return e.ID
}

func (e *Exchange) GetNetDisable() bool {
	return e.NetDisable
}

func (e *Exchange) SetNetDisable(v bool) {
	e.NetDisable = v
}

// GetExg returns the base struct itself; adapters embed it. It is not part of Venue: callers outside this module
// use the catalogue and capability interfaces instead.
func (e *Exchange) GetExg() *Exchange {
	return e
}

func (e *Exchange) AllMarkets() MarketMap {
	e.MarketsLock.Lock()
	defer e.MarketsLock.Unlock()
	return e.Markets
}

func (e *Exchange) CurrencyByCode(code string) *Currency {
	e.CurrByCodeLock.Lock()
	defer e.CurrByCodeLock.Unlock()
	return e.CurrenciesByCode[code]
}

func (e *Exchange) Close() *errs.Error {
	e.stopWsChecker()
	e.lockOutChan.Lock()
	for key, chanQ := range e.WsOutChans {
		chVal := reflect.ValueOf(chanQ)
		if chVal.Kind() == reflect.Chan {
			chVal.Close()
		}
		delete(e.WsOutChans, key)
	}
	e.lockOutChan.Unlock()
	for _, client := range e.drainWSClients() {
		client.Close()
	}
	err := e.SetDump("")
	if err != nil {
		return err
	}
	e.WsCache = nil
	err = e.SetReplay("")
	if err != nil {
		return err
	}
	return nil
}
