package utils

import (
	"encoding/json"
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestNumStr(t *testing.T) {
	var v struct {
		A, B, C, D Num
		E, F, G, H Str
	}
	raw := `{"A":1.5,"B":"2.5","C":"","D":null,"E":"x","F":12345678901234567,"G":null,"H":"a\"b"}`
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	if v.A != 1.5 || v.B != 2.5 || v.C != 0 || v.D != 0 {
		t.Fatalf("num: %+v", v)
	}
	if v.E != "x" || v.F != "12345678901234567" || v.G != "" || v.H != `a"b` {
		t.Fatalf("str: %+v", v)
	}
}

func TestDecodeHelpers(t *testing.T) {
	type row struct {
		P Num `json:"p"`
	}
	items, infos, err := DecodeList[row](json.RawMessage(`[{"p":"1"},{"p":2}]`))
	if err != nil || len(items) != 2 || items[1].P != 2 || infos[0].Get("p") != "1" {
		t.Fatalf("list: %v %v %v", items, infos, err)
	}
	if _, _, err = DecodeList[row](json.RawMessage(`{}`)); err == nil {
		t.Fatal("want error for non array")
	}
	if _, _, err = DecodeItem[row](json.RawMessage(`[`)); err == nil {
		t.Fatal("want error for bad json")
	}
}

func TestSmallHelpers(t *testing.T) {
	if FmtFloat(0.00001) != "0.00001" || FmtFloat(1e21) != "1000000000000000000000" {
		t.Fatal("FmtFloat")
	}
	if StrToFloat("1.5") != 1.5 || StrToFloat("x") != 0 {
		t.Fatal("StrToFloat")
	}
	if ParseTimeMs("2024-01-01T00:00:00.123Z") != 1704067200123 || ParseTimeMs("") != 0 {
		t.Fatal("ParseTimeMs")
	}
}

func TestEncodeQuery(t *testing.T) {
	got := EncodeQuery(map[string]interface{}{"b": 1, "a": []string{"x y", "z"}, "c": "&"})
	if got != "a=x+y&a=z&b=1&c=%26" {
		t.Fatal(got)
	}
}

func TestClipFieldsRand(t *testing.T) {
	rows := []int{1, 2, 3, 4, 5}
	if got := Clip(rows, true, 2); len(got) != 2 || got[0] != 4 {
		t.Fatalf("latest: %v", got)
	}
	if got := Clip(rows, false, 2); len(got) != 2 || got[1] != 2 {
		t.Fatalf("first: %v", got)
	}
	if len(Clip(rows, true, 0)) != 5 || len(Clip(rows, true, 9)) != 5 {
		t.Fatal("no limit")
	}
	// e/E and t/T differ only in case: Fields keeps them apart
	f, err := DecodeFields([]byte(`{"e":"fill","E":1700000001234,"t":"77","T":"5","x":true,"n":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if f.Str("e") != "fill" || f.Int("E") != 1700000001234 || f.Str("t") != "77" || f.Num("T") != 5 || !f.Bool("x") || f.Str("n") != "" || f.Num("none") != 0 {
		t.Fatalf("fields: %v", f)
	}
	if _, err = DecodeFields([]byte(`[1]`)); err == nil {
		t.Fatal("array must fail")
	}
	if len(RandHex(16)) != 32 || RandHex(8) == RandHex(8) || RoundTo(0.1+0.2, 8) != 0.3 {
		t.Fatal("RandHex/RoundTo")
	}
	if _, _, err = ItemOf[struct{}](nil, nil); err == nil {
		t.Fatal("ItemOf on empty body must fail")
	}
	if _, _, err = ListOf[struct{}](nil, errs.NewMsg(errs.CodeRunTime, "x")); err == nil || err.Code != errs.CodeRunTime {
		t.Fatal("ListOf must pass the request error through")
	}
}
