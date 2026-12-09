package utils

import (
	"encoding/json"
	"reflect"
	"sync"
	"testing"
)

func TestInfoLazyAndCached(t *testing.T) {
	raw := []byte(`{"a":1,"b":"x","c":{"d":[1,2]}}`)
	in := NewInfo(raw)
	if in.m.Load() != nil {
		t.Fatal("must not parse on construction")
	}
	m := in.Map()
	if m["a"] != float64(1) || in.Get("b") != "x" {
		t.Fatalf("map: %v", m)
	}
	m["z"] = 1
	if in.Map()["z"] != 1 {
		t.Fatal("Map must return the cached map")
	}
	if &in.Raw()[0] != &raw[0] {
		t.Fatal("Raw must reference the original bytes")
	}
	var out struct {
		A int `json:"a"`
	}
	if err := in.Decode(&out); err != nil || out.A != 1 {
		t.Fatalf("decode: %v %v", out, err)
	}
}

func TestInfoNilSafe(t *testing.T) {
	var in *Info
	if in.Map() != nil || in.Get("a") != nil || in.Raw() != nil {
		t.Fatal("nil info must read empty")
	}
	var out map[string]int
	if err := in.Decode(&out); err != nil || out != nil {
		t.Fatal("nil decode")
	}
	if NewInfo(nil) != nil || InfoOf(nil) != nil || InfoOf(map[string]interface{}(nil)) != nil {
		t.Fatal("empty constructors must give nil")
	}
	if b, _ := in.MarshalJSON(); string(b) != "null" {
		t.Fatalf("nil marshal: %s", b)
	}
}

func TestInfoJSONRoundTrip(t *testing.T) {
	type wrap struct {
		ID   string `json:"id"`
		Info *Info  `json:"info"`
	}
	src := `{"id":"x","info":{"k":[1,2,{"n":null}],"s":"v"}}`
	var w wrap
	if err := json.Unmarshal([]byte(src), &w); err != nil {
		t.Fatal(err)
	}
	if w.Info.Get("s") != "v" {
		t.Fatalf("info: %v", w.Info.Map())
	}
	out, err := json.Marshal(w)
	if err != nil || string(out) != src {
		t.Fatalf("round trip: %s %v", out, err)
	}
	var none wrap
	if err = json.Unmarshal([]byte(`{"id":"y","info":null}`), &none); err != nil || none.Info != nil {
		t.Fatalf("null info: %v %v", none.Info, err)
	}
}

func TestInfoOfGoValue(t *testing.T) {
	m := map[string]interface{}{"a": 1}
	if in := InfoOf(m); in.Get("a") != 1 || string(in.Raw()) != `{"a":1}` {
		t.Fatalf("map: %v %s", in.Map(), in.Raw())
	}
	type pb struct {
		Px float64 `json:"px"`
		N  int     `json:"n"`
	}
	in := InfoOf(&pb{Px: 1.5, N: 2})
	if in.m.Load() != nil {
		t.Fatal("must not convert on construction")
	}
	if want := (map[string]interface{}{"px": 1.5, "n": float64(2)}); !reflect.DeepEqual(in.Map(), want) {
		t.Fatalf("converted: %v", in.Map())
	}
}

func TestInfoConcurrent(t *testing.T) {
	in := NewInfo([]byte(`{"a":1,"b":{"c":2}}`))
	var wg sync.WaitGroup
	maps := make([]map[string]interface{}, 16)
	for i := range maps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			maps[i] = in.Map()
		}()
	}
	wg.Wait()
	for _, m := range maps {
		if reflect.ValueOf(m).Pointer() != reflect.ValueOf(maps[0]).Pointer() {
			t.Fatal("all readers must see the same cached map")
		}
	}
}

func TestDecodeListKeepsRaw(t *testing.T) {
	type row struct {
		P Num `json:"p"`
	}
	items, infos, err := DecodeList[row](json.RawMessage(`[{"p":"1","q":2}]`))
	if err != nil || len(items) != 1 || infos[0].Get("q") != float64(2) {
		t.Fatalf("%v %v %v", items, infos, err)
	}
}
