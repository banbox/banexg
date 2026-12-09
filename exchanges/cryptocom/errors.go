package cryptocom

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// maxErrBody bounds the responses scanned for an error: error replies are small, data replies can be megabytes.
const maxErrBody = 4096

// errCodes maps the reason codes of "Response and Reason Codes" in the API reference to exchange-neutral codes.
var errCodes = map[int]int{
	202: errs.CodeAccountRestricted, 401: errs.CodeAccountRestricted, 406: errs.CodeAccountRestricted,
	408: errs.CodeAccountRestricted, 409: errs.CodeAccountRestricted, 410: errs.CodeAccountRestricted,
	411: errs.CodeAccountRestricted, 412: errs.CodeAccountRestricted, 615: errs.CodeAccountRestricted,
	204: errs.CodeDuplicateRequest, 205: errs.CodeDuplicateRequest, 40006: errs.CodeDuplicateRequest,
	206: errs.CodeMarketUnavailable, 207: errs.CodeMarketUnavailable, 208: errs.CodeMarketUnavailable,
	222: errs.CodeMarketUnavailable, 309: errs.CodeMarketUnavailable,
	209: errs.CodeSymbolInvalid,
	211: errs.CodeParamInvalid, 212: errs.CodeParamInvalid, 213: errs.CodeParamInvalid, 214: errs.CodeParamInvalid,
	215: errs.CodeParamInvalid, 216: errs.CodeParamInvalid, 217: errs.CodeParamInvalid, 218: errs.CodeParamInvalid,
	219: errs.CodeParamInvalid, 220: errs.CodeParamInvalid, 221: errs.CodeParamInvalid, 227: errs.CodeParamInvalid,
	228: errs.CodeParamInvalid, 229: errs.CodeParamInvalid, 230: errs.CodeParamInvalid, 308: errs.CodeParamInvalid,
	40003: errs.CodeParamInvalid, 40004: errs.CodeParamInvalid, 40005: errs.CodeParamInvalid,
	40001: errs.CodeInvalidRequest, 40102: errs.CodeInvalidRequest, 40002: errs.CodeNotSupport,
	225: errs.CodeLeverageInvalid, 226: errs.CodeLeverageInvalid, 501: errs.CodeLeverageInvalid,
	224: errs.CodeOrderRejected, 304: errs.CodeOrderRejected, 305: errs.CodeOrderRejected, 310: errs.CodeOrderRejected,
	311: errs.CodeOrderRejected, 312: errs.CodeOrderRejected, 313: errs.CodeOrderRejected, 314: errs.CodeOrderRejected,
	315: errs.CodeOrderRejected, 415: errs.CodeOrderRejected, 606: errs.CodeOrderRejected, 43003: errs.CodeOrderRejected,
	43004: errs.CodeOrderRejected, 43012: errs.CodeOrderRejected, 120009: errs.CodeOrderRejected,
	43005: errs.CodeOrderWouldTrigger,
	1110:  errs.CodeReduceOnlyRejected,
	302:   errs.CodeRiskLimit, 303: errs.CodeRiskLimit, 318: errs.CodeRiskLimit, 319: errs.CodeRiskLimit,
	306: errs.CodeInsufficientFunds,
	301: errs.CodeInsufficientMargin, 320: errs.CodeInsufficientMargin, 321: errs.CodeInsufficientMargin,
	201: errs.CodeDataNotFound, 317: errs.CodeDataNotFound,
	316: errs.CodeOrderNotCancelable, 307: errs.CodeOrderNotCancelable, 130008: errs.CodeOrderNotCancelable,
	40401: errs.CodeOrderNotFound,
	40101: errs.CodeAccKeyError, 40103: errs.CodeForbidden, 40104: errs.CodeForbidden,
	40107: errs.CodeRateLimit, 42901: errs.CodeRateLimit,
	40801: errs.CodeTimeout, 50001: errs.CodeServerError, 9010001: errs.CodeSystemBusy,
}

// definite codes tell that a trading request was not executed even when the HTTP status is 5xx
// (insufficient balance is answered with HTTP 500).
func isUnknownOutcome(code int) bool {
	_, ok := errCodes[code]
	return !ok || code == 50001 || code == 40801
}

func newCodeError(code int, message string) *errs.Error {
	ec, ok := errCodes[code]
	if !ok {
		ec = errs.CodeExchangeError
	}
	if message == "" {
		message = "request failed"
	}
	return errs.NewMsg(ec, "%s (code %d)", message, code)
}

// mapError extracts the reason code of a response body; nil when the body carries no error. Crypto.com answers
// failed calls with HTTP 4xx/5xx (and some failures, NOT_FOUND or STP, with HTTP 200, which unwrap reports).
func mapError(_ *banexg.Entry, _ int, content string) *errs.Error {
	if head := parseHead(content); head != nil && head.Code != 0 {
		return newCodeError(int(head.Code), head.Message)
	}
	return nil
}

func parseHead(content string) *rspHead {
	if len(content) > maxErrBody || !strings.Contains(content, `"code"`) {
		return nil
	}
	var h rspHead
	if utils.UnmarshalString(content, &h, utils.JsonNumDefault) != nil {
		return nil
	}
	return &h
}

// mapRiskyError: a 5xx on a trading request is definite only for codes that prove it was not executed.
func mapRiskyError(_ *banexg.Entry, _ int, content string) *errs.Error {
	if head := parseHead(content); head != nil && head.Code != 0 && !isUnknownOutcome(int(head.Code)) {
		return newCodeError(int(head.Code), head.Message)
	}
	return nil
}
