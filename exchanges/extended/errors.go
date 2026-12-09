package extended

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// errCodes maps the error codes of the API (docs "Error responses") to standard codes. Unknown codes of a
// 4xx response become CodeExchangeError.
var errCodes = map[int]int{
	1000: errs.CodeDataNotFound, 1001: errs.CodeSymbolInvalid, 1002: errs.CodeMarketUnavailable,
	1004: errs.CodeAccKeyError, 1008: errs.CodeAccKeyError, 1009: errs.CodeForbidden, 1010: errs.CodeSystemBusy,
	1011: errs.CodeMarketUnavailable, 1012: errs.CodeMarketUnavailable, 1014: errs.CodeReduceOnlyRejected,
	1016: errs.CodeMarketUnavailable, 1017: errs.CodeMarketUnavailable, 1156: errs.CodeMarketUnavailable,
	1049: errs.CodeLeverageInvalid, 1050: errs.CodeLeverageInvalid, 10501: errs.CodeLeverageInvalid,
	1052: errs.CodeInsufficientMargin, 1053: errs.CodeLeverageInvalid,
	1100: errs.CodeSignFail, 1101: errs.CodeSignFail, 1102: errs.CodeAccKeyError, 1103: errs.CodeSignFail,
	1120: errs.CodePrecisionViolation, 1121: errs.CodePrecisionViolation, 1123: errs.CodePrecisionViolation,
	1124: errs.CodePrecisionViolation, 1125: errs.CodePrecisionViolation,
	1122: errs.CodeRiskLimit, 1126: errs.CodeRiskLimit, 1127: errs.CodeRiskLimit,
	1128: errs.CodeParamInvalid, 1129: errs.CodeParamInvalid, 1130: errs.CodeParamRequired, 1131: errs.CodeParamRequired,
	1132: errs.CodeParamInvalid, 1133: errs.CodeParamInvalid, 1134: errs.CodeDuplicateRequest,
	1135: errs.CodeParamInvalid, 1136: errs.CodeReduceOnlyRejected, 1137: errs.CodeReduceOnlyRejected,
	1138: errs.CodeReduceOnlyRejected, 1139: errs.CodeParamInvalid, 1140: errs.CodeInsufficientFunds,
	1141: errs.CodeParamInvalid, 1142: errs.CodeOrderNotFound, 1143: errs.CodeParamRequired,
	1144: errs.CodeParamInvalid, 1145: errs.CodeReduceOnlyRejected, 1147: errs.CodeInsufficientMargin,
	1148: errs.CodeInsufficientMargin, 1150: errs.CodeParamInvalid, 1151: errs.CodeParamInvalid,
	1152: errs.CodeOrderNotFound, 1157: errs.CodeParamInvalid, 1158: errs.CodeParamInvalid,
	1159: errs.CodeAccountRestricted, 1160: errs.CodeAccountRestricted, 1200: errs.CodeForbidden,
	1500: errs.CodeAccKeyError, 2100: errs.CodeAccountRestricted,
}

// statusCodes are used when a response carries no usable error code.
var statusCodes = map[int]int{
	http.StatusBadRequest: errs.CodeParamInvalid, http.StatusUnauthorized: errs.CodeUnauthorized,
	http.StatusForbidden: errs.CodeForbidden, http.StatusNotFound: errs.CodeDataNotFound,
	http.StatusUnprocessableEntity: errs.CodeParamInvalid, http.StatusUnavailableForLegalReasons: errs.CodeAccountRestricted,
}

func newError(status int, e *apiError) *errs.Error {
	code := errs.CodeExchangeError
	if n, err := strconv.Atoi(string(e.Code)); err == nil {
		if c, ok := errCodes[n]; ok {
			code = c
		}
	}
	if code == errs.CodeExchangeError {
		if c, ok := statusCodes[status]; ok {
			code = c
		}
	}
	msg := e.Message
	if e.Debug != "" {
		msg += " (" + e.Debug + ")"
	}
	return errs.NewMsg(code, "extended error %s: %s", string(e.Code), msg)
}

func parseErrBody(content string) *apiError {
	var body envelope
	if json.Unmarshal([]byte(content), &body) == nil && body.Error != nil {
		return body.Error
	}
	return nil
}

// mapHTTPError maps non-2xx responses, which carry {"status":"ERROR","error":{"code":1140,"message":"..."}}.
func mapHTTPError(api *banexg.Entry, status int, content string) *errs.Error {
	if e := parseErrBody(content); e != nil {
		return newError(status, e)
	}
	return nil // fall back to the status based mapping of the root
}

// mapBodyError catches {"status":"ERROR"} bodies served with HTTP 200.
func mapBodyError(_ *banexg.Entry, status int, content string) *errs.Error {
	if e := parseErrBody(content); e != nil {
		return newError(status, e)
	}
	return nil
}
