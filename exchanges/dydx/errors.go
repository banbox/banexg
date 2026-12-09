package dydx

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// mapHTTPError maps non-2xx responses. The Indexer answers {"errors":[{"msg":...}]}, the node gateway
// {"code":n,"message":...}.
func mapHTTPError(api *banexg.Entry, status int, content string) *errs.Error {
	if status >= http.StatusInternalServerError {
		return nil
	}
	msg := ""
	var ind struct {
		Errors []struct {
			Msg string `json:"msg"`
		} `json:"errors"`
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(content), &ind) == nil {
		if len(ind.Errors) > 0 {
			msg = ind.Errors[0].Msg
		} else {
			msg = ind.Message
		}
	}
	if msg == "" {
		return nil
	}
	res := errMap.New("", msg).Code
	if res == errs.CodeExchangeError && status == http.StatusNotFound {
		res = errs.CodeDataNotFound
	}
	return errs.NewMsg(res, "dydx error (HTTP %d): %s", status, msg)
}

// errMap picks the error code from the message; dYdX has no stable numeric codes across Indexer and node.
var errMap = banexg.ErrMap{Words: []banexg.ErrWords{
	{Code: errs.CodeOrderNotFound, Any: []string{"unable to find order", "order not found", "does not exist"}},
	{Code: errs.CodeDataNotFound, Any: []string{"no subaccount found", "not found"}},
	{Code: errs.CodeInvalidRequest, Any: []string{"sequence mismatch", "incorrect account sequence"}},
	{Code: errs.CodeInsufficientFunds, Any: []string{"insufficient"}},
	{Code: errs.CodeSignFail, Any: []string{"signature verification failed", "invalid signature"}},
	{Code: errs.CodeRateLimit, Any: []string{"rate limit", "too many requests"}},
}}

// txMap classifies the log of a rejected broadcast; anything else is a rejected order.
var txMap = banexg.ErrMap{Words: []banexg.ErrWords{
	{Code: errs.CodeInvalidRequest, Any: []string{"sequence mismatch", "incorrect account sequence"}},
	{Code: errs.CodeInsufficientMargin, Any: []string{"insufficient", "undercollateralized", "collateral", "equity tier"}},
	{Code: errs.CodeSignFail, Any: []string{"signature verification failed"}},
	{Code: errs.CodeDuplicateRequest, Any: []string{"already exists", "duplicate", "already been placed"}},
	{Code: errs.CodeOrderNotFound, Any: []string{"does not exist", "not found"}},
	{Code: errs.CodeInvalidRequest, Any: []string{"good til", "goodtilblock", "block height"}},
	{Code: errs.CodeReduceOnlyRejected, Any: []string{"reduce"}},
	{Code: errs.CodePrecisionViolation, Any: []string{"tick", "step base", "subticks", "quantums"}},
	{Code: errs.CodeExchangeError, Any: []string{"out of gas"}},
	{Code: errs.CodeOrderRejected, Any: []string{""}},
}}

// txError converts a rejected broadcast (CheckTx failure: code != 0) to an error.
func txError(codespace string, code int, rawLog string) *errs.Error {
	return errs.NewMsg(txMap.New("", rawLog).Code, "dydx tx rejected (%s code %d): %s", codespace, code, rawLog)
}

// seqMismatch reports whether a rejected transaction failed on the account sequence.
func seqMismatch(rawLog string) bool {
	lower := strings.ToLower(rawLog)
	return strings.Contains(lower, "sequence mismatch") || strings.Contains(lower, "incorrect account sequence")
}
