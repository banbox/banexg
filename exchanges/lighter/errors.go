package lighter

import (
	"encoding/json"
	"net/http"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

type errBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// codeMap maps Lighter business error codes (docs: Data Structures, Constants and Errors) to banexg codes.
var codeMap = map[int]int{
	20001: errs.CodeParamInvalid, 20009: errs.CodeParamInvalid, 20011: errs.CodeParamInvalid,
	20008: errs.CodeMarketUnavailable, 21602: errs.CodeSymbolInvalid, 21605: errs.CodeMarketUnavailable, 21638: errs.CodeMarketUnavailable,
	20013: errs.CodeAccKeyError, 21100: errs.CodeAccKeyError, 21102: errs.CodeAccKeyError, 21107: errs.CodeAccKeyError,
	21108: errs.CodeAccKeyError, 21109: errs.CodeAccKeyError, 21110: errs.CodeAccKeyError, 21120: errs.CodeAccKeyError,
	21136: errs.CodeAccKeyError, 71001: errs.CodeAccKeyError, 71003: errs.CodeAccountRestricted,
	21104: errs.CodeInvalidRequest, 21105: errs.CodeInvalidRequest, 21501: errs.CodeInvalidRequest, 21505: errs.CodeInvalidRequest,
	21506: errs.CodeSystemBusy,
	21507: errs.CodeInsufficientMargin, 21508: errs.CodeInsufficientMargin, 21739: errs.CodeInsufficientMargin, 21133: errs.CodeInsufficientMargin,
	21111: errs.CodeRiskLimit, 21112: errs.CodeRiskLimit,
	21700: errs.CodeOrderNotFound, 21707: errs.CodeOrderNotFound, 21708: errs.CodeOrderNotFound,
	21600: errs.CodeOrderNotCancelable, 21709: errs.CodeOrderNotCancelable, 21715: errs.CodeOrderNotCancelable,
	21728: errs.CodeDuplicateRequest,
	21701: errs.CodePrecisionViolation, 21702: errs.CodePrecisionViolation, 21706: errs.CodePrecisionViolation,
	21618: errs.CodeOrderRejected, 21704: errs.CodeOrderRejected, 21705: errs.CodeOrderRejected, 21710: errs.CodeOrderRejected,
	21711: errs.CodeParamInvalid, 21727: errs.CodeParamInvalid, 21729: errs.CodeOrderRejected, 21733: errs.CodeOrderRejected,
	21734: errs.CodeOrderRejected, 21735: errs.CodeOrderRejected, 21753: errs.CodeOrderRejected,
	21738: errs.CodeReduceOnlyRejected, 21740: errs.CodeReduceOnlyRejected,
	21717: errs.CodeRiskLimit, 21718: errs.CodeRiskLimit, 21719: errs.CodeRiskLimit, 21720: errs.CodeRiskLimit, 21601: errs.CodeRiskLimit,
	21113: errs.CodeLeverageInvalid, 21626: errs.CodeLeverageInvalid,
	21132: errs.CodePositionModeConflict, 21163: errs.CodePositionModeConflict, 21748: errs.CodePositionModeConflict, 21613: errs.CodePositionModeConflict,
}

func newError(code int, msg string) *errs.Error {
	c, ok := codeMap[code]
	if !ok {
		c = errs.CodeExchangeError
	}
	return errs.NewMsg(c, "lighter code %d: %s", code, msg)
}

// mapHTTPError maps non-2xx responses: errors arrive as HTTP 400 with {"code","message"}.
func mapHTTPError(api *banexg.Entry, status int, content string) *errs.Error {
	if status >= http.StatusInternalServerError {
		return nil
	}
	var body errBody
	if json.Unmarshal([]byte(content), &body) == nil && body.Code != 0 {
		return newError(body.Code, body.Message)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound {
		return nil
	}
	return errs.NewMsg(errs.CodeInvalidRequest, "exchange rejected request (HTTP %d): %s", status, content)
}

// mapBodyError reports business errors inside HTTP 200 bodies (top-level code other than 0/200).
func mapBodyError(api *banexg.Entry, status int, content string) *errs.Error {
	var body errBody
	if len(content) == 0 || content[0] != '{' || json.Unmarshal([]byte(content), &body) != nil {
		return nil
	}
	if body.Code == 0 || body.Code == http.StatusOK {
		return nil
	}
	return newError(body.Code, body.Message)
}
