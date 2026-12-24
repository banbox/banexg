package banexg

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func (e *Exchange) Call(method string, params map[string]interface{}) (*HttpRes, *errs.Error) {
	params = utils.SafeParams(params)
	tryNum := utils.PopMapVal(params, ParamRetry, -1)
	if tryNum < 0 {
		tryNum = e.RetryNum(method, e.Apis[method])
	}
	rsp := e.RequestApiRetry(context.Background(), method, params, tryNum)
	if rsp.Error != nil {
		return nil, rsp.Error
	}
	return rsp, nil
}

func (e *Exchange) setReqHeaders(head *http.Header) {
	for k, v := range e.ReqHeaders {
		val := head.Get(k)
		if val == "" {
			head.Set(k, v)
		}
	}
	curUserAgent := head.Get("User-Agent")
	if curUserAgent == "" && e.UserAgent != "" {
		head.Set("User-Agent", e.UserAgent)
	}
}

func waitRequestContext(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func requestContextError(ctx context.Context) *HttpRes {
	return &HttpRes{Error: errs.New(errs.CodeTimeout, ctx.Err())}
}

/*
RequestApi
Request exchange API without checking cache
Concurrency control: Same host, default concurrent 3 times at the same time

请求交易所API，不检查缓存
并发控制：同一个host，默认同时并发3
*/
func (e *Exchange) RequestApi(ctx context.Context, cacheKey string, api *Entry, params map[string]interface{}, cache, debug bool) *HttpRes {
	if e.NetDisable {
		err := errs.NewMsg(errs.CodeNetDisable, fmt.Sprintf("net disabled for %v, fail: %v", e.Name, api.Url))
		return &HttpRes{Error: err}
	}
	// Traffic control, block if concurrency is full
	// 流量控制，如果并发已满则阻塞
	if api.Auth && e.Clock == nil && e.WsDecoder == nil {
		// before taking a request slot, within the caller's deadline
		if reducesRisk(api, params) {
			e.HurryClock()
		}
		e.syncClock(ctx, false, !e.clock.noWait.Load())
	}
	if ctx.Value(clockSyncKey{}) == nil {
		sem := GetHostFlowChan(api.RawHost)
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return requestContextError(ctx)
		}
		defer func() {
			<-sem
		}()
	}
	// Check if 429 or 418 appears and wait
	// 检查是否出现429或418需要等待
	waitMS := GetHostRetryWait(api.RawHost, true)
	if waitMS > 0 {
		if err := waitRequestContext(ctx, time.Millisecond*time.Duration(waitMS)); err != nil {
			return requestContextError(ctx)
		}
	}
	if e.EnableRateLimit == BoolTrue {
		e.rateM.Lock()
		elapsed := e.MilliSeconds() - e.lastRequestMS
		cost := e.CalcRateLimiterCost(api, params)
		sleepMS := int64(math.Round(float64(e.RateLimit) * cost))
		if elapsed < sleepMS {
			if err := waitRequestContext(ctx, time.Duration(sleepMS-elapsed)*time.Millisecond); err != nil {
				e.rateM.Unlock()
				return requestContextError(ctx)
			}
		}
		e.lastRequestMS = e.MilliSeconds()
		e.rateM.Unlock()
	}
	sign := e.Sign(api, params)
	if sign.Error != nil {
		return &HttpRes{AccName: sign.AccName, Error: sign.Error}
	}
	var req *http.Request
	var err error
	if sign.Body != "" {
		var body *bytes.Buffer
		body = bytes.NewBufferString(sign.Body)
		req, err = http.NewRequest(sign.Method, sign.Url, body)
	} else {
		req, err = http.NewRequest(sign.Method, sign.Url, nil)
	}
	if err != nil {
		return &HttpRes{Url: sign.Url, AccName: sign.AccName, Error: errs.New(errs.CodeInvalidRequest, err)}
	}
	if _, ok := ctx.Deadline(); !ok && e.HttpTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(e.HttpTimeout)*time.Millisecond)
		defer cancel()
	}
	req = req.WithContext(ctx)
	req.Header = sign.Headers
	e.setReqHeaders(&req.Header)

	if debug || e.DebugAPI {
		log.Debug("request", zap.String(sign.Method, safeWebSocketURL(sign.Url, false)),
			zap.Object("header", HttpHeader(req.Header)), zap.String("body", redactRequestText(sign.Body)))
	}
	rsp, err := e.HttpClient.Do(req)
	if err != nil {
		return &HttpRes{Url: sign.Url, AccName: sign.AccName, Error: sendError(api, err)}
	}
	defer rsp.Body.Close()
	var result = HttpRes{Url: sign.Url, AccName: sign.AccName, Status: rsp.StatusCode, Headers: rsp.Header,
		CacheKey: cacheKey}
	rspData, err := io.ReadAll(rsp.Body)
	if err != nil {
		result.Error = sendError(api, err)
		return &result
	}
	result.Content = string(rspData)
	safeContent := redactRequestText(result.Content)
	cutLen := min(len(safeContent), 3000)
	bodyShort := zap.String("body", safeContent[:cutLen])
	if debug || e.DebugAPI {
		log.Debug("rsp", zap.Int("status", result.Status), zap.String("url", safeWebSocketURL(sign.Url, false)),
			zap.Object("head", HttpHeader(result.Headers)),
			zap.Int("len", len(result.Content)), bodyShort)
	}
	if result.Status >= 400 {
		result.Error = e.mapHTTPFailure(api, result.Status, result.Content)
		if result.Error == nil {
			result.Error = mapHTTPError(api, result.Status)
		}
		if result.Status == 429 || result.Status == 418 {
			waitStr := rsp.Header.Get("Retry-After")
			var waitSecs int64 = 30
			if secs, ok := e.rateLimitWait(rsp.Header); ok {
				waitSecs = secs
			} else if waitStr != "" {
				if parsed, err := strconv.ParseInt(waitStr, 10, 64); err != nil {
					log.Error("parse Retry-After fail", zap.String("val", waitStr), zap.Error(err))
				} else {
					waitSecs = parsed
				}
			}
			result.Error.Data = waitSecs
			SetHostRetryWait(api.RawHost, waitSecs*1000)
		}
	} else if bodyErr := e.checkBody(api, &result); bodyErr != nil {
		result.Error = unreadableTrade(api, result.Content, bodyErr)
	} else if cache && api.CacheSecs > 0 {
		if sign.Private {
			log.Warn("cache private api result is not recommend:" + sign.Url)
		}
		e.cacheApiRes(api, &result)
	}
	if api.Auth || sign.Private {
		if clockErr := e.clockError(result.Content, result.Error, !api.Risky); clockErr != nil {
			result.Error = clockErr
		}
	}
	return &result
}

// unreadableTrade turns the failure to read the successful answer of a trading request into execution-unknown: the
// venue may have executed it. Refusals the venue states in a readable answer keep their code.
func unreadableTrade(api *Entry, content string, err *errs.Error) *errs.Error {
	if !api.Risky || err.Code != errs.CodeUnmarshalFail && err.Code != errs.CodeInvalidResponse && json.Valid([]byte(content)) {
		return err
	}
	return errs.NewMsg(errs.CodeExecutionUnknown, "unreadable answer to a trading request, it may have executed: %s", err.Message())
}

// sendError classifies a failure after the request left: a trading request may have reached the venue, so it is
// execution-unknown (never retried), anything else is a network failure.
func sendError(api *Entry, err error) *errs.Error {
	if api.Risky {
		return errs.NewFull(errs.CodeExecutionUnknown, err, "exchange did not confirm whether the trading request executed")
	}
	return errs.New(errs.CodeNetFail, err)
}

// rateLimitWait asks the adapter hook for the wait seconds after a 429/418 when the response has no Retry-After.
func (e *Exchange) rateLimitWait(h http.Header) (int64, bool) {
	if e.RateLimitWait == nil || h.Get("Retry-After") != "" {
		return 0, false
	}
	return e.RateLimitWait(h)
}

// checkBody finds the business error of a 2xx response and, with Unwrap, stores its payload in Data.
func (e *Exchange) checkBody(api *Entry, res *HttpRes) (err *errs.Error) {
	if e.MapBodyError != nil {
		return e.MapBodyError(api, res.Status, res.Content)
	}
	if e.Unwrap != nil {
		res.Data, err = e.Unwrap(api, res.Content)
	}
	return err
}

// mapHTTPFailure 先按全场所一致的语义处理：429/418 限流封禁，下单类请求的 5xx 为执行结果未知（返回 nil，由 mapHTTPError 统一生成；
// 仅当适配器的 MapRiskyError 能证明请求未执行时才改判）；其余交给适配器的 MapApiError 解析业务码，仍为 nil 则落到 mapHTTPError。
func (e *Exchange) mapHTTPFailure(api *Entry, status int, content string) *errs.Error {
	switch {
	case status == http.StatusTooManyRequests || status == http.StatusTeapot:
		return nil
	case status >= http.StatusInternalServerError && api != nil && api.Risky:
		if e.MapRiskyError != nil {
			return e.MapRiskyError(api, status, content)
		}
		return nil
	case e.MapApiError != nil:
		return e.MapApiError(api, status, content)
	}
	return nil
}

// DataStatusCode is the error code of the HTTP statuses of data vendor APIs, for their MapApiError; 0 for other
// statuses, which the default mapping handles.
func DataStatusCode(status int) int {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return errs.CodeParamInvalid
	case http.StatusUnauthorized:
		return errs.CodeAccKeyError
	case http.StatusPaymentRequired, http.StatusForbidden:
		return errs.CodeForbidden
	case http.StatusNotFound:
		return errs.CodeDataNotFound
	case http.StatusTooManyRequests:
		return errs.CodeRateLimit
	}
	return 0
}

func mapHTTPError(api *Entry, status int) *errs.Error {
	if api != nil && api.Risky && (status == http.StatusRequestTimeout || status >= http.StatusInternalServerError) {
		return errs.NewMsg(errs.CodeExecutionUnknown, "exchange did not confirm whether the trading request executed (HTTP %d)", status)
	}
	code := errs.CodeInvalidRequest
	switch {
	case status == http.StatusUnauthorized:
		code = errs.CodeUnauthorized
	case status == http.StatusForbidden:
		code = errs.CodeForbidden
	case status == http.StatusNotFound:
		code = errs.CodeDataNotFound
	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout:
		code = errs.CodeTimeout
	case status == http.StatusTeapot:
		code = errs.CodeTemporarilyBanned
	case status == http.StatusTooManyRequests:
		code = errs.CodeRateLimit
	case status >= http.StatusInternalServerError:
		code = errs.CodeServerError
	}
	return errs.NewMsg(code, "exchange request failed with HTTP status %d", status)
}

func (e *Exchange) RequestApiRetry(ctx context.Context, endpoint string, params map[string]interface{}, retryNum int) *HttpRes {
	noCache := utils.PopMapVal(params, ParamNoCache, false)
	return e.RequestApiRetryAdv(ctx, endpoint, params, retryNum, !noCache, true)
}

func (e *Exchange) GetCacheKey(endpoint string, params map[string]interface{}) string {
	paramStr, _ := utils.MarshalString(params)
	if api := e.Apis[endpoint]; api != nil {
		// the host is part of the key: testnet, mirrors and stub servers must not share cached responses with production
		paramStr += "|" + e.GetHost(api.Host)
	}
	return fmt.Sprintf("%s_%s_%s.json", e.ID, endpoint, utils.MD5([]byte(paramStr))[:10])
}

func (e *Exchange) CacheApiRes(endpoint string, res *HttpRes) {
	if !res.IsCache {
		api, _ := e.Apis[endpoint]
		if api != nil && api.CacheSecs > 0 {
			e.cacheApiRes(api, res)
		}
	}
}

func (e *Exchange) cacheApiRes(api *Entry, res *HttpRes) {
	cacheText, err_ := utils.MarshalString(&res)
	if err_ != nil {
		log.Error("cache api rsp fail", zap.String("url", res.Url), zap.Error(err_))
	} else {
		err2 := utils.WriteCacheFile(res.CacheKey, cacheText, api.CacheSecs)
		if err2 != nil {
			log.Error("write api rsp cache fail", zap.String("url", res.Url), zap.Error(err2))
		}
	}
}

func (e *Exchange) RequestApiRetryAdv(ctx context.Context, endpoint string, params map[string]interface{}, retryNum int, readCache, writeCache bool) *HttpRes {
	params = utils.SafeParams(params)
	// ParamContext is an out-of-band transport control and must never be sent
	// to a venue. It overrides the legacy caller context before any semaphore,
	// cache, retry, or network work begins.
	if params != nil {
		if override, ok := params[ParamContext].(context.Context); ok && override != nil {
			ctx = override
		}
		delete(params, ParamContext)
		for _, k := range hintParams {
			delete(params, k)
		}
	}
	api, ok := e.Apis[endpoint]
	if !ok {
		return &HttpRes{Error: errs.NewMsg(errs.CodeNotSupport, "%s has no api %s", e.Name, endpoint)}
	}
	debug := utils.PopMapVal(params, ParamDebug, false)
	// 检查是否有缓存
	var cacheKey string
	if (readCache || writeCache) && api.CacheSecs > 0 {
		cacheKey = e.GetCacheKey(endpoint, params) // also without reading: a write must land under the real key
	}
	if readCache && api.CacheSecs > 0 {
		cacheText, err := utils.ReadCacheFile(cacheKey)
		if err != nil && (!(err.Code == errs.CodeExpired && e.NetDisable)) {
			if debug || e.DebugAPI {
				log.Debug("read api cache fail", zap.String("url", api.Path), zap.String("err", err.Short()))
			}
		} else {
			var res = &HttpRes{}
			err_ := utils.UnmarshalString(cacheText, res, utils.JsonNumDefault)
			if err_ != nil {
				log.Warn("unmarshal api cache fail", zap.String("url", api.Path), zap.Error(err_))
			} else {
				res.IsCache = true
				res.CacheKey = cacheKey
				return res
			}
		}
	}
	if api.RawHost == "" || e.onHost != nil {
		// we should recalculate on each time if onHost is provided as it may return a random host
		// 提供onHost时，可能每次请求host不同，需要重新计算
		// resolve into a copy: the Entry is shared by concurrent requests
		cp := *api
		api = &cp
		host := e.GetHost(api.Host)
		if host == "" {
			return &HttpRes{Error: errs.NewMsg(errs.CodeSandboxNotSupport, "host %s unavailable in this environment", api.Host)}
		}
		api.Url = host + "/" + api.Path
		parsed, err_ := url.Parse(api.Url)
		if err_ != nil {
			return &HttpRes{Error: errs.New(errs.CodeRunTime, err_)}
		}
		api.RawHost = parsed.Host
	}
	if e.NetDisable {
		err := errs.NewMsg(errs.CodeNetDisable, fmt.Sprintf("net disabled for %v, fail: %v", e.Name, api.Url))
		return &HttpRes{Error: err}
	}
	tryNum := retryNum + 1
	var rsp *HttpRes
	var sleep = 0
	resynced := false
	for i := 0; i < tryNum; i++ {
		if sleep > 0 {
			if err := waitRequestContext(ctx, time.Second*time.Duration(sleep)); err != nil {
				rsp = requestContextError(ctx)
				break
			}
			sleep = 0
		}
		rsp = e.RequestApi(ctx, cacheKey, api, params, writeCache, debug)
		if rsp.Error != nil {
			// A trading request is only re-sent when the venue proved it did not execute (rate limit, GetRetryWait).
			if rsp.Error.Code == errs.CodeClockSkew && !api.Risky && !resynced {
				// signed again with the offset just measured; a trading request is left to the caller
				resynced = true
				continue
			} else if rsp.Error.Code == errs.CodeNetFail && !api.Risky {
				// 网络错误等待3s重试
				sleep = 3
				log.Warn(fmt.Sprintf("net fail, retry after: %v", sleep))
				continue
			} else if rsp.Status == http.StatusServiceUnavailable && !api.Risky {
				// 交易所服务器过载
				sleep = 3
				log.Warn(fmt.Sprintf("exchange overload, retry after: %v", sleep))
				continue
			} else if rsp.Error.Code == errs.CodeExecutionUnknown &&
				!api.Risky && api.Method == http.MethodGet {
				// Read-only requests can be retried when the exchange reports an
				// indeterminate backend timeout. Never retry risky requests here.
				sleep = 3
				log.Warn(fmt.Sprintf("read request status unknown, retry after: %v, %v", sleep, rsp.Url))
				continue
			} else if rsp.Error.Code == errs.CodeRateLimit || rsp.Error.Code == errs.CodeTemporarilyBanned {
				// 请求过于频繁，随机休息
				retryAfter, hasRetryAfter := rsp.Error.Data.(int64)
				randWait := int(rand.Float32() * 10)
				if hasRetryAfter && retryAfter == 0 {
					sleep = 0
				} else if hasRetryAfter && retryAfter > 0 {
					sleep = int(retryAfter) + randWait
				} else {
					sleep = 30 + randWait
				}
				log.Warn(fmt.Sprintf("%v occur, retry after: %v, %v", rsp.Error.Code, sleep, rsp.Url))
				continue
			} else if e.GetRetryWait != nil {
				// 子交易所根据错误信息返回睡眠时间
				sleep = e.GetRetryWait(rsp.Error)
				if sleep >= 0 {
					log.Info(fmt.Sprintf("server err, retry after: %v", sleep))
					continue
				}
			}
		}
		break
	}
	rsp.CacheKey = cacheKey
	return rsp
}

/*
GetRetryNum
返回失败时重试次数，未设置时默认0
*/
func (e *Exchange) GetRetryNum(key string, defVal int) int {
	if retryNum, ok := e.Retries[key]; ok {
		return retryNum
	}
	return defVal
}

// RetryNum is the retry count of a request: Retries[caller] when configured, else 1 for reads and 0 for trading
// (Risky) endpoints.
func (e *Exchange) RetryNum(caller string, api *Entry) int {
	if api != nil && api.Risky {
		return e.GetRetryNum(caller, 0)
	}
	return e.GetRetryNum(caller, 1)
}

func makeCalcRateLimiterCost(e *Exchange) FuncCalcRateLimiterCost {
	return func(api *Entry, params map[string]interface{}) float64 {
		return api.Cost
	}
}

type FuncSign = func(api *Entry, params map[string]interface{}) *HttpReq

type FuncCalcRateLimiterCost = func(api *Entry, params map[string]interface{}) float64

type FuncMapApiError = func(api *Entry, status int, content string) *errs.Error

type Entry struct {
	Path      string
	Host      string
	RawHost   string
	Url       string
	Method    string
	Cost      float64
	More      map[string]interface{}
	CacheSecs int
	Risky     bool // 危险操作：下单、撤单、修改订单、修改杠杆等
	Auth      bool // private endpoint of the REST pipeline: signed, and Risky unless GET or Safe
	Safe      bool // a private non-GET endpoint that does not trade (e.g. a stream token)
}

type HttpReq struct {
	AccName string
	Url     string
	Method  string
	Headers http.Header
	Body    string
	Private bool // 此请求需要认证信息
	Error   *errs.Error
}

type HttpRes struct {
	AccName  string      `json:"acc_name"`
	Url      string      `json:"url"`
	Status   int         `json:"status"`
	Headers  http.Header `json:"headers"`
	Content  string      `json:"content"`
	Data     string      `json:"data,omitempty"` // payload extracted by Exchange.Unwrap
	IsCache  bool
	CacheKey string
	Error    *errs.Error
}

type ApiRes[T any] struct {
	*HttpRes
	Result T `json:"content"`
}

func GetHostRetryWait(host string, randAdd bool) int64 {
	var waitMS int64
	hostWaitLock.Lock()
	if until, ok := HostRetryWaits[host]; ok {
		waitMS = until - bntp.UTCStamp()
		if waitMS < 0 {
			delete(HostRetryWaits, host)
		} else if randAdd && waitMS > 0 {
			// 随机增加10s内延迟，避免全部同一时间发起
			randWait := int64(rand.Float32() * 10000)
			waitMS += randWait
		}
	}
	hostWaitLock.Unlock()
	return waitMS
}

func SetHostRetryWait(host string, waitMS int64) {
	hostWaitLock.Lock()
	HostRetryWaits[host] = bntp.UTCStamp() + waitMS
	hostWaitLock.Unlock()
}

func GetHostFlowChan(host string) chan struct{} {
	hostFlowLock.Lock()
	out, ok := hostFlowChans[host]
	if !ok {
		out = make(chan struct{}, HostHttpConcurr)
		hostFlowChans[host] = out
	}
	hostFlowLock.Unlock()
	return out
}

// CallApi requests an endpoint and returns the response body, or with Unwrap its payload. The retry count is
// params[ParamRetry] or RetryNum(caller); responses are cached (OptApiCaches) only for venues with Unwrap, whose
// business errors are known before caching.
func (e *Exchange) CallApi(caller, method string, params map[string]interface{}) (string, *errs.Error) {
	params = maps.Clone(params)
	tryNum := utils.PopMapVal(params, ParamRetry, -1)
	if tryNum < 0 {
		tryNum = e.RetryNum(caller, e.Apis[method])
	}
	noCache := utils.PopMapVal(params, ParamNoCache, false)
	cache := e.Unwrap != nil
	res := e.RequestApiRetryAdv(context.Background(), method, params, tryNum, cache && !noCache, cache)
	if res.Error != nil {
		return "", res.Error
	}
	if cache {
		return res.Data, nil
	}
	return res.Content, nil
}

type HttpHeader http.Header

func (h HttpHeader) MarshalLogObject(enc zapcore.ObjectEncoder) error {
	for k, v := range h {
		value := strings.Join(v, ",")
		if isSecretKey(k) {
			value = "[redacted]"
		}
		enc.AddString(k, value)
	}
	return nil
}
