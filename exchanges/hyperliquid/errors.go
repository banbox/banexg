package hyperliquid

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// mapHTTPError maps non-2xx responses. The exchange reports most rejections as HTTP 200 with
// status "err", but malformed requests (info) and some exchange failures use 4xx/5xx with a text body.
func mapHTTPError(api *banexg.Entry, status int, content string) *errs.Error {
	if status >= http.StatusInternalServerError {
		return nil
	}
	var rsp struct {
		Status   string          `json:"status"`
		Response json.RawMessage `json:"response"`
	}
	if json.Unmarshal([]byte(content), &rsp) == nil && rsp.Status == "err" {
		var msg string
		_ = json.Unmarshal(rsp.Response, &msg)
		return newError(msg)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound {
		return nil
	}
	return errs.NewMsg(errs.CodeInvalidRequest, "exchange rejected request (HTTP %d): %s", status, truncate(content, 200))
}

// errMap classifies exchange error strings: Hyperliquid has no numeric error codes, so matching is done on
// message fragments, in order.
var errMap = banexg.ErrMap{Words: []banexg.ErrWords{
	{Code: errs.CodeRateLimit, Any: []string{"too many cumulative requests", "rate limit"}},
	{Code: errs.CodeAccKeyError, Any: []string{"does not exist"}, And: []string{"api wallet", "user or api"}},
	{Code: errs.CodeAccKeyError, Any: []string{"invalid signature", "must deposit before"}},
	{Code: errs.CodeAccountRestricted, Any: []string{"restricted", "geoblock", "blocked", "not allowed from"}},
	{Code: errs.CodeInsufficientMargin, Any: []string{"insufficient margin"}},
	{Code: errs.CodeInsufficientFunds, Any: []string{"insufficient spot balance", "insufficient balance", "insufficient funds"}},
	{Code: errs.CodeReduceOnlyRejected, Any: []string{"reduce only"}},
	{Code: errs.CodeOrderNotFound, Any: []string{"order was never placed", "already canceled", "order not found", "unknown oid"}},
	{Code: errs.CodeDuplicateRequest, Any: []string{"duplicate", "already exists"}},
	{Code: errs.CodePrecisionViolation, Any: []string{"tick size", "invalid price", "invalid size", "decimals", "significant figures", "minimum value"}},
	{Code: errs.CodePositionModeConflict, Any: []string{"isolated", "cross margin", "margin mode", "switch leverage type"}},
	{Code: errs.CodeLeverageInvalid, Any: []string{"leverage"}},
	{Code: errs.CodeRiskLimit, Any: []string{"open interest", "position too large", "max position", "exceeds"}},
	{Code: errs.CodeSymbolInvalid, Any: []string{"unknown asset", "invalid asset", "asset not found"}},
	{Code: errs.CodeMarketUnavailable, Any: []string{"halted", "delisted", "trading is disabled", "not currently trading"}},
	{Code: errs.CodeOrderRejected, Any: []string{"post only", "could not immediately match", "invalid trigger", "would immediately"}},
	{Code: errs.CodeInvalidRequest, Any: []string{"nonce"}},
}}

func newError(message string) *errs.Error { return errMap.New("", message) }

// truncate cuts s to at most n bytes without splitting a UTF-8 sequence.
func truncate(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}
