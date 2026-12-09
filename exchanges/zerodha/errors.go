package zerodha

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// errMap matches the message: Kite reports most order failures as OrderException / InputException and only the text
// tells them apart.
var errMap = banexg.ErrMap{Words: []banexg.ErrWords{
	{Code: errs.CodeInsufficientFunds, Any: []string{"insufficient funds", "insufficient stock holding"}},
	{Code: errs.CodePrecisionViolation, Any: []string{"tick size"}},
	{Code: errs.CodeOrderNotCancelable, Any: []string{"cannot be cancelled", "cannot be modified"}},
	{Code: errs.CodeOrderNotFound, Any: []string{"order not found"}},
	{Code: errs.CodeMarketUnavailable, Any: []string{"markets are closed", "market is closed", "trading is not allowed"}},
}}

// typeCodes maps error_type to a neutral code.
var typeCodes = map[string]int{
	"TokenException":      errs.CodeUnauthorized, // session expired or invalidated: log in again
	"UserException":       errs.CodeAccountRestricted,
	"PermissionException": errs.CodeForbidden,
	"PermissionError":     errs.CodeForbidden,
	"MarginException":     errs.CodeInsufficientFunds,
	"HoldingException":    errs.CodeInsufficientFunds,
	"InputException":      errs.CodeParamInvalid,
	"OrderException":      errs.CodeOrderRejected,
	"NetworkException":    errs.CodeServerError,
	"DataException":       errs.CodeServerError,
	"GeneralException":    errs.CodeExchangeError,
}

// mapApiError turns failed responses ({"status":"error","message":..,"error_type":..}) into neutral errors. A trading
// request answered by NetworkException (OMS unreachable), DataException (OMS answer not understood) or a 5xx status
// may have been executed, which is reported as CodeExecutionUnknown.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp envelope
	if json.Unmarshal([]byte(content), &rsp) != nil || rsp.ErrorType == "" && rsp.Message == "" {
		return nil // let the shared HTTP status mapping decide
	}
	if api != nil && api.Risky && (rsp.ErrorType == "NetworkException" || rsp.ErrorType == "DataException") {
		return errs.NewMsg(errs.CodeExecutionUnknown, "%s: %s", rsp.ErrorType, rsp.Message)
	}
	if rsp.ErrorType == "TokenException" && strings.Contains(strings.ToLower(rsp.Message), "incorrect") {
		return errs.NewMsg(errs.CodeAccKeyError, "%s: %s", rsp.ErrorType, rsp.Message)
	}
	code, known := typeCodes[rsp.ErrorType]
	if rsp.ErrorType == "InputException" || rsp.ErrorType == "OrderException" || rsp.ErrorType == "GeneralException" || !known {
		if res := errMap.New("", rsp.Message).Code; res != errs.CodeExchangeError {
			return errs.NewMsg(res, "%s: %s", rsp.ErrorType, rsp.Message)
		}
	}
	if !known {
		code = errs.CodeExchangeError
	}
	return errs.NewMsg(code, "%s: %s", rsp.ErrorType, rsp.Message)
}
