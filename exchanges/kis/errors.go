package kis

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// kisCodes maps the gateway error codes (msg_cd / error_code) to neutral codes.
var kisCodes = map[string]int{
	"EGW00201": errs.CodeRateLimit,    // per second request limit exceeded
	"EGW00133": errs.CodeRateLimit,    // token issuance is limited to once a minute
	"EGW00121": errs.CodeUnauthorized, // invalid token
	"EGW00123": errs.CodeUnauthorized, // expired token
	"EGW00103": errs.CodeAccKeyError,  // invalid app key
	"EGW00105": errs.CodeAccKeyError,  // invalid app secret
	"EGW00304": errs.CodeAccKeyError,  // invalid app secret (customer identification key)
	"EGW00002": errs.CodeServerError,
}

// errMap: the gateway codes, else the Korean business message (msg1).
var errMap = banexg.ErrMap{Codes: kisCodes, Words: []banexg.ErrWords{
	{Code: errs.CodeInsufficientFunds, Any: []string{"주문가능금액", "주문가능수량", "잔고부족", "매도가능수량"}},
	{Code: errs.CodePrecisionViolation, Any: []string{"호가단위"}},
	{Code: errs.CodeOrderNotCancelable, Any: []string{"정정취소가능", "취소가능"}},
	{Code: errs.CodeOrderNotFound, Any: []string{"원주문"}},
	{Code: errs.CodeSymbolInvalid, Any: []string{"종목코드"}},
	{Code: errs.CodeMarketUnavailable, Any: []string{"거래정지", "장종료", "장운영", "주문시간", "영업일"}},
	{Code: errs.CodeOrderRejected, Any: []string{"상한가", "하한가"}},
	{Code: errs.CodeForbidden, Any: []string{"권한"}},
}}

// parseFailure extracts the error code and message of a response body: {"rt_cd":"1","msg_cd":..,"msg1":..} for
// business failures, {"error_code":..,"error_description":..} for rejections by the gateway.
func parseFailure(content string) (code, msg string, failed bool) {
	var rsp envelope
	if json.Unmarshal([]byte(content), &rsp) != nil {
		return "", "", false
	}
	if rsp.ErrCode != "" {
		return rsp.ErrCode, rsp.ErrDesc, true
	}
	return rsp.MsgCd, rsp.Msg1, rsp.RtCd != "" && rsp.RtCd != "0"
}

func mapFailure(api *banexg.Entry, code, msg string) *errs.Error {
	res := errMap.New(code, msg).Code
	if res == errs.CodeExchangeError && api != nil && api.Risky {
		res = errs.CodeOrderRejected
	}
	return errs.NewMsg(res, "%s: %s", code, msg)
}

// mapApiError turns failed HTTP responses into neutral errors. KIS answers failures of every kind with HTTP 500
// (or 403 from the gateway) and a body naming the cause; a trading request that failed without one may have executed.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	code, msg, failed := parseFailure(content)
	if failed && code != "" {
		return mapFailure(api, code, msg)
	}
	return nil // let the shared HTTP status mapping decide
}

// mapBodyError maps business failures that arrive with HTTP 200 (rt_cd other than 0).
func mapBodyError(api *banexg.Entry, status int, content string) *errs.Error {
	if code, msg, failed := parseFailure(content); failed {
		return mapFailure(api, code, msg)
	}
	return nil
}
