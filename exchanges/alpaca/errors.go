package alpaca

import (
	"net/http"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// errMap goes by the message, in priority order: Alpaca's numeric codes only repeat the HTTP status
// (40110000, 40310000, 40410000, 42210000).
var errMap = banexg.ErrMap{Words: []banexg.ErrWords{
	{Code: errs.CodeInsufficientFunds, Any: []string{"insufficient buying power", "insufficient qty", "insufficient balance"}},
	{Code: errs.CodeDuplicateRequest, Any: []string{"client_order_id must be unique"}},
	{Code: errs.CodeOrderNotFound, Any: []string{"order not found"}},
	{Code: errs.CodeOrderNotCancelable, Any: []string{"not cancelable", "cannot be cancel", "already filled"}},
	{Code: errs.CodePrecisionViolation, Any: []string{"sub-penny"}},
	{Code: errs.CodeSymbolInvalid, Any: []string{"\" not found", "could not find asset"}}, // asset \"XYZ\" not found
	{Code: errs.CodePrecisionViolation, Any: []string{"not fractionable"}},
	{Code: errs.CodeParamInvalid, Any: []string{"qty must be"}},
	{Code: errs.CodeMarketUnavailable, Any: []string{"is not tradable", "not active"}},
	{Code: errs.CodeAccountRestricted, Any: []string{"trading is blocked", "account is not", "pattern day trading", "cannot be sold short"}},
	{Code: errs.CodeOrderRejected, Any: []string{"wash trade", "cannot open a short sell"}}, // while a long buy order is open
}}

// statusCodes are the fallback codes per HTTP status when the message is not recognised.
var statusCodes = map[int]int{
	http.StatusBadRequest:          errs.CodeParamInvalid,
	http.StatusUnauthorized:        errs.CodeAccKeyError,
	http.StatusForbidden:           errs.CodeForbidden,
	http.StatusNotFound:            errs.CodeDataNotFound,
	http.StatusUnprocessableEntity: errs.CodeOrderRejected,
}

// mapApiError turns failed HTTP responses ({"code":40310000,"message":"..."}) into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp struct {
		Message string `json:"message"`
	}
	_ = utils.UnmarshalString(content, &rsp, utils.JsonNumDefault)
	if res := errMap.New("", rsp.Message); res.Code != errs.CodeExchangeError {
		return res
	}
	code, ok := statusCodes[status]
	if !ok || rsp.Message == "" {
		return nil // let the shared HTTP status mapping decide
	}
	return errs.NewMsg(code, "%s", rsp.Message)
}
