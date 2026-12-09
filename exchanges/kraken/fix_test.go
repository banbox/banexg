package kraken

import (
	"bytes"
	"encoding/gob"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Spot and futures nonces never repeat, even within one millisecond of the venue clock.
func TestNonceStrictlyIncreasing(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	exg.WsDecoder, exg.WsReplayTo = gob.NewDecoder(bytes.NewReader(nil)), 1700000000000 // frozen clock
	defer func() { exg.WsDecoder = nil }()
	if a, b := exg.nextNonce(), exg.nextNonce(); a != 1700000000000 || b != a+1 {
		t.Fatalf("nonces %d %d", a, b)
	}
}

func TestOrderConflicts(t *testing.T) {
	for _, c := range []struct {
		odType string
		opts   banexg.OrderOpts
		code   int
	}{
		{banexg.OdTypeStopMarket, banexg.OrderOpts{}, errs.CodeParamRequired},
		{banexg.OdTypeTrailingStopMarket, banexg.OrderOpts{}, errs.CodeNotSupport},
		{banexg.OdTypeLimit, banexg.OrderOpts{TimeInForce: banexg.TimeInForceGTD}, errs.CodeNotSupport},
	} {
		if _, _, err := orderModsOf(c.odType, &c.opts); err == nil || err.Code != c.code {
			t.Fatalf("%s %+v: %v", c.odType, c.opts, err)
		}
	}
	mods, atMarket, err := orderModsOf(banexg.OdTypeTakeProfitMarket, &banexg.OrderOpts{TriggerPrice: 5})
	if err != nil || !atMarket || spotOrderType(atMarket, mods) != "take-profit" {
		t.Fatalf("take profit market: %+v %v %v", mods, atMarket, err)
	}
}
