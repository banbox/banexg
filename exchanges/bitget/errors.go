package bitget

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const successCode = "00000"

func mapBitgetHTTPError(api *banexg.Entry, status int, content string) *errs.Error {
	var response struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if utils.UnmarshalString(content, &response, utils.JsonNumDefault) != nil || response.Code == "" || response.Code == successCode {
		return nil
	}
	return newBitgetError(response.Code, response.Msg)
}

// errMap maps native codes to the exchange-neutral errs codes; unknown codes fall back to message keywords.
var errMap = banexg.ErrMap{
	Codes: map[string]int{
		"40001": errs.CodeAccKeyError, "40002": errs.CodeAccKeyError, "40003": errs.CodeAccKeyError, "40006": errs.CodeAccKeyError, "40009": errs.CodeAccKeyError, "40010": errs.CodeAccKeyError, "40011": errs.CodeAccKeyError, "40012": errs.CodeAccKeyError, "40037": errs.CodeAccKeyError,
		"40004": errs.CodeExpired, "40005": errs.CodeExpired, "40008": errs.CodeExpired, // request timestamp expired/invalid (clock skew)
		"40031": errs.CodeAccountRestricted,
		"40014": errs.CodeForbidden, "40016": errs.CodeForbidden, "40018": errs.CodeForbidden,
		"40015": errs.CodeSystemBusy, "40200": errs.CodeSystemBusy, "40308": errs.CodeSystemBusy, "40408": errs.CodeSystemBusy, "40604": errs.CodeSystemBusy, "41114": errs.CodeSystemBusy, "43115": errs.CodeSystemBusy,
		"429": errs.CodeRateLimit, "40429": errs.CodeRateLimit, "1001": errs.CodeRateLimit,
		"40017": errs.CodeParamInvalid, "40019": errs.CodeParamInvalid, "40020": errs.CodeParamInvalid, "40034": errs.CodeParamInvalid, "40035": errs.CodeParamInvalid, "40808": errs.CodeParamInvalid, "400172": errs.CodeParamInvalid,
		"40309": errs.CodeSymbolInvalid, "40310": errs.CodeSymbolInvalid,
		"43001": errs.CodeOrderNotFound, "40768": errs.CodeOrderNotFound, "40109": errs.CodeOrderNotFound, "22001": errs.CodeOrderNotFound, "43025": errs.CodeOrderNotFound,
		"43012": errs.CodeInsufficientFunds, "40762": errs.CodeInsufficientFunds, "40757": errs.CodeInsufficientFunds, "40711": errs.CodeInsufficientFunds,
		"40712": errs.CodeInsufficientMargin,
		"40786": errs.CodeDuplicateRequest,
		"25212": errs.CodeDuplicateRequest, "43118": errs.CodeDuplicateRequest, "45034": errs.CodeDuplicateRequest, // official tables: UTA / classic duplicate clientOid
		"40774": errs.CodePositionModeConflict, "40920": errs.CodePositionModeConflict,
		"43011": errs.CodeOrderRejected, "45110": errs.CodeOrderRejected,
	},
	Words: []banexg.ErrWords{
		{Code: errs.CodeInsufficientMargin, Any: []string{"insufficient margin", "margin is not enough"}},
		{Code: errs.CodeInsufficientFunds, Any: []string{"insufficient", "balance not enough", "not enough balance", "exceeds the available"}},
		{Code: errs.CodeOrderNotFound, Any: []string{"order does not exist", "order not exist", "no order to cancel", "order doesn't exist"}},
		{Code: errs.CodeReduceOnlyRejected, Any: []string{"reduce only", "reduceonly", "reduce-only"}},
		{Code: errs.CodeDuplicateRequest, Any: []string{"duplicate", "clientoid already"}},
		{Code: errs.CodeRateLimit, Any: []string{"too many requests", "too frequent", "rate limit"}},
		{Code: errs.CodePrecisionViolation, Any: []string{"precision", "decimal"}},
		{Code: errs.CodeSymbolInvalid, Any: []string{"symbol"}, And: []string{"not exist", "invalid", "removed"}},
		{Code: errs.CodeLeverageInvalid, Any: []string{"leverage"}},
		{Code: errs.CodePositionModeConflict, Any: []string{"position mode", "unilateral", "hedge mode", "one-way mode"}},
		{Code: errs.CodeSystemBusy, Any: []string{"maintenance", "system upgrade"}},
	},
}

func newBitgetError(nativeCode, message string) *errs.Error {
	return errMap.New(nativeCode, message)
}
