package tiger

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// msgCodes maps substrings of the lower-cased message to neutral codes, in priority order. The trade codes
// 1100/1200/1300 cover many different causes, so the message decides (docs.itigerup.com/docs/error-code).
var msgCodes = []struct {
	sub  string
	code int
}{
	{"failed to verify signature", errs.CodeSignFail},
	{"failed to get developer information", errs.CodeAccKeyError},
	{"invalid symbols", errs.CodeSymbolInvalid},
	{"duplicate", errs.CodeDuplicateRequest},
	{"not found", errs.CodeOrderNotFound},
	{"does not exist", errs.CodeOrderNotFound},
	{"cannot be cancel", errs.CodeOrderNotCancelable},
	{"insufficient", errs.CodeInsufficientFunds},
	{"buying power", errs.CodeInsufficientFunds},
	{"exceeds your currently available", errs.CodeInsufficientFunds},
	{"cannot be placed at this moment", errs.CodeMarketUnavailable},
	{"cannot be place at this moment", errs.CodeMarketUnavailable},
	{"don't support trading of this stock", errs.CodeSymbolInvalid},
}

// codeMap maps the business `code` of a response to neutral codes (when no message rule matched).
var codeMap = map[int]int{
	1:    errs.CodeServerError,
	2:    errs.CodeTimeout,
	4:    errs.CodeForbidden,
	5:    errs.CodeRateLimit,
	1000: errs.CodeInvalidRequest,
	1010: errs.CodeParamInvalid,
	2400: errs.CodeAccKeyError, // HK licence token expired / invalid
	4000: errs.CodeForbidden,   // no market data permission / quota
	4001: errs.CodeStreamExpired,
}

type bodyHead struct {
	Code    utils.Num `json:"code"`
	Message string    `json:"message"`
}

// mapBodyError reads the business error of an HTTP 200 response: {"code":1010,"message":"..."}; nil means success.
func mapBodyError(api *banexg.Entry, _ int, content string) *errs.Error {
	var head bodyHead
	if err := utils.UnmarshalString(content, &head, utils.JsonNumDefault); err != nil || head.Code == 0 {
		return nil
	}
	return toError(api, int(head.Code), head.Message)
}

func toError(api *banexg.Entry, code int, msg string) *errs.Error {
	low := strings.ToLower(msg)
	for _, it := range msgCodes {
		if strings.Contains(low, it.sub) {
			return errs.NewMsg(it.code, "tiger %d: %s", code, msg)
		}
	}
	risky := api != nil && api.Risky
	switch {
	case code == 1 || code == 2:
		if risky { // the request may have reached the broker
			return errs.NewMsg(errs.CodeExecutionUnknown, "tiger %d: %s", code, msg)
		}
	case code >= 1100 && code < 2100:
		if risky {
			return errs.NewMsg(errs.CodeOrderRejected, "tiger %d: %s", code, msg)
		}
		return errs.NewMsg(errs.CodeInvalidRequest, "tiger %d: %s", code, msg)
	case code >= 2100 && code < 2400:
		return errs.NewMsg(errs.CodeExchangeError, "tiger %d: %s", code, msg)
	case code >= 3000 && code < 4000:
		return errs.NewMsg(errs.CodeExchangeError, "tiger %d: %s", code, msg)
	}
	if c, ok := codeMap[code]; ok {
		return errs.NewMsg(c, "tiger %d: %s", code, msg)
	}
	return errs.NewMsg(errs.CodeExchangeError, "tiger %d: %s", code, msg)
}

// mapApiError handles non-2xx responses: 429 comes with code 5, 5xx on trading requests is unknown execution.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	if err := mapBodyError(api, status, content); err != nil {
		return err
	}
	return nil // shared HTTP status mapping
}
