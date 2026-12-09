package backpack

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// errCodes maps Backpack ApiErrorCode values to exchange-neutral codes.
var errCodes = map[string]int{
	"ACCOUNT_DEACTIVATED": errs.CodeAccountRestricted, "ACCOUNT_LIQUIDATING": errs.CodeAccountRestricted,
	"BORROW_LIMIT": errs.CodeRiskLimit, "POSITION_LIMIT": errs.CodeRiskLimit,
	"BORROW_REQUIRES_LEND_REDEEM": errs.CodeInsufficientFunds,
	"INSUFFICIENT_FUNDS":          errs.CodeInsufficientFunds, "INSUFFICIENT_SUPPLY": errs.CodeInsufficientFunds,
	"INSUFFICIENT_MARGIN": errs.CodeInsufficientMargin, "MAX_LEVERAGE_REACHED": errs.CodeInsufficientMargin,
	// codes that ccxt lists but the OpenAPI spec does not
	"INVALID_SIGNATURE": errs.CodeAccKeyError, "TRADING_PAUSED": errs.CodeMarketUnavailable,
	"LEND_LIMIT": errs.CodeRiskLimit, "LEND_REQUIRES_BORROW_REPAY": errs.CodeInsufficientFunds,
	"FORBIDDEN": errs.CodeForbidden, "WRONG_ORGANIZATION": errs.CodeForbidden,
	"UNAUTHORIZED":  errs.CodeAccKeyError,
	"INVALID_ASSET": errs.CodeSymbolInvalid, "INVALID_MARKET": errs.CodeSymbolInvalid, "INVALID_SYMBOL": errs.CodeSymbolInvalid,
	"INVALID_ORDER": errs.CodeOrderRejected, "ORDER_LIMIT": errs.CodeOrderRejected,
	"INVALID_PRICE": errs.CodePrecisionViolation, "INVALID_QUANTITY": errs.CodePrecisionViolation,
	"INVALID_CLIENT_REQUEST": errs.CodeParamInvalid, "INVALID_RANGE": errs.CodeParamInvalid,
	"INVALID_POSITION_ID": errs.CodeParamInvalid, "INVALID_SOURCE": errs.CodeParamInvalid,
	"INVALID_TWO_FACTOR_CODE": errs.CodeAccKeyError,
	"RESOURCE_NOT_FOUND":      errs.CodeOrderNotFound,
	"MAINTENANCE":             errs.CodeMarketUnavailable, "TOO_EARLY": errs.CodeSystemBusy,
	"SERVER_ERROR":      errs.CodeServerError,
	"TOO_MANY_REQUESTS": errs.CodeRateLimit,
}

// newError converts a Backpack {code, message} pair into a neutral error.
func newError(code, message string, risky bool) *errs.Error {
	if code == "TIMEOUT" { // the order may still have been executed
		if risky {
			return errs.NewMsg(errs.CodeExecutionUnknown, "exchange did not confirm whether the trading request executed")
		}
		return errs.NewMsg(errs.CodeTimeout, "%s", message)
	}
	c, ok := errCodes[code]
	if !ok {
		c = errs.CodeExchangeError
	}
	lower := strings.ToLower(message)
	switch {
	case code == "INVALID_CLIENT_REQUEST" && (strings.Contains(lower, "signature") || strings.Contains(lower, "timestamp") || strings.Contains(lower, "window")):
		c = errs.CodeAccKeyError
	case code == "INVALID_CLIENT_REQUEST" && strings.Contains(lower, "client") && strings.Contains(lower, "already"):
		c = errs.CodeDuplicateRequest
	case strings.Contains(lower, "reduce"):
		c = errs.CodeReduceOnlyRejected
	}
	return errs.NewMsg(c, "%s", message)
}

// mapApiError turns failed HTTP responses ({"code":..., "message":...}) into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	risky := api != nil && api.Risky
	var rsp struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if utils.UnmarshalString(content, &rsp, utils.JsonNumDefault) != nil || rsp.Code == "" {
		return nil
	}
	return newError(rsp.Code, rsp.Message, risky)
}
