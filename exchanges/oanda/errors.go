package oanda

import (
	"net/http"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// reasonCodes maps OANDA TransactionRejectReason / OrderCancelReason values to neutral codes.
// Unlisted *_PRECISION_EXCEEDED reasons map to CodePrecisionViolation, other reasons to CodeOrderRejected.
var reasonCodes = map[string]int{
	"INSUFFICIENT_MARGIN": errs.CodeInsufficientMargin, "INSUFFICIENT_FUNDS": errs.CodeInsufficientFunds,
	"MARGIN_CHECK_VIOLATION": errs.CodeInsufficientMargin, "REGULATORY_MARGIN_CHECK_VIOLATION": errs.CodeInsufficientMargin,
	"REGULATORY_MARGIN_CALL_VIOLATION": errs.CodeInsufficientMargin,
	"INSTRUMENT_BID_HALTED":            errs.CodeMarketUnavailable, "INSTRUMENT_ASK_HALTED": errs.CodeMarketUnavailable,
	"PENDING_ORDERS_ALLOWED_EXCEEDED": errs.CodeRiskLimit, "OPEN_TRADES_ALLOWED_EXCEEDED": errs.CodeRiskLimit,
	"ACCOUNT_POSITION_VALUE_LIMIT_EXCEEDED": errs.CodeRiskLimit,
	"ACCOUNT_NEW_POSITIONS_LOCKED":          errs.CodeAccountRestricted, "ACCOUNT_ORDER_FILL_LOCKED": errs.CodeAccountRestricted,
	"MARGIN_RATE_INVALID": errs.CodeLeverageInvalid, "MARGIN_RATE_WOULD_TRIGGER_CLOSEOUT": errs.CodeLeverageInvalid,
	"MARGIN_RATE_WOULD_TRIGGER_MARGIN_CALL": errs.CodeLeverageInvalid,
	"INSTRUMENT_NOT_TRADEABLE":              errs.CodeMarketUnavailable, "MARKET_HALTED": errs.CodeMarketUnavailable,
	"INSTRUMENT_PRICE_UNKNOWN": errs.CodeMarketUnavailable,
	"INSTRUMENT_UNKNOWN":       errs.CodeSymbolInvalid, "INSTRUMENT_MISSING": errs.CodeSymbolInvalid,
	"ORDER_DOESNT_EXIST": errs.CodeOrderNotFound, "TRADE_DOESNT_EXIST": errs.CodeOrderNotFound,
	"ORDER_ID_UNSPECIFIED": errs.CodeParamRequired, "TRADE_ID_UNSPECIFIED": errs.CodeParamRequired,
	"ACCOUNT_NOT_ACTIVE": errs.CodeAccountRestricted, "ACCOUNT_LOCKED": errs.CodeAccountRestricted,
	"ACCOUNT_ORDER_CREATION_LOCKED": errs.CodeAccountRestricted, "ACCOUNT_ORDER_CANCEL_LOCKED": errs.CodeAccountRestricted,
	"ACCOUNT_CONFIGURATION_LOCKED":   errs.CodeAccountRestricted,
	"CLIENT_ORDER_ID_ALREADY_EXISTS": errs.CodeDuplicateRequest, "CLIENT_TRADE_ID_ALREADY_EXISTS": errs.CodeDuplicateRequest,
	"UNITS_LIMIT_EXCEEDED": errs.CodeRiskLimit, "POSITION_SIZE_EXCEEDED": errs.CodeRiskLimit,
	"CLOSEOUT_POSITION_DOESNT_EXIST": errs.CodeReduceOnlyRejected,
	"INTERNAL_SERVER_ERROR":          errs.CodeServerError,
}

func reasonError(reason, msg string) *errs.Error {
	code, ok := reasonCodes[reason]
	if !ok {
		code = errs.CodeOrderRejected
		if strings.HasSuffix(reason, "_PRECISION_EXCEEDED") {
			code = errs.CodePrecisionViolation
		}
	}
	if msg == "" {
		msg = reason
	}
	return errs.NewMsg(code, "%s", msg)
}

// mapApiError turns failed HTTP responses into neutral errors. Order endpoints put the reason in
// order{Reject,CancelReject}Transaction.rejectReason; every other error carries errorMessage only.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp struct {
		ErrorCode    string `json:"errorCode"`
		ErrorMessage string `json:"errorMessage"`
		Reject       struct {
			RejectReason string `json:"rejectReason"`
		} `json:"orderRejectTransaction"`
		CancelReject struct {
			RejectReason string `json:"rejectReason"`
		} `json:"orderCancelRejectTransaction"`
	}
	if utils.UnmarshalString(content, &rsp, utils.JsonNumDefault) != nil {
		return nil
	}
	reason := rsp.Reject.RejectReason
	if reason == "" {
		reason = rsp.CancelReject.RejectReason
	}
	if reason != "" {
		return reasonError(reason, rsp.ErrorMessage)
	}
	code := errs.CodeExchangeError
	switch status {
	case http.StatusBadRequest:
		code = errs.CodeParamInvalid
	case http.StatusUnauthorized:
		code = errs.CodeUnauthorized
	case http.StatusForbidden:
		code = errs.CodeForbidden
	case http.StatusNotFound:
		code = errs.CodeDataNotFound
		if api != nil && strings.Contains(api.Path, "orders/{orderSpecifier}") {
			code = errs.CodeOrderNotFound // GET/PUT of an order that does not exist (cancel carries a reject reason)
		}
	}
	if rsp.ErrorMessage == "" {
		return nil
	}
	return errs.NewMsg(code, "%s", rsp.ErrorMessage)
}
