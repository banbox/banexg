package kucoin

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// errCodes maps KuCoin business codes (spot and futures) to exchange-neutral codes. The table follows the
// official error code page and the ccxt kucoin/kucoinfutures exception tables; unknown codes fall back to
// message keywords below.
var errCodes = map[string]int{
	"400001": errs.CodeAccKeyError, "400003": errs.CodeAccKeyError, "400004": errs.CodeAccKeyError,
	"400005": errs.CodeAccKeyError, "400401": errs.CodeAccKeyError,
	"400002": errs.CodeExpired, // KC-API-TIMESTAMP invalid
	"400006": errs.CodeForbidden, "400007": errs.CodeForbidden, "400303": errs.CodeForbidden,
	"400008": errs.CodeNotSupport,
	"400100": errs.CodeParamInvalid, "400400": errs.CodeParamInvalid, "401000": errs.CodeParamInvalid,
	"415000": errs.CodeInvalidRequest,
	"400200": errs.CodeOrderRejected, "400350": errs.CodeOrderRejected, "400370": errs.CodeOrderRejected,
	"400500": errs.CodeAccountRestricted,
	"400600": errs.CodeSymbolInvalid, "900001": errs.CodeSymbolInvalid,
	"400760": errs.CodeOrderRejected, "411100": errs.CodeAccountRestricted,
	"429000": errs.CodeRateLimit,
	"500000": errs.CodeServerError,
	"200001": errs.CodeMarketUnavailable, "200002": errs.CodeMarketUnavailable,
	"200003": errs.CodeOrderRejected,
	"200004": errs.CodeInsufficientFunds, "230003": errs.CodeInsufficientFunds, "260100": errs.CodeInsufficientFunds,
	"300003": errs.CodeInsufficientMargin, "330005": errs.CodeInsufficientMargin,
	"100001": errs.CodeOrderRejected, "100000": errs.CodeExchangeError,
	// duplicate clientOid: spot 102426, futures 300018, margin 400754 (legacy) / 126044 (official error tables)
	"102426": errs.CodeDuplicateRequest, "300018": errs.CodeDuplicateRequest, "400754": errs.CodeDuplicateRequest, "126044": errs.CodeDuplicateRequest,
}

var errMap = banexg.ErrMap{Codes: errCodes, Words: []banexg.ErrWords{
	{Code: errs.CodeInsufficientFunds, Any: []string{"insufficient", "balance not enough", "not enough"}},
	{Code: errs.CodeOrderNotFound, Any: []string{"order does not exist", "order not exist", "order_not_exist", "not found"}},
	{Code: errs.CodeDuplicateRequest, Any: []string{"duplicate", "already exist"}},
	{Code: errs.CodeReduceOnlyRejected, Any: []string{"reduce only", "reduceonly"}},
	{Code: errs.CodeRateLimit, Any: []string{"too many requests", "rate limit"}},
	{Code: errs.CodePrecisionViolation, Any: []string{"increment", "precision"}},
	{Code: errs.CodeLeverageInvalid, Any: []string{"leverage"}},
	{Code: errs.CodeSymbolInvalid, Any: []string{"symbol"}, And: []string{"not exist", "invalid", "not found"}},
}}

// newKuCoinError converts a KuCoin code/message pair into a neutral error.
func newKuCoinError(code, message string) *errs.Error {
	err := errMap.New(code, message)
	// Business "400100 Balance insufficient!" style errors use the generic parameter code.
	if err.Code == errs.CodeParamInvalid && strings.Contains(strings.ToLower(message), "insufficient") {
		err.Code = errs.CodeInsufficientFunds
	}
	return err
}

// mapApiError turns HTTP 4xx/5xx responses into neutral errors (KuCoin also answers HTTP 200 with a
// non-200000 code, which unwrap handles).
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if utils.UnmarshalString(content, &rsp, utils.JsonNumDefault) != nil || rsp.Code == "" || rsp.Code == codeOK {
		return nil
	}
	return newKuCoinError(rsp.Code, rsp.Msg)
}
