package bingx

import "testing"

func TestWsPong(t *testing.T) {
	if reply, ok := wsPong([]byte("Ping")); !ok || string(reply.([]byte)) != "Pong" {
		t.Fatalf("swap heartbeat: %v %v", reply, ok)
	}
	reply, ok := wsPong([]byte(`{"ping":"2a7e","time":"2024-01-02T03:04:05.000Z"}`))
	if m, _ := reply.(map[string]string); !ok || m["pong"] != "2a7e" || m["time"] != "2024-01-02T03:04:05.000Z" {
		t.Fatalf("spot heartbeat: %v %v", reply, ok)
	}
	for _, push := range []string{`{"code":0,"dataType":"BTC-USDT@trade"}`, `{"ping":""}`, "pong", ""} {
		if _, ok := wsPong([]byte(push)); ok {
			t.Fatalf("%q is no heartbeat", push)
		}
	}
}
