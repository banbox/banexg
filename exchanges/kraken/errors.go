package kraken

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// spotErrCodes maps Spot error prefixes ("E<category>:<message>") to neutral codes.
var spotErrCodes = map[string]int{
	"EAPI:Invalid key": errs.CodeAccKeyError, "EAPI:Invalid signature": errs.CodeAccKeyError,
	"EAPI:Invalid nonce": errs.CodeInvalidRequest, "EAPI:Feature disabled": errs.CodeForbidden,
	"EGeneral:Permission denied": errs.CodeForbidden, "EGeneral:Invalid arguments": errs.CodeParamInvalid,
	"EGeneral:Temporary lockout": errs.CodeTemporarilyBanned, "EGeneral:Internal error": errs.CodeServerError,
	"EAPI:Rate limit exceeded": errs.CodeRateLimit, "EOrder:Rate limit exceeded": errs.CodeRateLimit,
	"EService:Unavailable": errs.CodeSystemBusy, "EService:Busy": errs.CodeSystemBusy, "EService:Deadline elapsed": errs.CodeExecutionUnknown,
	"EService:Market in":        errs.CodeMarketUnavailable,
	"EOrder:Insufficient funds": errs.CodeInsufficientFunds, "EOrder:Insufficient margin": errs.CodeInsufficientMargin,
	"EOrder:Unknown order": errs.CodeOrderNotFound, "EOrder:Post only order": errs.CodeOrderWouldTrigger,
	"EOrder:Reduce only": errs.CodeReduceOnlyRejected, "EOrder:Positions limit exceeded": errs.CodeRiskLimit,
	"EOrder:Margin allowance exceeded": errs.CodeRiskLimit, "EOrder:Trading agreement required": errs.CodeAccountRestricted,
	"EOrder:": errs.CodeOrderRejected, "EQuery:Unknown asset pair": errs.CodeSymbolInvalid, "EQuery:Invalid asset pair": errs.CodeSymbolInvalid,
	"EQuery:": errs.CodeParamInvalid, "ETrade:": errs.CodeAccountRestricted,
}

// futErrCodes maps Futures `error` values and sendStatus/editStatus/cancelStatus statuses to neutral codes.
var futErrCodes = map[string]int{
	"authenticationError": errs.CodeAccKeyError, "apiLimitExceeded": errs.CodeRateLimit,
	"requiredArgumentMissing": errs.CodeParamRequired, "invalidArgument": errs.CodeParamInvalid, "unavailable": errs.CodeSystemBusy,
	"nonceBelowThreshold": errs.CodeInvalidRequest, "nonceDuplicate": errs.CodeInvalidRequest,
	"invalidOrderType": errs.CodeParamInvalid, "invalidSide": errs.CodeParamInvalid, "invalidSize": errs.CodeParamInvalid,
	"invalidPrice": errs.CodeParamInvalid, "clientOrderIdTooLong": errs.CodeParamInvalid,
	"insufficientAvailableFunds": errs.CodeInsufficientMargin, "maxPositionViolation": errs.CodeRiskLimit,
	"marketSuspended": errs.CodeMarketUnavailable, "marketInactive": errs.CodeMarketUnavailable,
	"clientOrderIdAlreadyExist": errs.CodeDuplicateRequest, "postWouldExecute": errs.CodeOrderWouldTrigger,
	"wouldNotReducePosition": errs.CodeReduceOnlyRejected, "orderForEditNotFound": errs.CodeOrderNotFound,
	"notFound": errs.CodeOrderNotFound, "filled": errs.CodeOrderNotCancelable,
	"selfFill": errs.CodeOrderRejected, "tooManySmallOrders": errs.CodeOrderRejected, "outsidePriceCollar": errs.CodeOrderRejected,
	"iocWouldNotExecute": errs.CodeOrderRejected, "orderForEditNotAStop": errs.CodeParamInvalid,
}

func mapSpotError(msgs []string) *errs.Error {
	code, text := errs.CodeExchangeError, strings.Join(msgs, "; ")
	for _, msg := range msgs {
		best := 0
		for prefix, c := range spotErrCodes {
			if strings.HasPrefix(msg, prefix) && len(prefix) > best {
				best, code = len(prefix), c
			}
		}
		if best > 0 {
			break
		}
	}
	return errs.NewMsg(code, "%s", text)
}

func mapFutError(msg string) *errs.Error {
	code, ok := futErrCodes[msg]
	if !ok {
		code = errs.CodeExchangeError
	}
	return errs.NewMsg(code, "%s", msg)
}

// checkFutStatus turns a failed sendStatus/editStatus/cancelStatus status into an error.
func checkFutStatus(status string, okStatus ...string) *errs.Error {
	for _, s := range okStatus {
		if s == status {
			return nil
		}
	}
	return mapFutError(status)
}

// mapApiError converts failed HTTP responses (status >= 400) of either API into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp struct {
		Error  json.RawMessage `json:"error"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal([]byte(content), &rsp) != nil {
		return nil
	}
	var list []string
	var one string
	if json.Unmarshal(rsp.Error, &list) == nil && len(list) > 0 {
		return mapSpotError(list)
	}
	if json.Unmarshal(rsp.Error, &one) == nil && one != "" {
		return mapFutError(one)
	}
	if len(rsp.Errors) > 0 {
		return errs.NewMsg(errs.CodeExchangeError, "%s", rsp.Errors[0].Message)
	}
	return nil
}
