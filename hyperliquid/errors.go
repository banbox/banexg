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
	switch {
	case status == http.StatusTooManyRequests:
		return errs.NewMsg(errs.CodeRateLimit, "exchange rate limit exceeded")
	case status >= http.StatusInternalServerError && api != nil && api.Risky:
		return errs.NewMsg(errs.CodeExecutionUnknown, "exchange did not confirm whether the trading request executed")
	case status >= http.StatusInternalServerError:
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

// newError classifies an exchange error string. Hyperliquid has no numeric error codes,
// so matching is done on message fragments (lower case).
func newError(message string) *errs.Error {
	msg := strings.ToLower(message)
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(msg, s) {
				return true
			}
		}
		return false
	}
	code := errs.CodeExchangeError
	switch {
	case has("too many cumulative requests", "rate limit"):
		code = errs.CodeRateLimit
	case has("does not exist") && has("api wallet", "user or api"), has("invalid signature", "must deposit before"):
		code = errs.CodeAccKeyError
	case has("restricted", "geoblock", "blocked", "not allowed from"):
		code = errs.CodeAccountRestricted
	case has("insufficient margin"):
		code = errs.CodeInsufficientMargin
	case has("insufficient spot balance", "insufficient balance", "insufficient funds"):
		code = errs.CodeInsufficientFunds
	case has("reduce only"):
		code = errs.CodeReduceOnlyRejected
	case has("order was never placed", "already canceled", "order not found", "unknown oid"):
		code = errs.CodeOrderNotFound
	case has("duplicate", "already exists"):
		code = errs.CodeDuplicateRequest
	case has("tick size", "invalid price", "invalid size", "decimals", "significant figures", "minimum value"):
		code = errs.CodePrecisionViolation
	case has("isolated", "cross margin", "margin mode", "switch leverage type"):
		code = errs.CodePositionModeConflict
	case has("leverage"):
		code = errs.CodeLeverageInvalid
	case has("open interest", "position too large", "max position", "exceeds"):
		code = errs.CodeRiskLimit
	case has("unknown asset", "invalid asset", "asset not found"):
		code = errs.CodeSymbolInvalid
	case has("halted", "delisted", "trading is disabled", "not currently trading"):
		code = errs.CodeMarketUnavailable
	case has("post only", "could not immediately match", "invalid trigger", "would immediately"):
		code = errs.CodeOrderRejected
	case has("nonce"):
		code = errs.CodeInvalidRequest
	}
	return errs.NewMsg(code, "%s", message)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
