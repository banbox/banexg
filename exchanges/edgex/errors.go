package edgex

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

type errBody struct {
	Code string `json:"code"`
	Msg  string `json:"msg"`
}

// errMap maps the string codes seen in the docs and live responses; unknown codes are classified by their name.
var errMap = banexg.ErrMap{Codes: map[string]int{
	"SIGNATURE_ERROR": errs.CodeSignFail, "GATEWAY_HEADER_REQUIRED": errs.CodeAccKeyError,
	"GATEWAY_PARAM_INVALID": errs.CodeParamInvalid, "INVALID_PARAMETER": errs.CodeParamInvalid,
	"ACCOUNT_NOT_FOUND": errs.CodeAccKeyError, "INSUFFICIENT_BALANCE": errs.CodeInsufficientFunds,
	"ORDER_NOT_FOUND": errs.CodeOrderNotFound, "RATE_LIMIT_EXCEEDED": errs.CodeRateLimit,
	"NOT_FOUND": errs.CodeDataNotFound, "INVALID_DEPTH_LEVEL": errs.CodeParamInvalid,
}, Words: []banexg.ErrWords{
	{Code: errs.CodeSignFail, Any: []string{"sign"}},
	{Code: errs.CodeRateLimit, Any: []string{"rate_limit", "too_many"}},
	{Code: errs.CodeAccKeyError, Any: []string{"unauthorized", "api_key", "passphrase", "header"}},
	{Code: errs.CodeInsufficientMargin, Any: []string{"insufficient"}, And: []string{"margin"}},
	{Code: errs.CodeInsufficientFunds, Any: []string{"insufficient"}},
	{Code: errs.CodeOrderNotFound, Any: []string{"order"}, And: []string{"not_found"}},
	{Code: errs.CodeReduceOnlyRejected, Any: []string{"reduce_only"}},
	{Code: errs.CodeParamInvalid, Any: []string{"param", "invalid"}},
}}

func newError(b *errBody) *errs.Error {
	return errs.NewMsg(errMap.New(b.Code, b.Code).Code, "edgex error %s: %s", b.Code, b.Msg)
}

// mapHTTPError maps non-2xx responses; errors carry {"code","msg"} like the 2xx envelope.
func mapHTTPError(api *banexg.Entry, status int, content string) *errs.Error {
	var body errBody
	if json.Unmarshal([]byte(content), &body) == nil && body.Code != "" && body.Code != "SUCCESS" {
		return newError(&body)
	}
	return nil // fall back to the status based mapping of the root
}

// mapBodyError catches rejections delivered inside a 2xx body.
func mapBodyError(_ *banexg.Entry, _ int, content string) *errs.Error {
	var body errBody
	if json.Unmarshal([]byte(content), &body) == nil && body.Code != "" && body.Code != "SUCCESS" {
		return newError(&body)
	}
	return nil
}
