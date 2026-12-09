package saxo

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// errorCodes maps Saxo ErrorCode values (order placement and general) to neutral codes. Unlisted codes of
// order endpoints map to CodeOrderRejected, of other endpoints to CodeExchangeError.
var errorCodes = map[string]int{
	"InsufficientCash": errs.CodeInsufficientFunds, "InsufficientCash_CausedByOvernightAddOn": errs.CodeInsufficientFunds,
	"WouldExceedMargin": errs.CodeInsufficientMargin, "WouldExceedMarginCeiling": errs.CodeInsufficientMargin,
	"WouldExceedMaxCreditLine": errs.CodeInsufficientMargin, "WouldExceedMaxCreditLineLimit": errs.CodeInsufficientMargin,
	"WouldExceedTradingLine": errs.CodeInsufficientMargin, "WouldExceedAccountValueProtectionLimit": errs.CodeInsufficientMargin,
	"WouldComeTooCloseToAccountValueProtectionLimit": errs.CodeInsufficientMargin,
	"IllegalInstrumentId":                            errs.CodeSymbolInvalid, "InvalidUic": errs.CodeSymbolInvalid, "IllegalAssetType": errs.CodeSymbolInvalid,
	"InvalidAssetType": errs.CodeSymbolInvalid, "InstrumentHasExpired": errs.CodeMarketUnavailable,
	"OrderNotFound": errs.CodeOrderNotFound, "OrderIdNotSpecified": errs.CodeParamRequired,
	"MarketClosed": errs.CodeMarketUnavailable, "NotTradableAtPresent": errs.CodeMarketUnavailable,
	"InstrumentDisabledForTrading": errs.CodeMarketUnavailable, "TradingDisabled": errs.CodeMarketUnavailable,
	"InstrumentNotAllowed": errs.CodeMarketUnavailable, "NotPrimarySession": errs.CodeMarketUnavailable,
	"PriceNotInTickSizeIncrements": errs.CodePrecisionViolation, "AmountNotInLotSize": errs.CodePrecisionViolation,
	"AmountBelowMinimumLotSize": errs.CodePrecisionViolation, "OrderValueToSmall": errs.CodePrecisionViolation, // sic: Saxo spells it so
	"IllegalAmount":                      errs.CodePrecisionViolation,
	"OrderSizeGreaterThanMaximumAllowed": errs.CodeRiskLimit, "OrderValueTooLarge": errs.CodeRiskLimit,
	"ClientExposureLimitation": errs.CodeRiskLimit, "ContactExposureLimitation": errs.CodeRiskLimit,
	"ForcedExposureReductionViolation": errs.CodeRiskLimit,
	"OnlySidedReductionAllowed":        errs.CodeReduceOnlyRejected,
	"OnWrongSideOfMarket":              errs.CodeOrderWouldTrigger, "ConditionOnWrongSideOfMarket": errs.CodeOrderWouldTrigger,
	"ClientCountrySanctioned": errs.CodeAccountRestricted, "TradingOnNonFundedAccount": errs.CodeAccountRestricted,
	"IllegalAccount": errs.CodeAccountRestricted, "OrderNotSupportedForAccountType": errs.CodeAccountRestricted,
	"OrderIsRestrictedForAccountManagementType": errs.CodeAccountRestricted,
	"InvalidModelState":                         errs.CodeParamInvalid, "InvalidRequest": errs.CodeParamInvalid,
	"OrderCommandTimeout": errs.CodeExecutionUnknown, "TradeNotCompleted": errs.CodeExecutionUnknown,
	"OrderCommandPending":       errs.CodeExecutionUnknown,
	"SubscriptionLimitExceeded": errs.CodeRateLimit,
}

func codeError(code, msg string, byDefault int) *errs.Error {
	c, ok := errorCodes[code]
	if !ok {
		c = byDefault
	}
	if msg == "" {
		msg = code
	} else if code != "" {
		msg = code + ": " + msg
	}
	return errs.NewMsg(c, "%s", msg)
}

type errBody struct {
	ErrorCode  string              `json:"ErrorCode"`
	Message    string              `json:"Message"`
	ModelState map[string][]string `json:"ModelState"`
	ErrorInfo  *errorInfo          `json:"ErrorInfo"`
	OrderId    utils.Str           `json:"OrderId"`
	Orders     []struct {
		ErrorInfo *errorInfo `json:"ErrorInfo"`
	} `json:"Orders"`
}

// info returns the first error of the body: the entry order error, the top level one, or a related order error.
func (b *errBody) info() *errorInfo {
	if b.ErrorInfo != nil && b.ErrorInfo.ErrorCode != "" {
		return b.ErrorInfo
	}
	if b.ErrorCode != "" && b.ErrorCode != "None" { // "None" accompanies plain HTTP errors such as 403 "Access denied.": the status decides
		msg := b.Message
		for k, v := range b.ModelState {
			msg += " " + k + ": " + strings.Join(v, "; ")
		}
		return &errorInfo{ErrorCode: b.ErrorCode, Message: strings.TrimSpace(msg)}
	}
	for _, o := range b.Orders {
		if o.ErrorInfo != nil && o.ErrorInfo.ErrorCode != "" && o.ErrorInfo.ErrorCode != "OrderNotPlaced" {
			return o.ErrorInfo
		}
	}
	return nil
}

// mapApiError turns failed HTTP responses into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	if status == http.StatusConflict && api != nil && api.Risky {
		return errs.NewMsg(errs.CodeDuplicateRequest, "request id already used within 15 seconds (x-request-id of params[%q])", ParamRequestID)
	}
	var body errBody
	if utils.UnmarshalString(content, &body, utils.JsonNumDefault) == nil {
		if info := body.info(); info != nil {
			byDefault := errs.CodeExchangeError
			if api != nil && api.Risky {
				byDefault = errs.CodeOrderRejected
			}
			return codeError(info.ErrorCode, info.Message, byDefault)
		}
	}
	return nil // the root maps the status
}

// mapBodyError finds order errors in 2xx/202 responses of trading endpoints (ErrorInfo next to OrderId).
func mapBodyError(api *banexg.Entry, status int, content string) *errs.Error {
	if api == nil || !api.Risky || !strings.Contains(content, "ErrorInfo") {
		return nil
	}
	var body errBody
	if utils.UnmarshalString(content, &body, utils.JsonNumDefault) != nil {
		return nil
	}
	if info := body.info(); info != nil {
		msg := info.Message
		if body.OrderId != "" {
			msg += " (OrderId " + string(body.OrderId) + ")"
		}
		return codeError(info.ErrorCode, msg, errs.CodeOrderRejected)
	}
	return nil
}

// rateLimitWait reads the reset seconds of the throttled limit group: Saxo sends no Retry-After, only
// X-RateLimit-<Group>-Reset (and -Remaining) per group. The group with no requests left wins, else the shortest reset.
func rateLimitWait(h http.Header) (int64, bool) {
	var best, limited int64 = 0, 0
	for k, v := range h {
		group, ok := strings.CutSuffix(k, "-Reset")
		if !ok || !strings.HasPrefix(k, "X-Ratelimit-") || len(v) == 0 {
			continue
		}
		secs, err := strconv.ParseInt(v[0], 10, 64)
		if err != nil || secs <= 0 {
			continue
		}
		if rem := h.Get(group + "-Remaining"); rem == "0" {
			limited = max(limited, secs)
		}
		if best == 0 || secs < best {
			best = secs
		}
	}
	if limited > 0 {
		return limited, true
	}
	return best, best > 0
}
