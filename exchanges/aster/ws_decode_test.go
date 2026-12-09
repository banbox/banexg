package aster

import "testing"

// aster reuses Binance's ws handler, which needs the parsed Event/Object/List of a frame.
func TestWsDecodeInherited(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if exg.WsDecode == nil {
		t.Fatal("WsDecode not inherited from binance")
	}
	msg, err := exg.WsDecode(nil, []byte(`{"e":"depthUpdate","s":"BTCUSDT"}`))
	if err != nil || msg.Event != "depthUpdate" || msg.Object["s"] != "BTCUSDT" {
		t.Fatalf("%+v %v", msg, err)
	}
}
