package tqsdk

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"
)

func mustTree(t *testing.T, s string) tree {
	t.Helper()
	var m tree
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMergePatch(t *testing.T) {
	dst := mustTree(t, `{"quotes":{"SHFE.cu2601":{"last_price":1,"bid_price1":2}},"keep":1}`)
	mergePatch(dst, mustTree(t, `{"quotes":{"SHFE.cu2601":{"last_price":3,"bid_price1":null},"SHFE.rb2601":{"last_price":9}}}`))
	want := mustTree(t, `{"quotes":{"SHFE.cu2601":{"last_price":3},"SHFE.rb2601":{"last_price":9}},"keep":1}`)
	if !reflect.DeepEqual(dst, want) {
		t.Fatalf("merge\n got %v\nwant %v", dst, want)
	}
	// an object replaces a scalar and a scalar replaces an object
	mergePatch(dst, mustTree(t, `{"keep":{"a":1},"quotes":5}`))
	if !reflect.DeepEqual(dst, mustTree(t, `{"keep":{"a":1},"quotes":5}`)) {
		t.Fatalf("type change: %v", dst)
	}
	// deleting a missing key and merging into a missing subtree are fine
	mergePatch(dst, mustTree(t, `{"nope":null,"x":{"y":{"z":null}}}`))
	if _, ok := dst["nope"]; ok || at(dst, "x", "y") == nil {
		t.Fatalf("unexpected: %v", dst)
	}
}

// The kline example of the DIFF documentation (funcset/mdhis): bars arrive as incremental patches, old bars are
// dropped by null when the chart scrolls.
func TestKlineIncrements(t *testing.T) {
	st := newStore()
	st.apply([]tree{
		mustTree(t, `{"klines":{"SHFE.cu1601":{"180000000000":{"last_id":3435,"data":{"3384":{"datetime":192837400000000,"open":3432.33,"high":3432.33,"low":3432.33,"close":3432.33,"volume":2,"open_oi":1632,"close_oi":1621},"3385":{"datetime":192837580000000,"open":1,"high":2,"low":1,"close":2,"volume":5}}}}}}`),
		mustTree(t, `{"klines":{"SHFE.cu1601":{"180000000000":{"last_id":3436,"data":{"3385":{"close":7,"volume":6},"3386":{"datetime":192837760000000,"open":7,"high":7,"low":7,"close":7,"volume":1},"3384":null}}}}}`),
	})
	st.read(func(root tree) {
		ser := at(root, "klines", "SHFE.cu1601", "180000000000")
		if numOr(ser, "last_id", 0) != 3436 {
			t.Fatalf("last_id %v", ser["last_id"])
		}
		data := at(ser, "data")
		if _, ok := data["3384"]; ok || len(data) != 2 {
			t.Fatalf("scrolled bar kept: %v", data)
		}
		b := at(data, "3385")
		if num(b, "close") != 7 || num(b, "open") != 1 || num(b, "volume") != 6 { // field level merge
			t.Fatalf("bar %v", b)
		}
		k, ok := klineOf(b)
		if !ok || k.Time != 192837580 || k.Close != 7 {
			t.Fatalf("kline %+v", k)
		}
	})
}

func TestDecodeFrameNonFinite(t *testing.T) {
	raw := []byte(`{"aid":"rtn_data","data":[{"quotes":{"A.b":{"ask_price2":NaN,"x":"NaN","y":-Infinity,"z":Infinity,"ok":1.5,"s":"a\"NaN"}}}]}`)
	f, err := decodeFrame(raw)
	if err != nil {
		t.Fatal(err)
	}
	patches := frameData(f)
	if len(patches) != 1 {
		t.Fatalf("patches %v", patches)
	}
	q := at(patches[0], "quotes", "A.b")
	if _, ok := q["ask_price2"]; !ok || q["ask_price2"] != nil {
		t.Fatalf("NaN should become null: %v", q)
	}
	if !math.IsNaN(num(q, "ask_price2")) || !math.IsNaN(num(q, "x")) || !math.IsNaN(num(q, "y")) || num(q, "ok") != 1.5 {
		t.Fatalf("values %v", q)
	}
	if q["s"] != `a"NaN` {
		t.Fatalf("string content changed: %v", q["s"])
	}
	if frameData(tree{"aid": "peek_message"}) != nil {
		t.Fatal("non data frame")
	}
}

func TestConversions(t *testing.T) {
	q := mustTree(t, `{"datetime":"2026-12-07 10:00:00.500000","last_price":5300,"bid_price1":5299,"bid_volume1":3,"ask_price1":5301,"ask_volume1":4,
		"bid_price2":5298,"bid_volume2":0,"ask_price2":"-","ask_volume2":2,"highest":5310,"lowest":5290,"open":5295,"average":5301.5,"volume":100,"amount":5.3e7,
		"open_interest":900,"pre_settlement":5280,"pre_close":5270,"settlement":"-","upper_limit":5500,"lower_limit":5100}`)
	m := loadedExg(t).mustMarket(t, "SR2701")
	tk := tickerOf(m, q)
	if tk.Last != 5300 || tk.Bid != 5299 || tk.Ask != 5301 || tk.High != 5310 || tk.BaseVolume != 100 || tk.Change != 30 || tk.PreviousClose != 5270 || tk.PrevSettle != 5280 {
		t.Fatalf("ticker %+v", tk)
	}
	if tk.TimeStamp != time.Date(2026, 12, 7, 2, 0, 0, 5e8, time.UTC).UnixMilli() {
		t.Fatalf("time %d", tk.TimeStamp)
	}
	if tk.Info.Map()["open_interest"] != 900.0 || tk.Info.Map()["upper_limit"] != 5500.0 {
		t.Fatalf("info %v", tk.Info)
	}
	bk := bookOf(m.Symbol, q, 0)
	if bk.Bids.Depth != 1 || bk.Asks.Depth != 1 || bk.Bids.Price[0] != 5299 || bk.Asks.Size[0] != 4 {
		t.Fatalf("book bids %+v asks %+v", bk.Bids, bk.Asks)
	}
}
