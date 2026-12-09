package coinbase

import (
	"net/http"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// errCodes maps Coinbase error names and failure reasons (HTTP errors, new/edit/cancel order failures).
var errCodes = map[string]int{
	"UNAUTHENTICATED": errs.CodeAccKeyError, "UNAUTHORIZED": errs.CodeAccKeyError,
	"PERMISSION_DENIED": errs.CodeForbidden, "NOT_ALLOWED_TO_CANCEL": errs.CodeForbidden,
	"INVALID_ARGUMENT": errs.CodeParamInvalid, "INVALID_REQUEST": errs.CodeParamInvalid, "INVALID_SIDE": errs.CodeParamInvalid,
	"RESOURCE_EXHAUSTED": errs.CodeRateLimit, "RATE_LIMIT_EXCEEDED": errs.CodeRateLimit,
	"INTERNAL": errs.CodeServerError, "UNAVAILABLE": errs.CodeServerError,
	"INVALID_PRODUCT_ID": errs.CodeSymbolInvalid, "INELIGIBLE_PAIR": errs.CodeSymbolInvalid,
	"UNTRADABLE_PRODUCT": errs.CodeMarketUnavailable, "ORDER_ENTRY_DISABLED": errs.CodeMarketUnavailable,
	"TRADING_DISABLED": errs.CodeMarketUnavailable, "PRODUCT_TRADING_HALTED": errs.CodeMarketUnavailable,
	"INSUFFICIENT_FUND": errs.CodeInsufficientFunds, "INSUFFICIENT_FUNDS": errs.CodeInsufficientFunds,
	"INVALID_SIZE_PRECISION": errs.CodePrecisionViolation, "INVALID_PRICE_PRECISION": errs.CodePrecisionViolation,
	"INVALID_LIMIT_PRICE_POST_ONLY": errs.CodeOrderWouldTrigger,
	"DUPLICATE_CLIENT_ORDER_ID":     errs.CodeDuplicateRequest,
	"UNKNOWN_CANCEL_ORDER":          errs.CodeOrderNotFound, "ORDER_NOT_FOUND": errs.CodeOrderNotFound,
	"ORDER_IS_FULLY_FILLED": errs.CodeOrderNotCancelable, "DUPLICATE_CANCEL_REQUEST": errs.CodeOrderNotCancelable,
	"ORDER_IS_BEING_REPLACED": errs.CodeOrderNotCancelable, "ONLY_OPEN_ORDERS_CAN_BE_EDITED": errs.CodeOrderNotCancelable,
	"EDIT_REQUEST_EQUAL_TO_ORIGINAL_REQUEST": errs.CodeNoChange,
}

// newError converts a Coinbase error name/failure reason and message into a neutral error. Unknown names
// are order rejections for order endpoints and generic exchange errors otherwise.
func newError(name, message string, def int) *errs.Error {
	code, ok := errCodes[strings.ToUpper(name)]
	if !ok {
		code = def
	}
	if message == "" {
		message = name
	}
	return errs.NewMsg(code, "%s", message)
}

// mapApiError turns failed HTTP responses into neutral errors. Error bodies are
// {"error":"NOT_FOUND","error_details":"...","message":"..."}; a bad JWT answers a plain "Unauthorized".
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	switch {
	case status == http.StatusUnauthorized:
		return errs.NewMsg(errs.CodeAccKeyError, "coinbase rejected the API key or JWT: %s", strings.TrimSpace(content))
	}
	var rsp struct {
		Error        string `json:"error"`
		Message      string `json:"message"`
		ErrorDetails string `json:"error_details"`
	}
	if utils.UnmarshalString(content, &rsp, utils.JsonNumDefault) != nil || rsp.Error == "" && rsp.Message == "" {
		return nil
	}
	if strings.ToUpper(rsp.Error) == "NOT_FOUND" {
		code := errs.CodeSymbolInvalid
		if api != nil && strings.HasPrefix(api.Path, "orders") {
			code = errs.CodeOrderNotFound
		}
		return newError("", rsp.Message, code)
	}
	msg := rsp.ErrorDetails
	if msg == "" {
		msg = rsp.Message
	}
	if strings.Contains(strings.ToLower(msg), "order with this orderid was not found") { // sent with error "unknown"
		return newError("", msg, errs.CodeOrderNotFound)
	}
	return newError(rsp.Error, msg, errs.CodeExchangeError)
}
