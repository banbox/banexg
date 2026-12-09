package dydx

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Regression tests from real dYdX testnet responses (addresses replaced, see testdata/broadcast_*.json).

// A subaccount that never received a deposit is a 404 of the Indexer: it is an empty account, not an error.
func TestFreshSubaccountIsEmpty(t *testing.T) {
	f := newFakeNode(t)
	exg := newTestExg(t, f, nil)
	path := "addresses/" + loadVectors(t).Address + "/subaccountNumber/0"
	f.bodies[path], f.statuses[path] = fixture(t, "subaccount_missing.json"), 404
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatalf("fresh account balance: %v", err)
	}
	if a := bal.Assets[usdc]; a == nil || a.Total != 0 || a.Free != 0 {
		t.Fatalf("balance %+v", a)
	}
	if _, err = exg.FetchAccountAccess(nil); err != nil {
		t.Fatalf("access: %v", err)
	}
}

// CheckTx rejections as the testnet node sent them.
func TestBroadcastRejections(t *testing.T) {
	f := newFakeNode(t)
	exg := newTestExg(t, f, nil)
	f.txReply = func(n int) string { return fixture(t, "broadcast_equity_tier.json") }
	_, err := exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.01, 40000, nil)
	if err == nil || err.Code != errs.CodeInsufficientMargin {
		t.Fatalf("equity tier limit must be InsufficientMargin: %v", err)
	}
	f.txReply = func(n int) string { return fixture(t, "broadcast_cancel_missing.json") }
	_, err = exg.CancelOrder("", "BTC/USDC:USDC", map[string]interface{}{banexg.ParamClientOrderId: "777"})
	if err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("missing stateful order must be OrderNotFound: %v", err)
	}
}
