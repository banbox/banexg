package grvt

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

type errBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

// errCodes maps GRVT error codes (api-docs / ccxt grvt exceptions table) to standard codes.
var errCodes = map[int]int{
	1000: errs.CodeUnauthorized, 1001: errs.CodeForbidden, 1002: errs.CodeServerError, 1003: errs.CodeInvalidRequest,
	1004: errs.CodeDataNotFound, 1005: errs.CodeServerError, 1006: errs.CodeRateLimit, 1008: errs.CodeForbidden,
	1009: errs.CodeMarketUnavailable, 1012: errs.CodeInvalidRequest, 1400: errs.CodeAccountRestricted,
	2000: errs.CodeAccKeyError, 2001: errs.CodeSignFail, 2002: errs.CodeSignFail, 2003: errs.CodeAccKeyError,
	2004: errs.CodeSignFail, 2005: errs.CodeSignFail, 2006: errs.CodeSignFail, 2007: errs.CodeSignFail, 2008: errs.CodeSignFail,
	2012: errs.CodeDuplicateRequest, 2060: errs.CodeSymbolInvalid, 2061: errs.CodeSymbolInvalid,
	2062: errs.CodePrecisionViolation, 2064: errs.CodePrecisionViolation, 2065: errs.CodePrecisionViolation,
	2080: errs.CodeInsufficientMargin, 2081: errs.CodeRiskLimit, 2083: errs.CodeRiskLimit, 2090: errs.CodeRiskLimit,
	2100: errs.CodeLeverageInvalid, 2107: errs.CodeLeverageInvalid, 2108: errs.CodeLeverageInvalid,
	2102: errs.CodePositionModeConflict, 2103: errs.CodePositionModeConflict, 2104: errs.CodePositionModeConflict,
	2105: errs.CodePositionModeConflict, 2400: errs.CodeReduceOnlyRejected, 2401: errs.CodeReduceOnlyRejected,
	2402: errs.CodeReduceOnlyRejected, 3000: errs.CodeSymbolInvalid, 3021: errs.CodeParamRequired, 3031: errs.CodeParamInvalid,
	4000: errs.CodeInsufficientFunds,
}

func newError(b *errBody) *errs.Error {
	code, ok := errCodes[b.Code]
	if !ok {
		switch {
		case b.Code >= 2010 && b.Code < 2120:
			code = errs.CodeOrderRejected
		default:
			code = errs.CodeExchangeError
		}
	}
	return errs.NewMsg(code, "grvt error %d: %s", b.Code, b.Message)
}

// mapHTTPError maps non-2xx responses; GRVT returns {"code","message","status"} for rejected requests.
func mapHTTPError(api *banexg.Entry, status int, content string) *errs.Error {
	var body errBody
	if json.Unmarshal([]byte(content), &body) == nil && body.Code != 0 {
		return newError(&body)
	}
	return nil // fall back to the status based mapping of the root
}

// mapBodyError catches rejections delivered inside a 2xx body.
func mapBodyError(_ *banexg.Entry, _ int, content string) *errs.Error {
	var body errBody
	if json.Unmarshal([]byte(content), &body) == nil && body.Code != 0 {
		return newError(&body)
	}
	return nil
}
