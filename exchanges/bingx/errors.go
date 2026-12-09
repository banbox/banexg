package bingx

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// errCodes maps BingX business codes (docs "Error Code Reference") to neutral codes.
var errCodes = map[string]int{
	// gateway
	"100001": errs.CodeAccKeyError, "100412": errs.CodeAccKeyError, "100413": errs.CodeAccKeyError,
	"100421": errs.CodeAccKeyError, // timestamp missing or out of recvWindow
	"100004": errs.CodeForbidden, "100419": errs.CodeForbidden, "100403": errs.CodeForbidden,
	"100400": errs.CodeParamInvalid, "100404": errs.CodeParamInvalid,
	"100410": errs.CodeRateLimit, "100500": errs.CodeSystemBusy,
	// spot
	"100202": errs.CodeInsufficientFunds, "100204": errs.CodeDataNotFound,
	"100440": errs.CodeOrderRejected, "100441": errs.CodeAccountRestricted, "101402": errs.CodeAccountRestricted,
	"100490": errs.CodeMarketUnavailable,
	// futures
	"101201": errs.CodeLeverageInvalid, "101414": errs.CodeLeverageInvalid,
	"101202": errs.CodeOrderRejected, "101211": errs.CodeOrderRejected, "101400": errs.CodeOrderRejected,
	"101419": errs.CodeOrderRejected, "101485": errs.CodeOrderRejected, "110400": errs.CodeOrderRejected,
	"110402": errs.CodeOrderRejected, "110422": errs.CodeOrderRejected, "110425": errs.CodeOrderRejected,
	"101204": errs.CodeInsufficientMargin, "101253": errs.CodeInsufficientMargin, "101212": errs.CodeInsufficientMargin,
	"101206": errs.CodeInsufficientFunds, "110424": errs.CodeInsufficientFunds,
	"101205": errs.CodeReduceOnlyRejected, "101290": errs.CodeReduceOnlyRejected, "109420": errs.CodeReduceOnlyRejected,
	"110203": errs.CodeReduceOnlyRejected,
	"101210": errs.CodeAccountRestricted, "101484": errs.CodeAccountRestricted, "101483": errs.CodeAccountRestricted,
	"101215": errs.CodeOrderWouldTrigger,
	"101481": errs.CodeDuplicateRequest, "109201": errs.CodeDuplicateRequest,
	"101415": errs.CodeMarketUnavailable, "109417": errs.CodeMarketUnavailable, "109418": errs.CodeMarketUnavailable,
	"110280": errs.CodeMarketUnavailable, "101413": errs.CodeMarketUnavailable, "104424": errs.CodeMarketUnavailable,
	"109425": errs.CodeSymbolInvalid,
	"109421": errs.CodeOrderNotFound,
	"101429": errs.CodeRiskLimit, "112414": errs.CodeRiskLimit, "101209": errs.CodeRiskLimit, "110287": errs.CodeRiskLimit,
	"104103": errs.CodePositionModeConflict, "104108": errs.CodePositionModeConflict, "101479": errs.CodePositionModeConflict,
	"109400": errs.CodeParamInvalid,
	"109403": errs.CodeRateLimit, "109429": errs.CodeRateLimit,
	"109500": errs.CodeSystemBusy, "110500": errs.CodeSystemBusy, "101214": errs.CodeSystemBusy, "101219": errs.CodeSystemBusy,
}

var errMap = banexg.ErrMap{Codes: errCodes, Words: []banexg.ErrWords{{Code: errs.CodeReduceOnlyRejected, Any: []string{"reduce"}}}}

// envelope is the common response frame {"code":0,"msg":"","data":...}.
type envelope struct {
	Code utils.Str       `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// bodyError returns the neutral error carried by a response body, or nil when the body reports success.
// Spot code 100404 / 100400 with an order query means the order is unknown.
func bodyError(api *banexg.Entry, content string) *errs.Error {
	if !strings.HasPrefix(strings.TrimSpace(content), "{") {
		return nil
	}
	var rsp envelope
	if json.Unmarshal([]byte(content), &rsp) != nil || rsp.Code == "" || rsp.Code == "0" {
		return nil
	}
	return newError(api, string(rsp.Code), rsp.Msg)
}

func newError(api *banexg.Entry, code, msg string) *errs.Error {
	kind := errMap.New(code, msg).Code
	// 100421 is a clock error at the gateway but "request rejected" (order cap, pair closed to the API) on trading calls
	if code == "100421" && !strings.Contains(strings.ToLower(msg), "timestamp") {
		kind = errs.CodeOrderRejected
	}
	// spot reports a missing order as 100404 on query/cancel endpoints
	if code == "100404" && api != nil && strings.Contains(api.Path, "trade/") {
		kind = errs.CodeOrderNotFound
	}
	return errs.NewMsg(kind, "%s", msg)
}

// mapApiError handles failed HTTP responses (status >= 400) and business errors inside HTTP 200 bodies.
func mapApiError(api *banexg.Entry, _ int, content string) *errs.Error {
	return bodyError(api, content)
}
