package dydx

import "testing"

// The indexer's books carry no venue time: they must be marked as stamped on the local clock, or callers that
// correct venue timestamps by the measured clock offset judge them stale.
func TestPublishedBookIsLocallyStamped(t *testing.T) {
	st := &bookState{}
	st.reset("BTC/USDC:USDC", 1)
	if !st.publish("BTC/USDC:USDC", 5, 1).LocalStamp {
		t.Fatal("websocket book is not marked as locally stamped")
	}
}
