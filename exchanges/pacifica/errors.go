package pacifica

import (
	"net/http"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// bizCodes maps the business error codes (HTTP 422, field `code`) to neutral codes. Codes that are not listed
// (vaults, games, TWAP, withdrawals ...) become CodeExchangeError.
var bizCodes = map[int]int{
	1: errs.CodeAccKeyError, 3: errs.CodeSymbolInvalid, 4: errs.CodePrecisionViolation, 5: errs.CodeInsufficientFunds,
	6: errs.CodeOrderNotFound, 7: errs.CodeOrderRejected, 8: errs.CodeOrderRejected, 10: errs.CodeRiskLimit,
	11: errs.CodeLeverageInvalid, 12: errs.CodePositionModeConflict, 13: errs.CodeOrderRejected,
	16: errs.CodeOrderRejected, 17: errs.CodeOrderRejected, 18: errs.CodeOrderRejected, 19: errs.CodeOrderRejected,
	20: errs.CodeOrderRejected, 21: errs.CodeReduceOnlyRejected, 22: errs.CodeReduceOnlyRejected,
	23: errs.CodeReduceOnlyRejected, 25: errs.CodeOrderRejected, 28: errs.CodeInsufficientMargin,
	30: errs.CodeOrderRejected, 36: errs.CodeDuplicateRequest, 37: errs.CodeOrderNotFound,
	38: errs.CodeMarketUnavailable, 41: errs.CodeRiskLimit, 51: errs.CodeNotSupport, 52: errs.CodePrecisionViolation,
	53: errs.CodeOrderRejected, 59: errs.CodePrecisionViolation, 62: errs.CodeInsufficientFunds,
	106: errs.CodeParamInvalid, 107: errs.CodeParamInvalid, 119: errs.CodeMarketUnavailable,
	122: errs.CodeReduceOnlyRejected, 131: errs.CodeParamInvalid, 134: errs.CodeOrderRejected,
}

// errorBody is the error envelope of REST responses and WebSocket action responses.
type errorBody struct {
	Success *bool       `json:"success"`
	Error   utils.Str   `json:"error"`
	Err     utils.Str   `json:"err"`
	Code    utils.Num   `json:"code"`
	ErrorID utils.Str   `json:"error_id"`
	Details interface{} `json:"details"`
}

func (b *errorBody) message() string {
	if b.Err != "" {
		return string(b.Err)
	}
	return string(b.Error)
}

// newError classifies an error: status is the HTTP status (or the `code` of a WebSocket frame), id the `error_id`,
// code the body code (the business code when status is 422).
func newError(status, code int, id, msg string, risky bool) *errs.Error {
	lower := strings.ToLower(msg)
	c := errs.CodeExchangeError
	switch {
	case status == http.StatusTooManyRequests:
		c = errs.CodeRateLimit
	case status == http.StatusUnprocessableEntity || status == 420:
		if v, ok := bizCodes[code]; ok {
			c = v
		}
	case strings.HasPrefix(id, "signature_") || id == "signer_invalid" || id == "signed_message_invalid" || status == 401 || status == 402:
		c = errs.CodeAccKeyError
		if id == "signature_expired" {
			c = errs.CodeExpired
		}
	case status == http.StatusForbidden:
		c = errs.CodeAccountRestricted
	case status == http.StatusNotFound:
		c = errs.CodeDataNotFound
	case status >= http.StatusInternalServerError && risky:
		return errs.NewMsg(errs.CodeExecutionUnknown, "exchange did not confirm whether the trading request executed")
	case status >= http.StatusInternalServerError:
		c = errs.CodeServerError
	case status == http.StatusBadRequest:
		c = errs.CodeInvalidRequest
		switch {
		case strings.Contains(lower, "order not found"):
			c = errs.CodeOrderNotFound
		case strings.Contains(lower, "tick") || strings.Contains(lower, "lot size") || strings.Contains(lower, "multiple of"):
			c = errs.CodePrecisionViolation
		}
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return errs.NewMsg(c, "%s", msg)
}

// mapApiError turns failed HTTP responses into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var b errorBody
	_ = utils.UnmarshalTo([]byte(content), &b)
	risky := api != nil && api.Risky
	if status == http.StatusForbidden && b.message() == "" {
		return nil // CloudFront / geo block pages are not JSON: use the generic mapping
	}
	return newError(status, int(b.Code), string(b.ErrorID), b.message(), risky)
}

// mapBodyError reports `success:false` answers that arrive with HTTP 2xx.
func mapBodyError(api *banexg.Entry, status int, content string) *errs.Error {
	var b errorBody
	if utils.UnmarshalTo([]byte(content), &b) != nil || b.Success == nil || *b.Success {
		return nil
	}
	st := int(b.Code)
	if st < 400 {
		st = http.StatusUnprocessableEntity // a business code
	}
	return newError(st, int(b.Code), string(b.ErrorID), b.message(), false)
}
