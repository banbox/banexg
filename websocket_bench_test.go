package banexg

import "testing"

var benchFrame = []byte(`{"e":"aggTrade","E":1700000000123,"s":"BTCUSDT","a":123456789,"p":"43210.50","q":"0.012","f":100,"l":105,"T":1700000000120,"m":true}`)

func newBenchClient() *WsClient {
	return &WsClient{Exg: &Exchange{}, OnMessage: func(*WsClient, *WsMsg) {}, JobInfos: map[string]*WsJobInfo{}}
}

func BenchmarkHandleRawMsg(b *testing.B) {
	c := newBenchClient()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		c.HandleRawMsg(benchFrame)
	}
}

// BenchmarkHandleFrame covers the per-frame path of the read loop (dump + dispatch) with dumping disabled.
func BenchmarkHandleFrame(b *testing.B) {
	c := newBenchClient()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		c.handleFrame(nil, benchFrame)
	}
}

// BenchmarkHandleRawMsgMap is the cost of the optional DecodeWsMap hook (the former default).
func BenchmarkHandleRawMsgMap(b *testing.B) {
	c := newBenchClient()
	c.Exg.WsDecode = DecodeWsMap
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		c.HandleRawMsg(benchFrame)
	}
}
