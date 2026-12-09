package webull

import (
	"net/http"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// errMap matches `error_code` + message: business failures come as HTTP 417 with OPENAPI_PARAM_ERR /
// ILLEGAL_PARAMETER for many different causes, so the order matters.
var errMap = banexg.ErrMap{Words: []banexg.ErrWords{
	{Code: errs.CodeForbidden, Any: []string{"market_data_not_subscribed", "account_access_denied", "route_not_permitted", "app_not_activated"}},
	{Code: errs.CodeOrderNotFound, Any: []string{"order not present"}},
	{Code: errs.CodeInsufficientFunds, Any: []string{"insufficient fund", "insufficient balance", "insufficient buying", "insufficient_balance", "buying_power"}},
	{Code: errs.CodeDuplicateRequest, Any: []string{"duplicate", "already exist"}},
	{Code: errs.CodeOrderNotCancelable, Any: []string{"cannot be cancel", "not cancel"}},
	{Code: errs.CodeParamInvalid, Any: []string{"trading_session_must_be_core", "illegal_parameter", "invalid_parameter", "openapi_param_err"}},
	{Code: errs.CodeMarketUnavailable, Any: []string{"market is closed"}},
}}

var statusCodes = map[int]int{
	http.StatusUnauthorized: errs.CodeAccKeyError,
	http.StatusForbidden:    errs.CodeForbidden,
}

// mapApiError turns failed HTTP responses ({"error_code":"..","message":".."}) into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp struct {
		ErrorCode string `json:"error_code"`
		Message   string `json:"message"`
	}
	_ = utils.UnmarshalString(content, &rsp, utils.JsonNumDefault)
	if code := errMap.New("", rsp.ErrorCode+" "+rsp.Message).Code; code != errs.CodeExchangeError {
		return errs.NewMsg(code, "%s: %s", rsp.ErrorCode, rsp.Message)
	}
	code, ok := statusCodes[status]
	if !ok && status == http.StatusExpectationFailed && api != nil && api.Risky {
		code, ok = errs.CodeOrderRejected, true
	}
	if !ok || rsp.ErrorCode == "" && rsp.Message == "" {
		return nil // let the shared HTTP status mapping decide
	}
	return errs.NewMsg(code, "%s: %s", rsp.ErrorCode, rsp.Message)
}
