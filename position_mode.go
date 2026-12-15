package banexg

import "github.com/banbox/banexg/errs"

// PositionModeCaps is what a venue declares about its position modes (Exchange.PositionModes). The zero value
// declares nothing: the venue is one-way as far as callers may rely on, and a hedge (two-sided) account is
// reported but not traded.
type PositionModeCaps struct {
	// Hedge: the adapter trades a hedge (two-sided) account correctly: orders carry the position side the venue
	// needs, positions come back per side with Position.Hedged set.
	Hedge bool
	// SwitchNeedsFlat: the venue refuses a mode switch while the account holds positions.
	SwitchNeedsFlat bool
	// SwitchNeedsNoOrders: the venue refuses a mode switch while the account has open orders.
	SwitchNeedsNoOrders bool
}

// PositionModeFetcher reads the position mode of the account on the session's market type. It returns
// PosModeHedge or PosModeOneWay, never "": a mode the venue does not state is an error.
type PositionModeFetcher interface {
	FetchPositionMode(params map[string]interface{}) (string, *errs.Error)
}

// PositionModeSetter switches the position mode of the account (PosModeHedge or PosModeOneWay) on the session's
// market type. Setting the mode that is active succeeds. A venue refuses the switch while positions or open
// orders exist (PositionModeCaps.SwitchNeedsFlat / SwitchNeedsNoOrders) with errs.CodePositionModeConflict, and a
// key without trading permission with errs.CodeForbidden or errs.CodeAccountRestricted.
type PositionModeSetter interface {
	SetPositionMode(mode string, params map[string]interface{}) *errs.Error
}

// PositionModeCapsOf returns the position mode capabilities v declares; the zero value for a venue that
// declares none.
func PositionModeCapsOf(v Venue) PositionModeCaps {
	if holder, ok := v.(interface{ GetExg() *Exchange }); ok {
		if e := holder.GetExg(); e != nil {
			return e.PositionModes
		}
	}
	return PositionModeCaps{}
}

// ParsePositionModeArg validates the mode argument of SetPositionMode.
func ParsePositionModeArg(mode string) (string, *errs.Error) {
	switch NormalizePosMode(mode) {
	case PosModeHedge:
		return PosModeHedge, nil
	case PosModeOneWay:
		return PosModeOneWay, nil
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "invalid position mode: %q, expect %s or %s", mode, PosModeHedge, PosModeOneWay)
}
