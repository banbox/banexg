package bitget

import (
	"net/http"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const successCode = "00000"

func mapBitgetHTTPError(api *banexg.Entry, status int, content string) *errs.Error {
	if status == http.StatusTooManyRequests {
		return errs.NewMsg(errs.CodeRateLimit, "exchange rate limit exceeded")
	}
	if status >= http.StatusInternalServerError && api != nil && api.Risky {
		return errs.NewMsg(errs.CodeExecutionUnknown, "exchange did not confirm whether the trading request executed")
	}
	var response struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if utils.UnmarshalString(content, &response, utils.JsonNumDefault) != nil || response.Code == "" || response.Code == successCode {
		return nil
	}
	return newBitgetError(response.Code, response.Msg)
}

// newBitgetError maps a native code to the exchange-neutral errs codes. Exact codes win;
// unknown codes fall back to message keywords, then to CodeExchangeError.
func newBitgetError(nativeCode, message string) *errs.Error {
	code := errs.CodeExchangeError
	msg := strings.ToLower(message)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(msg, w) {
				return true
			}
		}
		return false
	}
	switch nativeCode {
	case "40001", "40002", "40003", "40006", "40009", "40010", "40011", "40012", "40037":
		code = errs.CodeAccKeyError
	case "40004", "40005", "40008": // request timestamp expired/invalid (clock skew)
		code = errs.CodeExpired
	case "40031":
		code = errs.CodeAccountRestricted
	case "40014", "40016", "40018":
		code = errs.CodeForbidden
	case "40015", "40200", "40308", "40408", "40604", "41114", "43115":
		code = errs.CodeSystemBusy
	case "429", "40429", "1001":
		code = errs.CodeRateLimit
	case "40017", "40019", "40020", "40034", "40035", "40808", "400172":
		code = errs.CodeParamInvalid
	case "40309", "40310":
		code = errs.CodeSymbolInvalid
	case "43001", "40768", "40109", "22001", "43025":
		code = errs.CodeOrderNotFound
	case "43012", "40762", "40757", "40711":
		code = errs.CodeInsufficientFunds
	case "40712":
		code = errs.CodeInsufficientMargin
	case "40786":
		code = errs.CodeDuplicateRequest
	case "40774":
		code = errs.CodePositionModeConflict
	case "43011", "45110":
		code = errs.CodeOrderRejected
	case "40920":
		code = errs.CodePositionModeConflict
	default:
		switch {
		case has("insufficient margin", "margin is not enough"):
			code = errs.CodeInsufficientMargin
		case has("insufficient", "balance not enough", "not enough balance", "exceeds the available"):
			code = errs.CodeInsufficientFunds
		case has("order does not exist", "order not exist", "no order to cancel", "order doesn't exist"):
			code = errs.CodeOrderNotFound
		case has("reduce only", "reduceonly", "reduce-only"):
			code = errs.CodeReduceOnlyRejected
		case has("duplicate", "clientoid already"):
			code = errs.CodeDuplicateRequest
		case has("too many requests", "too frequent", "rate limit"):
			code = errs.CodeRateLimit
		case has("precision", "decimal"):
			code = errs.CodePrecisionViolation
		case has("symbol") && has("not exist", "invalid", "removed"):
			code = errs.CodeSymbolInvalid
		case has("leverage"):
			code = errs.CodeLeverageInvalid
		case has("position mode", "unilateral", "hedge mode", "one-way mode"):
			code = errs.CodePositionModeConflict
		case has("maintenance", "system upgrade"):
			code = errs.CodeSystemBusy
		}
	}
	return errs.NewMsg(code, "%s", message)
}
