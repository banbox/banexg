package zerodha

import (
	"encoding/base64"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"time"
)

// sdkPacket loads a packet of the official kiteconnect-mocks repository (base64 of one packet, without frame header).
func sdkPacket(t testing.TB, name string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(testdata(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// frameOf wraps packets in the frame layout of the documentation: int16 count, then int16 length + packet.
func frameOf(pkts ...[]byte) []byte {
	out := binary.BigEndian.AppendUint16(nil, uint16(len(pkts)))
	for _, p := range pkts {
		out = binary.BigEndian.AppendUint16(out, uint16(len(p)))
		out = append(out, p...)
	}
	return out
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func ints(vals ...uint32) []byte {
	var out []byte
	for _, v := range vals {
		out = binary.BigEndian.AppendUint32(out, v)
	}
	return out
}

func TestParseSdkQuotePacket(t *testing.T) {
	ticks, err := parseFrame(frameOf(sdkPacket(t, "ticker_quote.packet")))
	if err != nil || len(ticks) != 1 {
		t.Fatalf("%v %v", ticks, err)
	}
	tk := ticks[0]
	// the expectations are those of the official gokiteconnect test (TestParseTick, "quote packet")
	if tk.Mode != "quote" || tk.Token != 408065 || !tk.Tradable || !near(tk.LastPrice, 1573.15) || tk.LastQty != 1 || tk.BuyQty != 256511 ||
		tk.SellQty != 360503 || tk.Volume != 1175986 || !near(tk.AvgPrice, 1570.33) || !near(tk.Open, 1569.15) || !near(tk.High, 1575) ||
		!near(tk.Low, 1561.05) || !near(tk.Close, 1567.8) {
		t.Fatalf("quote %+v", tk)
	}
	if tk.Bids[0].Price != 0 || tk.Time != 0 {
		t.Fatalf("quote mode carries no depth or time: %+v", tk)
	}
}

func TestParseSdkFullPacket(t *testing.T) {
	ticks, err := parseFrame(frameOf(sdkPacket(t, "ticker_full.packet")))
	if err != nil || len(ticks) != 1 {
		t.Fatalf("%v %v", ticks, err)
	}
	tk := ticks[0]
	if tk.Mode != "full" || tk.Token != 408065 || !near(tk.LastPrice, 1573.7) || tk.LastQty != 7 || tk.BuyQty != 256443 || tk.SellQty != 363009 ||
		tk.Volume != 1192471 || !near(tk.AvgPrice, 1570.37) || !near(tk.Close, 1567.8) || tk.OI != 0 {
		t.Fatalf("full %+v", tk)
	}
	if tk.Time != 1625461887000 || tk.LastTradeTime != 1625461887000 {
		t.Fatalf("times %d %d", tk.Time, tk.LastTradeTime)
	}
	// 2021-07-05T10:41:27+05:30 of the JSON mock
	if want := time.Date(2021, 7, 5, 10, 41, 27, 0, kolkata).UnixMilli(); tk.Time != want {
		t.Fatalf("timestamp %d, want %d", tk.Time, want)
	}
	bids := []level{{1573.4, 5, 1}, {1573, 140, 2}, {1572.95, 2, 1}, {1572.9, 219, 7}, {1572.85, 50, 1}}
	asks := []level{{1573.7, 172, 3}, {1573.75, 44, 3}, {1573.85, 302, 3}, {1573.9, 141, 2}, {1573.95, 724, 5}}
	for i := 0; i < 5; i++ {
		if !near(tk.Bids[i].Price, bids[i].Price) || tk.Bids[i].Qty != bids[i].Qty || tk.Bids[i].Orders != bids[i].Orders {
			t.Errorf("bid %d: %+v, want %+v", i, tk.Bids[i], bids[i])
		}
		if !near(tk.Asks[i].Price, asks[i].Price) || tk.Asks[i].Qty != asks[i].Qty || tk.Asks[i].Orders != asks[i].Orders {
			t.Errorf("ask %d: %+v, want %+v", i, tk.Asks[i], asks[i])
		}
	}
}

func TestParseLtpAndSegments(t *testing.T) {
	cases := []struct {
		name  string
		token uint32
		raw   uint32
		want  float64
	}{
		{"NSE cash paise", 408065<<0&^0xff | 1, 157315, 1573.15},
		{"NFO", 15072002, 2500010, 25000.10},
		{"BSE cash", 128083204, 123450, 1234.5},
		{"NSE currency 7 decimals", 0x00064a03, 830125000, 83.0125}, // segment 3
		{"BSE currency 4 decimals", 0x00064a06, 830125, 83.0125},    // segment 6
		{"NSE commodity 4 decimals", 0x00064a0c, 5123000, 512.3},    // segment 12
		{"index", 256265, 2500055, 25000.55},                        // 256265 & 0xff = 9
		{"negative spread", 15072002, 0xffffff9c, -1.0},             // int32 -100
	}
	for _, c := range cases {
		ticks, err := parseFrame(frameOf(ints(c.token, c.raw)))
		if err != nil || len(ticks) != 1 {
			t.Fatalf("%s: %v %v", c.name, ticks, err)
		}
		if tk := ticks[0]; tk.Mode != "ltp" || tk.Token != c.token || !near(tk.LastPrice, c.want) {
			t.Errorf("%s: %+v, want %v", c.name, tk, c.want)
		}
	}
	if tk, _ := parsePacket(ints(256265, 1)); tk.Tradable {
		t.Error("indices are not tradable")
	}
}

func TestParseIndexPackets(t *testing.T) {
	// token, last, high, low, open, close, change[, timestamp]
	quote := ints(256265, 2500000, 2510000, 2490000, 2495000, 2480000, 20000)
	full := append(append([]byte{}, quote...), ints(1625461887)...)
	ticks, err := parseFrame(frameOf(quote, full))
	if err != nil || len(ticks) != 2 {
		t.Fatalf("%v %v", ticks, err)
	}
	q, f := ticks[0], ticks[1]
	if q.Mode != "quote" || !near(q.LastPrice, 25000) || !near(q.High, 25100) || !near(q.Low, 24900) || !near(q.Open, 24950) || !near(q.Close, 24800) || q.Time != 0 {
		t.Fatalf("index quote %+v", q)
	}
	if f.Mode != "full" || f.Time != 1625461887000 || !near(f.Close, 24800) {
		t.Fatalf("index full %+v", f)
	}
}

func TestFrameEdgeCases(t *testing.T) {
	if ticks, err := parseFrame([]byte{0}); err != nil || len(ticks) != 0 { // heartbeat
		t.Fatalf("heartbeat: %v %v", ticks, err)
	}
	if ticks, err := parseFrame(nil); err != nil || len(ticks) != 0 {
		t.Fatalf("empty: %v %v", ticks, err)
	}
	ltp := ints(408065, 157315)
	two := frameOf(ltp, ltp)
	if ticks, err := parseFrame(two); err != nil || len(ticks) != 2 {
		t.Fatalf("two packets: %v %v", ticks, err)
	}
	// a truncated frame yields the complete packets and an error instead of a panic
	ticks, err := parseFrame(two[:len(two)-3])
	if err == nil || len(ticks) != 1 {
		t.Fatalf("truncated: %v %v", ticks, err)
	}
	if _, err = parseFrame([]byte{0, 2, 0}); err == nil {
		t.Fatal("a missing length must fail")
	}
	// an unknown packet length is reported, the other packets still decode
	odd := frameOf(ints(1, 2, 3), ltp)
	ticks, err = parseFrame(odd)
	if err == nil || len(ticks) != 1 || ticks[0].Token != 408065 {
		t.Fatalf("odd length: %v %v", ticks, err)
	}
	if _, err = parsePacket([]byte{1, 2}); err == nil {
		t.Fatal("a packet without token must fail")
	}
}

func FuzzParseFrame(f *testing.F) {
	f.Add(frameOf(ints(408065, 157315)))
	f.Add([]byte{0})
	f.Fuzz(func(t *testing.T, raw []byte) { _, _ = parseFrame(raw) })
}
