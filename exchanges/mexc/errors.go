package mexc

import (
	"encoding/json"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// errCodes maps MEXC spot (api/v3) and futures (api/v1) error codes to exchange-neutral codes.
// Sources: spot-v3/error-code, futures/error-code and ccxt's mexc exceptions table.
var errCodes = map[int]int{
	-2011: errs.CodeOrderNotFound, 2040: errs.CodeOrderNotFound, 700004: errs.CodeParamRequired,
	2041: errs.CodeOrderNotCancelable,
	401:  errs.CodeAccKeyError, 402: errs.CodeAccKeyError, 602: errs.CodeAccKeyError,
	700001: errs.CodeAccKeyError, 700002: errs.CodeAccKeyError, 700003: errs.CodeAccKeyError, 10072: errs.CodeAccKeyError,
	10073: errs.CodeAccKeyError, 1000: errs.CodeAccKeyError,
	403: errs.CodeForbidden, 406: errs.CodeForbidden, 511: errs.CodeForbidden, 700006: errs.CodeForbidden,
	700007: errs.CodeForbidden, 701: errs.CodeForbidden, 702: errs.CodeForbidden, 703: errs.CodeForbidden,
	704: errs.CodeForbidden, 30020: errs.CodeForbidden,
	429: errs.CodeRateLimit, 510: errs.CodeRateLimit,
	10101: errs.CodeInsufficientFunds, 30004: errs.CodeInsufficientFunds, 30005: errs.CodeInsufficientFunds,
	2005:  errs.CodeInsufficientMargin,
	10007: errs.CodeSymbolInvalid, 30014: errs.CodeSymbolInvalid, 30021: errs.CodeSymbolInvalid,
	730001: errs.CodeSymbolInvalid, -1121: errs.CodeSymbolInvalid, 1001: errs.CodeSymbolInvalid,
	30000: errs.CodeMarketUnavailable, 30016: errs.CodeMarketUnavailable,
	30001: errs.CodeOrderRejected, 30002: errs.CodeOrderRejected, 30003: errs.CodeOrderRejected,
	30010: errs.CodeOrderRejected, 30018: errs.CodeOrderRejected, 30019: errs.CodeOrderRejected,
	30025: errs.CodeOrderRejected, 30029: errs.CodeOrderRejected, 30032: errs.CodeOrderRejected,
	30035: errs.CodeOrderRejected, 30041: errs.CodeOrderRejected, 1002: errs.CodeOrderRejected,
	2003: errs.CodeOrderRejected, 2009: errs.CodeOrderRejected,
	27:    errs.CodeOrderRejected,
	10096: errs.CodePrecisionViolation,
	30027: errs.CodeRiskLimit, 30028: errs.CodeRiskLimit, 10098: errs.CodeRiskLimit,
	60005: errs.CodeAccountRestricted, 70011: errs.CodeAccountRestricted, 730100: errs.CodeAccountRestricted,
	603: errs.CodeDuplicateRequest, 2042: errs.CodeDuplicateRequest, // 2042: futures "Duplicate order ID" (externalOid)
	500: errs.CodeServerError, 20002: errs.CodeServerError,
	501: errs.CodeSystemBusy, 503: errs.CodeSystemBusy, 604: errs.CodeSystemBusy, 801: errs.CodeSystemBusy,
	11444: errs.CodeSystemBusy,
	504:   errs.CodeTimeout,
	400:   errs.CodeParamInvalid, 513: errs.CodeParamInvalid, 601: errs.CodeParamInvalid, 600: errs.CodeParamInvalid,
	33333: errs.CodeParamInvalid, 44444: errs.CodeParamInvalid, 730002: errs.CodeParamInvalid,
	700008: errs.CodeParamInvalid, -1128: errs.CodeParamInvalid, 10102: errs.CodeParamInvalid,
	10095: errs.CodeParamInvalid, 10097: errs.CodeParamInvalid,
}

// newError converts a MEXC code/message pair into a neutral error.
func newError(code int, msg string) *errs.Error {
	neutral, ok := errCodes[code]
	if !ok {
		neutral = errs.CodeExchangeError
	}
	return errs.NewMsg(neutral, "%s", msg)
}

// apiError is the error envelope shared by spot ({"code","msg"}) and futures ({"success":false,"code","message"}).
type apiError struct {
	Success *bool      `json:"success"`
	Code    *utils.Num `json:"code"`
	Msg     string     `json:"msg"`
	Message string     `json:"message"`
}

// checkBody reports a failure carried in a successful HTTP response (futures always, spot sometimes).
func checkBody(content string) *errs.Error {
	var rsp apiError
	if len(content) == 0 || content[0] != '{' || json.Unmarshal([]byte(content), &rsp) != nil {
		return nil
	}
	code := 0
	if rsp.Code != nil {
		code = int(*rsp.Code)
	}
	failed := rsp.Success != nil && !*rsp.Success || rsp.Success == nil && rsp.Code != nil && code != 0 && code != 200
	if !failed {
		return nil
	}
	msg := rsp.Msg
	if msg == "" {
		msg = rsp.Message
	}
	return newError(code, msg)
}

// mapApiError turns failed HTTP responses into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	return checkBody(content)
}
