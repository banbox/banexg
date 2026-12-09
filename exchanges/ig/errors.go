package ig

import (
	"net/http"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// reasonCodes maps the `reason` of a rejected deal confirmation to neutral codes; others become CodeOrderRejected.
var reasonCodes = map[string]int{
	"INSUFFICIENT_FUNDS": errs.CodeInsufficientFunds, "MARGIN_ERROR": errs.CodeInsufficientMargin,
	"MARKET_CLOSED": errs.CodeMarketUnavailable, "MARKET_CLOSED_WITH_EDITS": errs.CodeMarketUnavailable,
	"MARKET_CLOSING": errs.CodeMarketUnavailable, "MARKET_OFFLINE": errs.CodeMarketUnavailable,
	"MARKET_ORDERS_NOT_ALLOWED_ON_INSTRUMENT": errs.CodeMarketUnavailable,
	"MARKET_PHASE_UNSUPPORTED":                errs.CodeMarketUnavailable, "MARKET_STATE_UNSUPPORTED": errs.CodeMarketUnavailable,
	"INSTRUMENT_NOT_FOUND": errs.CodeSymbolInvalid, "CONTACT_SUPPORT_INSTRUMENT_ERROR": errs.CodeSymbolInvalid,
	"ORDER_NOT_FOUND": errs.CodeOrderNotFound, "POSITION_NOT_FOUND": errs.CodeOrderNotFound,
	"POSITION_NOT_AVAILABLE_TO_CANCEL": errs.CodeOrderNotCancelable, "POSITION_NOT_AVAILABLE_TO_CLOSE": errs.CodeReduceOnlyRejected,
	"CLOSING_ONLY_TRADES_ACCEPTED_ON_THIS_MARKET":   errs.CodeReduceOnlyRejected,
	"OPPOSING_DIRECTION_ORDERS_NOT_ALLOWED":         errs.CodePositionModeConflict,
	"POSITION_ALREADY_EXISTS_IN_OPPOSITE_DIRECTION": errs.CodePositionModeConflict,
	"DUPLICATE_ORDER_ERROR":                         errs.CodeDuplicateRequest,
	"ACCOUNT_NOT_ENABLED_TO_TRADING":                errs.CodeAccountRestricted, "REJECT_CFD_ORDER_ON_SPREADBET_ACCOUNT": errs.CodeAccountRestricted,
	"REJECT_SPREADBET_ORDER_ON_CFD_ACCOUNT": errs.CodeAccountRestricted,
	"MAX_AUTO_SIZE_EXCEEDED":                errs.CodeRiskLimit, "OVER_NORMAL_MARKET_SIZE": errs.CodeRiskLimit,
	"MINIMUM_ORDER_SIZE_ERROR": errs.CodeParamInvalid, "SIZE_INCREMENT": errs.CodePrecisionViolation,
	"LEVEL_TOLERANCE_ERROR": errs.CodeParamInvalid, "WRONG_SIDE_OF_MARKET": errs.CodeParamInvalid,
	"STOP_REQUIRED_ERROR": errs.CodeParamInvalid, "GOOD_TILL_DATE_IN_THE_PAST": errs.CodeParamInvalid,
	"ORDER_LOCKED": errs.CodeOrderNotCancelable,
}

func reasonError(reason, caller string) *errs.Error {
	code, ok := reasonCodes[reason]
	if !ok {
		code = errs.CodeOrderRejected
	}
	return errs.NewMsg(code, "ig %s rejected: %s", caller, reason)
}

// tokenErrors are the 401 error codes meaning the session tokens must be renewed.
var tokenErrors = []string{"client-token-invalid", "oauth-token-invalid", "account-token-invalid", "account-token-expired"}

// mapApiError turns failed HTTP responses ({"errorCode": "error.security.invalid-details"}) into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp struct {
		ErrorCode string `json:"errorCode"`
	}
	_ = utils.UnmarshalString(content, &rsp, utils.JsonNumDefault)
	ec := rsp.ErrorCode
	if ec == "" {
		return nil // generic HTTP mapping
	}
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(ec, p) {
				return true
			}
		}
		return false
	}
	code := errs.CodeExchangeError
	var data interface{}
	switch {
	case has("historical-data-allowance"):
		code = errs.CodeForbidden // the weekly allowance resets after days: retrying is pointless
	case has("exceeded-api-key-allowance", "exceeded-account-allowance", "exceeded-account-trading-allowance"):
		code = errs.CodeRateLimit
	case has(tokenErrors...):
		code, data = errs.CodeUnauthorized, tokenInvalid{}
	case has("kyc.required"):
		code = errs.CodeAccountRestricted
	case has("security.", "api-key"):
		code = errs.CodeUnauthorized
	case has("epic.unavailable", "epic.invalid", "instrument.epic"):
		code = errs.CodeSymbolInvalid
	case has("not-found"):
		code = errs.CodeOrderNotFound
	case status == http.StatusNotFound:
		code = errs.CodeDataNotFound
	case status == http.StatusBadRequest:
		code = errs.CodeParamInvalid
	case status == http.StatusForbidden:
		code = errs.CodeForbidden
	case status == http.StatusUnauthorized:
		code = errs.CodeUnauthorized
	}
	err := errs.NewMsg(code, "%s", ec)
	err.Data = data
	return err
}
