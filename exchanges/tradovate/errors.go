package tradovate

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// reasonCodes maps the failureReason of order commands (and execution reports) to neutral codes. Unlisted
// reasons are order rejections.
var reasonCodes = map[string]int{
	"AccountClosed": errs.CodeAccountRestricted, "TradingLocked": errs.CodeAccountRestricted,
	"LiquidationOnly": errs.CodeAccountRestricted, "LiquidationOnlyBeforeExpiration": errs.CodeAccountRestricted,
	"HomeStateRestricted": errs.CodeAccountRestricted, "MultipleAccountPlanRequired": errs.CodeAccountRestricted,
	"Unauthorized": errs.CodeForbidden, "Unsupported": errs.CodeNotSupport, "AdvancedTrailingStopUnsupported": errs.CodeNotSupport,
	"InvalidContract": errs.CodeSymbolInvalid, "BackMonthProhibited": errs.CodeMarketUnavailable,
	"SessionClosed": errs.CodeMarketUnavailable, "NoQuote": errs.CodeMarketUnavailable, "NotEnoughLiquidity": errs.CodeMarketUnavailable,
	"InvalidPrice":            errs.CodePrecisionViolation,
	"MaxOrderQtyLimitReached": errs.CodeRiskLimit, "MaxOrderQtyIsNotSpecified": errs.CodeRiskLimit, "MaxPosLimitReached": errs.CodeRiskLimit,
	"MaxTotalPosLimitReached": errs.CodeRiskLimit, "MaxPosLimitMisconfigured": errs.CodeRiskLimit,
	"ExecutionProviderNotConfigured": errs.CodeServerError, "ExecutionProviderUnavailable": errs.CodeServerError,
	"RiskCheckTimeout": errs.CodeExecutionUnknown, "AnotherCommandPending": errs.CodeDuplicateRequest,
}

func reasonError(reason, text string) *errs.Error {
	code, ok := reasonCodes[reason]
	if !ok {
		code = errs.CodeOrderRejected
	}
	if text == "" {
		text = reason
	}
	return errs.NewMsg(code, "%s", text)
}

// penaltyError reports a time penalty; the penalty rides in Error.Data so the caller can wait and retry.
func penaltyError(p *penalty) *errs.Error {
	err := errs.NewMsg(errs.CodeRateLimit, "rate limited, retry after %vs (captcha required: %v) %s", p.Time, p.Captcha, p.Message)
	err.Data = p
	return err
}

func shorten(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// mapApiError turns failed HTTP responses into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	text := shorten(content)
	switch {
	case status == http.StatusLocked:
		return errs.NewMsg(errs.CodeRateLimit, "captcha penalty, retry after about one hour")
	case api != nil && api.Risky && status == http.StatusRequestTimeout:
		return errs.NewMsg(errs.CodeExecutionUnknown, "exchange did not confirm whether the trading request executed")
	case status == http.StatusUnauthorized:
		return errs.NewMsg(errs.CodeUnauthorized, "unauthorized: %s", text)
	case status == http.StatusForbidden:
		return errs.NewMsg(errs.CodeForbidden, "forbidden: %s", text)
	case status == http.StatusNotFound:
		if api != nil && strings.HasPrefix(api.Path, "order/item") {
			return errs.NewMsg(errs.CodeOrderNotFound, "order not found")
		}
		return errs.NewMsg(errs.CodeDataNotFound, "not found")
	case status == http.StatusBadRequest:
		return errs.NewMsg(errs.CodeParamInvalid, "bad request: %s", text)
	}
	return nil
}

// bodyStatus is every failure shape inside a 2xx body.
type bodyStatus struct {
	penalty
	ErrorText     string `json:"errorText"`
	FailureReason string `json:"failureReason"`
	FailureText   string `json:"failureText"`
	Violations    []struct {
		Constraint  string `json:"constraint"`
		Description string `json:"description"`
	} `json:"violations"`
}

// mapBodyError finds business errors in 2xx responses: time penalties (p-ticket), errorText, failureReason of
// order commands and validation violations.
func mapBodyError(api *banexg.Entry, status int, content string) *errs.Error {
	if !strings.HasPrefix(strings.TrimSpace(content), "{") {
		return nil
	}
	var b bodyStatus
	if json.Unmarshal([]byte(content), &b) != nil {
		return nil
	}
	switch {
	case b.Ticket != "":
		return penaltyError(&b.penalty)
	case b.ErrorText != "":
		if api != nil && strings.HasPrefix(api.Path, "auth/") {
			return errs.NewMsg(errs.CodeUnauthorized, "%s", shorten(b.ErrorText))
		}
		return errs.NewMsg(errs.CodeExchangeError, "%s", shorten(b.ErrorText))
	case b.FailureReason != "" && b.FailureReason != "Success":
		return reasonError(b.FailureReason, b.FailureText)
	case len(b.Violations) > 0:
		return errs.NewMsg(errs.CodeParamInvalid, "%s: %s", b.Violations[0].Constraint, b.Violations[0].Description)
	}
	return nil
}

// statusError maps the status of a WebSocket response (s != 200) to a neutral error.
func statusError(status int, d json.RawMessage) *errs.Error {
	text := shorten(strings.Trim(string(d), `"`))
	switch {
	case status == http.StatusTooManyRequests:
		return errs.NewMsg(errs.CodeRateLimit, "user level rate limit exceeded, wait before retrying")
	case status == http.StatusUnauthorized:
		return errs.NewMsg(errs.CodeUnauthorized, "unauthorized: %s", text)
	case status == http.StatusForbidden:
		return errs.NewMsg(errs.CodeForbidden, "forbidden: %s", text)
	case status == http.StatusNotFound:
		return errs.NewMsg(errs.CodeDataNotFound, "not found: %s", text)
	case status == http.StatusBadRequest:
		return errs.NewMsg(errs.CodeParamInvalid, "bad request: %s", text)
	case status >= http.StatusInternalServerError:
		return errs.NewMsg(errs.CodeServerError, "server error %d: %s", status, text)
	}
	return errs.NewMsg(errs.CodeExchangeError, "status %d: %s", status, text)
}

// penaltyOf extracts the time penalty of a response body, nil when there is none.
func penaltyOf(d json.RawMessage) *penalty {
	if !strings.Contains(string(d), "p-ticket") {
		return nil
	}
	var p penalty
	if json.Unmarshal(d, &p) != nil || p.Ticket == "" {
		return nil
	}
	return &p
}
