package paradex

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// errCodes maps the error codes of the API (responses.ErrorCode of the official OpenAPI) to standard codes.
// Unknown codes of a 4xx response become CodeExchangeError.
var errCodes = map[string]int{
	"INVALID_TOKEN": errs.CodeUnauthorized, "UNAUTHORIZED_ERROR": errs.CodeUnauthorized,
	// the account is registered but its contract is deployed by the first deposit: trading is refused until then
	"NOT_ONBOARDED":     errs.CodeAccountRestricted,
	"ACCOUNT_NOT_FOUND": errs.CodeAccKeyError, "INVALID_STARKNET_ADDRESS": errs.CodeAccKeyError, "PUBLIC_KEY_INVALID": errs.CodeSignFail,
	"INVALID_STARKNET_SIGNATURE": errs.CodeSignFail, "STARKNET_SIGNATURE_VERIFICATION_FAILED": errs.CodeSignFail,
	"INVALID_ORDER_SIGNATURE": errs.CodeSignFail, "INVALID_SIGNATURE": errs.CodeSignFail, "INVALID_SUBKEY": errs.CodeSignFail,
	"SUBKEY_REVOKED": errs.CodeSignFail, "INVALID_TIMESTAMP": errs.CodeInvalidRequest,
	"GEO_IP_BLOCK": errs.CodeAccountRestricted, "ETHEREUM_ADDRESS_BLOCKED": errs.CodeAccountRestricted,
	"IP_NOT_ALLOWED": errs.CodeForbidden, "NO_ACCESS_TO_MARKET": errs.CodeForbidden,
	"VALIDATION_ERROR": errs.CodeParamInvalid, "BINDING_ERROR": errs.CodeParamInvalid, "INVALID_REQUEST_PARAMETER": errs.CodeParamInvalid,
	"INVALID_ORDER_SIZE": errs.CodePrecisionViolation, "INVALID_SYMBOL": errs.CodeSymbolInvalid, "MARKET_NOT_FOUND": errs.CodeSymbolInvalid,
	"MARKET_NOT_OPEN": errs.CodeMarketUnavailable, "SYSTEM_STATUS_POST_ONLY": errs.CodeMarketUnavailable,
	"SYSTEM_STATUS_CANCEL_ONLY": errs.CodeMarketUnavailable, "MARKET_MARGIN_RESTRICTED": errs.CodeRiskLimit,
	"ORDER_ID_NOT_FOUND": errs.CodeOrderNotFound, "CLIENT_ORDER_ID_NOT_FOUND": errs.CodeOrderNotFound,
	"ORDER_IS_CLOSED": errs.CodeOrderNotCancelable, "ORDER_IS_NOT_OPEN": errs.CodeOrderNotCancelable,
	"DUPLICATED_CLIENT_ID": errs.CodeDuplicateRequest, "NOT_FOUND": errs.CodeDataNotFound,
	"INTERNAL_ERROR": errs.CodeServerError, "SERVICE_UNAVAILABLE": errs.CodeServerError,
}

func newError(b *errBody) *errs.Error {
	code, ok := errCodes[b.Error]
	if !ok {
		code = errs.CodeExchangeError
	}
	return errs.NewMsg(code, "paradex error %s: %s", b.Error, b.Message)
}

// mapHTTPError maps non-2xx responses, which carry {"error": CODE, "message": text}.
func mapHTTPError(api *banexg.Entry, status int, content string) *errs.Error {
	var body errBody
	if json.Unmarshal([]byte(content), &body) == nil && body.Error != "" {
		return newError(&body)
	}
	return nil // fall back to the status based mapping of the root
}
