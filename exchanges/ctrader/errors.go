package ctrader

import (
	"strings"

	"github.com/banbox/banexg/errs"
)

// errorCodes maps ProtoOAErrorCode / ProtoErrorCode names to neutral error codes. Unlisted codes are CodeExchangeError.
var errorCodes = map[string]int{
	"OA_AUTH_TOKEN_EXPIRED": errs.CodeUnauthorized, "CH_ACCESS_TOKEN_INVALID": errs.CodeUnauthorized,
	"CH_CLIENT_AUTH_FAILURE": errs.CodeUnauthorized, "CH_CLIENT_NOT_AUTHENTICATED": errs.CodeUnauthorized,
	"ACCOUNT_NOT_AUTHORIZED": errs.CodeUnauthorized, "CH_OA_CLIENT_NOT_FOUND": errs.CodeUnauthorized,
	"CH_CLIENT_ALREADY_AUTHENTICATED": errs.CodeNoChange, "ALREADY_LOGGED_IN": errs.CodeNoChange,
	"CH_CTID_TRADER_ACCOUNT_NOT_FOUND": errs.CodeAccKeyError, "RET_NO_SUCH_LOGIN": errs.CodeAccKeyError,
	"RET_ACCOUNT_DISABLED": errs.CodeAccountRestricted, "TRADING_DISABLED": errs.CodeAccountRestricted,
	"TRADING_NOT_ALLOWED": errs.CodeAccountRestricted, "CHANNEL_IS_BLOCKED": errs.CodeForbidden,
	"REQUEST_FREQUENCY_EXCEEDED": errs.CodeRateLimit, "BLOCKED_PAYLOAD_TYPE": errs.CodeRateLimit,
	"CONNECTIONS_LIMIT_EXCEEDED":  errs.CodeRateLimit,
	"SERVER_IS_UNDER_MAINTENANCE": errs.CodeServerError, "CH_SERVER_NOT_REACHABLE": errs.CodeServerError,
	"CANT_ROUTE_REQUEST": errs.CodeServerError,
	"TIMEOUT_ERROR":      errs.CodeTimeout, "PENDING_EXECUTION": errs.CodeExecutionUnknown,
	"INVALID_REQUEST": errs.CodeParamInvalid, "UNSUPPORTED_MESSAGE": errs.CodeNotSupport, "FRAME_TOO_LONG": errs.CodeParamInvalid,
	"INCORRECT_BOUNDARIES": errs.CodeParamInvalid,
	"ENTITY_NOT_FOUND":     errs.CodeOrderNotFound, "POSITION_NOT_FOUND": errs.CodeOrderNotFound, "ORDER_NOT_FOUND": errs.CodeOrderNotFound,
	"POSITION_NOT_OPEN": errs.CodeReduceOnlyRejected,
	"SYMBOL_NOT_FOUND":  errs.CodeSymbolInvalid, "UNKNOWN_SYMBOL": errs.CodeSymbolInvalid,
	"MARKET_CLOSED": errs.CodeMarketUnavailable, "SYMBOL_HAS_HOLIDAY": errs.CodeMarketUnavailable, "NO_QUOTES": errs.CodeMarketUnavailable,
	"NOT_ENOUGH_MONEY":     errs.CodeInsufficientMargin,
	"MAX_EXPOSURE_REACHED": errs.CodeRiskLimit, "TOO_MANY_POSITIONS": errs.CodeRiskLimit,
	"TRADING_BAD_VOLUME":     errs.CodePrecisionViolation,
	"UNABLE_TO_CANCEL_ORDER": errs.CodeOrderNotCancelable,
	"POSITION_LOCKED":        errs.CodeOrderRejected, "TRADING_BAD_STOPS": errs.CodeOrderRejected, "TRADING_BAD_PRICES": errs.CodeOrderRejected,
	"TRADING_BAD_STAKE": errs.CodeOrderRejected, "PROTECTION_IS_TOO_CLOSE_TO_MARKET": errs.CodeOrderRejected,
	"TRADING_BAD_EXPIRATION_DATE": errs.CodeOrderRejected, "UNABLE_TO_AMEND_ORDER": errs.CodeOrderRejected,
	"CONCURRENT_MODIFICATION": errs.CodeOrderRejected, "SHORT_SELLING_NOT_ALLOWED": errs.CodeOrderRejected,
	"WORSE_GSL_NOT_ALLOWED": errs.CodeOrderRejected,
}

// apiError converts an error response (ProtoOAErrorRes, ProtoErrorRes, a rejected execution event or a
// ProtoOAOrderErrorEvent) into a neutral error.
func apiError(code, desc string) *errs.Error {
	c, ok := errorCodes[code]
	if !ok {
		c = errs.CodeExchangeError
	}
	msg := code
	if desc != "" {
		msg += ": " + desc
	}
	return errs.NewMsg(c, "%s", msg)
}

// isUnauthorized reports an authentication error (bad or expired token).
func isUnauthorized(err *errs.Error) bool {
	return err != nil && err.Code == errs.CodeUnauthorized
}

func hasCode(err *errs.Error, code string) bool {
	return err != nil && strings.HasPrefix(err.Message(), code)
}
