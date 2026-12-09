package deribit

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// maxErrBody bounds the responses scanned for an error: error replies are small, data replies can be megabytes.
const maxErrBody = 4096

// errCodes maps Deribit error codes (https://docs.deribit.com/articles/errors) to exchange-neutral codes.
var errCodes = map[int]int{
	10000: errs.CodeAccKeyError, 13004: errs.CodeAccKeyError, 13009: errs.CodeAccKeyError, 13010: errs.CodeAccKeyError,
	13021: errs.CodeForbidden, 11042: errs.CodeForbidden, 13403: errs.CodeForbidden, 13031: errs.CodeForbidden,
	10019: errs.CodeAccountRestricted, 11098: errs.CodeAccountRestricted, 12003: errs.CodeAccountRestricted,
	10028: errs.CodeRateLimit, 10066: errs.CodeRateLimit, 10047: errs.CodeRateLimit,
	10009: errs.CodeInsufficientFunds, 10039: errs.CodeInsufficientFunds,
	10004: errs.CodeOrderNotFound, 10029: errs.CodeOrderNotFound,
	10010: errs.CodeOrderNotCancelable, 11044: errs.CodeOrderNotCancelable, 11008: errs.CodeOrderNotCancelable,
	10045: errs.CodeOrderNotCancelable, 10046: errs.CodeOrderNotCancelable,
	10020: errs.CodeSymbolInvalid, 13020: errs.CodeSymbolInvalid,
	10012: errs.CodeMarketUnavailable, 13019: errs.CodeMarketUnavailable, 10041: errs.CodeMarketUnavailable,
	10026: errs.CodePrecisionViolation, 10043: errs.CodePrecisionViolation, 10044: errs.CodePrecisionViolation,
	10027: errs.CodePrecisionViolation,
	10002: errs.CodeOrderRejected, 10003: errs.CodeOrderRejected, 10005: errs.CodeOrderRejected, 10006: errs.CodeOrderRejected,
	10007: errs.CodeOrderRejected, 10011: errs.CodeOrderRejected, 10032: errs.CodeOrderRejected, 13030: errs.CodeOrderRejected,
	11030: errs.CodeOrderRejected, 11035: errs.CodeOrderRejected, 11036: errs.CodeOrderRejected,
	11054: errs.CodeOrderWouldTrigger, 11021: errs.CodeOrderWouldTrigger,
	10013: errs.CodeRiskLimit, 10014: errs.CodeRiskLimit, 10015: errs.CodeRiskLimit, 10016: errs.CodeRiskLimit,
	10017: errs.CodeRiskLimit, 10018: errs.CodeRiskLimit, 10037: errs.CodeRiskLimit, 10038: errs.CodeRiskLimit,
	11013: errs.CodeRiskLimit, 11022: errs.CodeRiskLimit,
	10021: errs.CodeParamInvalid, 10023: errs.CodeParamInvalid, 10025: errs.CodeParamInvalid, 10031: errs.CodeParamInvalid,
	11029: errs.CodeParamInvalid, 11043: errs.CodeParamInvalid, 11049: errs.CodeParamInvalid, 11050: errs.CodeParamInvalid,
	11047: errs.CodeParamInvalid, 11055: errs.CodeParamInvalid, 13016: errs.CodeParamInvalid, -32602: errs.CodeParamInvalid,
	-32600: errs.CodeInvalidRequest, -32601: errs.CodeNotSupport, 10033: errs.CodeNotSupport,
	10040: errs.CodeSystemBusy, 11051: errs.CodeSystemBusy, 13028: errs.CodeSystemBusy,
	11094: errs.CodeServerError,
}

func newRpcError(e *rpcError) *errs.Error {
	code, ok := errCodes[e.Code]
	text := strings.ToLower(e.Message + " " + e.Data.Reason)
	switch {
	case strings.Contains(text, "reduce_only"): // invalid_reduce_only_order (11030) and friends
		code = errs.CodeReduceOnlyRejected
	case e.Code == -32602 && (strings.Contains(text, "contract size") || strings.Contains(text, "tick size")):
		code = errs.CodePrecisionViolation // "must be a multiple of contract size" / "must conform to tick size"
	case strings.Contains(text, "rate_throttle"): // matching engine throttle, reported as 11030 other_reject
		code = errs.CodeRateLimit
	case strings.Contains(text, "connection_not_ready"): // matching engine connection not up yet, retryable
		code = errs.CodeSystemBusy
	case !ok:
		code = errs.CodeExchangeError
	}
	msg := e.Message
	if e.Data.Reason != "" {
		msg += ": " + e.Data.Reason
	}
	if e.Data.Param != "" {
		msg += " (" + e.Data.Param + ")"
	}
	return errs.NewMsg(code, "%s", msg)
}

// mapError extracts the JSON-RPC error of a response body; nil when the body carries none.
// Deribit answers failed calls with HTTP 400 (unwrap reports an error in a 2xx body).
func mapError(api *banexg.Entry, status int, content string) *errs.Error {
	if len(content) > maxErrBody || !strings.Contains(content, `"error"`) {
		return nil
	}
	var rsp rpcRsp
	if utils.UnmarshalString(content, &rsp, utils.JsonNumDefault) != nil || rsp.Error == nil {
		return nil
	}
	return newRpcError(rsp.Error)
}
