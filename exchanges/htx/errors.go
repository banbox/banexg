package htx

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// errCodes maps HTX error codes (spot err-code strings and contract numeric codes) to neutral codes.
var errCodes = map[string]int{
	// spot
	"login-required": errs.CodeAccKeyError, "api-signature-not-valid": errs.CodeAccKeyError,
	"api-signature-check-failed": errs.CodeAccKeyError, "api-key-invalid": errs.CodeAccKeyError,
	"invalid-ip": errs.CodeForbidden, "base-operation-forbidden": errs.CodeForbidden,
	"operation-forbidden-for-lock-account-state": errs.CodeAccountRestricted,
	"order-accountbalance-error":                 errs.CodeInsufficientFunds, "dw-insufficient-balance": errs.CodeInsufficientFunds,
	"order-orderstate-error": errs.CodeOrderNotCancelable, "order-user-cancel-forbidden": errs.CodeOrderNotCancelable,
	"not-found": errs.CodeOrderNotFound, "base-not-found": errs.CodeOrderNotFound,
	"base-symbol-trade-disabled": errs.CodeMarketUnavailable, "order-disabled": errs.CodeMarketUnavailable,
	"cancel-disabled": errs.CodeMarketUnavailable, "forbidden-trade-for-open-protect": errs.CodeMarketUnavailable,
	"invalid-symbol": errs.CodeSymbolInvalid, "base-symbol-error": errs.CodeSymbolInvalid,
	"invalid-client-order-id":          errs.CodeDuplicateRequest,
	"order-orderprice-precision-error": errs.CodePrecisionViolation, "order-orderamount-precision-error": errs.CodePrecisionViolation,
	"order-limitorder-amount-min-error": errs.CodeOrderRejected, "order-limitorder-amount-max-error": errs.CodeOrderRejected,
	"order-limitorder-price-min-error": errs.CodeOrderRejected, "order-limitorder-price-max-error": errs.CodeOrderRejected,
	"order-marketorder-amount-min-error": errs.CodeOrderRejected, "order-value-min-error": errs.CodeOrderRejected,
	"order-amount-over-limit": errs.CodeOrderRejected, "order-invalid-price": errs.CodeOrderRejected,
	"order-holding-limit-failed": errs.CodeRiskLimit, "order-stop-order-hit-trigger": errs.CodeOrderWouldTrigger,
	"base-system-error": errs.CodeSystemBusy, "gateway-internal-error": errs.CodeSystemBusy,
	"invalid-parameter": errs.CodeParamInvalid, "base-argument-unsupported": errs.CodeParamInvalid,
	"parameter-required": errs.CodeParamInvalid, "validation-constraints-required": errs.CodeParamInvalid,
	"order-type-invalid": errs.CodeParamInvalid, "invalid-interval": errs.CodeParamInvalid,
	// contracts
	"1000": errs.CodeSystemBusy, "1002": errs.CodeSystemBusy, "1032": errs.CodeRateLimit,
	"1013": errs.CodeSymbolInvalid, "1014": errs.CodeSymbolInvalid,
	"1017": errs.CodeOrderNotFound, "1061": errs.CodeOrderNotFound,
	"1047": errs.CodeInsufficientMargin, "1090": errs.CodeInsufficientMargin,
	"1048": errs.CodeReduceOnlyRejected,
	"1050": errs.CodeDuplicateRequest,
	"1051": errs.CodeOrderNotFound, "1063": errs.CodeOrderNotCancelable, "1071": errs.CodeOrderNotCancelable,
	"1040": errs.CodeOrderRejected, "1041": errs.CodeOrderRejected, "1069": errs.CodeOrderRejected, "1075": errs.CodeOrderRejected,
	"1030": errs.CodeParamInvalid, "1034": errs.CodeParamInvalid, "1066": errs.CodeParamInvalid, "1067": errs.CodeParamInvalid,
	"1056": errs.CodeMarketUnavailable, "1057": errs.CodeMarketUnavailable, "1058": errs.CodeMarketUnavailable,
	"1059": errs.CodeMarketUnavailable, "1077": errs.CodeMarketUnavailable,
	"1083": errs.CodeAccountRestricted, "1084": errs.CodeForbidden,
	"401": errs.CodeAccKeyError, "403": errs.CodeForbidden, "429": errs.CodeRateLimit,
	"12005": errs.CodeForbidden, "12007": errs.CodeAccKeyError, "12008": errs.CodeAccKeyError, "12009": errs.CodeAccKeyError,
	"12001": errs.CodeAccKeyError, "12002": errs.CodeAccKeyError, "12003": errs.CodeAccKeyError, "12004": errs.CodeAccKeyError,
}

// envelope holds the error fields of the different HTX response flavours.
type envelope struct {
	Status   string    `json:"status"`
	Code     utils.Str `json:"code"`
	Message  string    `json:"message"`
	ErrCode  utils.Str `json:"err-code"` // spot
	ErrMsg   string    `json:"err-msg"`
	ErrCode2 utils.Str `json:"err_code"` // legacy contract market data
	ErrMsg2  string    `json:"err_msg"`
}

// bodyError returns the neutral error carried by a response body, or nil when the body reports success.
func bodyError(content string) *errs.Error {
	if !strings.HasPrefix(strings.TrimSpace(content), "{") {
		return nil
	}
	var rsp envelope
	if json.Unmarshal([]byte(content), &rsp) != nil {
		return nil
	}
	code, msg := string(rsp.ErrCode), rsp.ErrMsg
	if code == "" {
		code, msg = string(rsp.ErrCode2), rsp.ErrMsg2
	}
	if code == "" && rsp.Code != "" && rsp.Code != "200" {
		code, msg = string(rsp.Code), rsp.Message
	}
	if code == "" && rsp.Status != "error" {
		return nil
	}
	return newError(code, msg)
}

func newError(code, msg string) *errs.Error {
	kind, ok := errCodes[code]
	if !ok {
		kind = errs.CodeExchangeError
		if strings.Contains(code, "rate") || strings.Contains(code, "too-many") {
			kind = errs.CodeRateLimit
		} else if strings.Contains(strings.ToLower(msg), "reduce") {
			kind = errs.CodeReduceOnlyRejected
		}
	}
	if strings.Contains(strings.ToLower(msg), "incorrect access key") { // legacy endpoints answer 403 for it
		kind = errs.CodeAccKeyError
	}
	return errs.NewMsg(kind, "%s", msg)
}

// mapApiError handles failed HTTP responses (status >= 400).
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	return bodyError(content)
}
