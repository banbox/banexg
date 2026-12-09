package gate

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// errLabelCodes maps Gate error labels to exchange-neutral codes.
var errLabelCodes = map[string]int{
	"INVALID_KEY": errs.CodeAccKeyError, "INVALID_CREDENTIALS": errs.CodeAccKeyError,
	"INVALID_SIGNATURE": errs.CodeAccKeyError, "REQUEST_EXPIRED": errs.CodeAccKeyError,
	"MISSING_REQUIRED_HEADER": errs.CodeAccKeyError,
	"IP_FORBIDDEN":            errs.CodeForbidden, "READ_ONLY": errs.CodeForbidden, "FORBIDDEN": errs.CodeForbidden,
	"ACCOUNT_LOCKED": errs.CodeAccountRestricted, "TRADE_RESTRICTED": errs.CodeAccountRestricted,
	"USER_NOT_FOUND":    errs.CodeAccountRestricted,
	"TOO_MANY_REQUESTS": errs.CodeRateLimit, "TOO_FAST": errs.CodeRateLimit,
	"BALANCE_NOT_ENOUGH": errs.CodeInsufficientFunds, "QUANTITY_NOT_ENOUGH": errs.CodeInsufficientFunds,
	"FUTURES_BALANCE_NOT_ENOUGH": errs.CodeInsufficientFunds,
	"MARGIN_BALANCE_NOT_ENOUGH":  errs.CodeInsufficientMargin, "INSUFFICIENT_AVAILABLE": errs.CodeInsufficientMargin,
	"ORDER_NOT_FOUND": errs.CodeOrderNotFound,
	"ORDER_CLOSED":    errs.CodeOrderNotCancelable, "ORDER_CANCELLED": errs.CodeOrderNotCancelable,
	"ORDER_FINISHED":        errs.CodeOrderNotCancelable,
	"INVALID_CURRENCY_PAIR": errs.CodeSymbolInvalid, "CONTRACT_NOT_FOUND": errs.CodeSymbolInvalid,
	"INVALID_CURRENCY":      errs.CodeSymbolInvalid,
	"CONTRACT_IN_DELISTING": errs.CodeMarketUnavailable,
	"REPEATED_CREATION":     errs.CodeDuplicateRequest, "NO_CHANGE": errs.CodeNoChange,
	"INVALID_PRECISION":           errs.CodePrecisionViolation,
	"ORDER_FOK":                   errs.CodeOrderRejected, // FOK order could not be filled in full
	"MARKET_ORDER_SIZE_TOO_LARGE": errs.CodeOrderRejected,
	"AMOUNT_TOO_LITTLE":           errs.CodeOrderRejected, "AMOUNT_TOO_MUCH": errs.CodeOrderRejected,
	"SIZE_TOO_SMALL": errs.CodeOrderRejected, "SIZE_TOO_LARGE": errs.CodeOrderRejected,
	"PRICE_TOO_DEVIATED": errs.CodeOrderRejected, "TOO_MANY_ORDERS": errs.CodeOrderRejected,
	"RISK_LIMIT_EXCEEDED": errs.CodeRiskLimit, "RISK_LIMIT_TOO_HIGH": errs.CodeRiskLimit,
	"LIQUIDATE_IMMEDIATELY": errs.CodeRiskLimit, "PRICE_OVER_LIQUIDATION": errs.CodeRiskLimit,
	"LEVERAGE_TOO_HIGH": errs.CodeLeverageInvalid, "LEVERAGE_EXCEEDED": errs.CodeLeverageInvalid, "LEVERAGE_TOO_LOW": errs.CodeLeverageInvalid,
	"POC_FILL_IMMEDIATELY": errs.CodeOrderWouldTrigger, "ORDER_POC_IMMEDIATE": errs.CodeOrderWouldTrigger,
	"POSITION_CROSS_MARGIN": errs.CodePositionModeConflict, "POSITION_IN_CLOSE": errs.CodePositionModeConflict,
	"POSITION_EMPTY": errs.CodeReduceOnlyRejected, "INCREASE_POSITION": errs.CodeReduceOnlyRejected,
	"INTERNAL": errs.CodeSystemBusy, "SERVER_ERROR": errs.CodeServerError, "TOO_BUSY": errs.CodeSystemBusy,
	"INVALID_PARAM_VALUE": errs.CodeParamInvalid, "INVALID_ARGUMENT": errs.CodeParamInvalid,
	"MISSING_REQUIRED_PARAM": errs.CodeParamInvalid, "BAD_REQUEST": errs.CodeParamInvalid,
	"INVALID_REQUEST_BODY": errs.CodeParamInvalid, "INVALID_PROTOCOL": errs.CodeParamInvalid,
	// labels documented by ccxt but absent above
	"CLIENT_ID_NOT_FOUND": errs.CodeOrderNotFound, "AUTHENTICATION_FAILED": errs.CodeAccKeyError,
	"SUB_ACCOUNT_LOCKED":           errs.CodeAccountRestricted,
	"AUTO_TRIGGER_PRICE_LESS_LAST": errs.CodeOrderWouldTrigger, "AUTO_TRIGGER_PRICE_GREATE_LAST": errs.CodeOrderWouldTrigger,
	"PRICE_OVER_BANKRUPT": errs.CodeRiskLimit, "PRICE_THRESHOLD_EXCEEDED": errs.CodeOrderRejected,
	"TOO_MANY_CURRENCY_PAIRS": errs.CodeOrderRejected, "RISK_LIMIT_TOO_LOW": errs.CodeRiskLimit,
}

var errMap = banexg.ErrMap{Codes: errLabelCodes,
	Words: []banexg.ErrWords{{Code: errs.CodeReduceOnlyRejected, Any: []string{"reduce"}}}}

// newGateError converts a Gate error label/message pair into a neutral error; the native label is not exposed.
func newGateError(label, message string) *errs.Error {
	return errMap.New(strings.ToUpper(label), message)
}

// mapApiError turns failed HTTP responses ({"label":..., "message":...}) into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp struct {
		Label   string `json:"label"`
		Message string `json:"message"`
		Detail  string `json:"detail"` // some labels (e.g. ORDER_POC_IMMEDIATE) carry only detail
	}
	if utils.UnmarshalString(content, &rsp, utils.JsonNumDefault) != nil || rsp.Label == "" {
		return nil
	}
	if rsp.Message == "" {
		rsp.Message = rsp.Detail
	}
	return newGateError(rsp.Label, rsp.Message)
}
