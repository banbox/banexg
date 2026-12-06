package banexg

import (
	"strings"

	"github.com/banbox/banexg/errs"
)

// MarginModeSetter is an optional adapter capability for exchanges that can switch
// the margin mode (cross/isolated) of a contract before orders are placed.
// Callers must type-assert; exchanges without the capability simply do not implement it.
// mode is MarginCross or MarginIsolated. Setting a mode that is already active succeeds.
// Exchanges refuse the change while positions or open orders exist, and return that error.
type MarginModeSetter interface {
	SetMarginMode(symbol, mode string, params map[string]interface{}) (map[string]interface{}, *errs.Error)
}

// NormalizeMarginMode returns MarginCross or MarginIsolated for a user supplied mode
// (case insensitive; "crossed" and "isolated_margin" style aliases accepted).
func NormalizeMarginMode(mode string) (string, *errs.Error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case MarginCross, "crossed", "regular_margin":
		return MarginCross, nil
	case MarginIsolated, "isolated_margin":
		return MarginIsolated, nil
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "invalid margin mode: %q, expect cross or isolated", mode)
}

// ErrMarginModeUnsupported is returned when an exchange or market cannot switch margin mode.
func ErrMarginModeUnsupported(exgName, reason string) *errs.Error {
	return errs.NewMsg(errs.CodeApiNotSupport, "%s SetMarginMode unsupported: %s", exgName, reason)
}
