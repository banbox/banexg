package utils

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

type benchRow struct {
	Symbol string `json:"symbol"`
	Last   Num    `json:"last"`
	Bid    Num    `json:"bid"`
	Ask    Num    `json:"ask"`
	High   Num    `json:"high"`
	Low    Num    `json:"low"`
	Vol    Num    `json:"vol"`
	Ts     int64  `json:"ts"`
	Id     Str    `json:"id"`
}

func benchRaw(n int) json.RawMessage {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"symbol":"BTC-%d","last":"%d.5","bid":"1.1","ask":"1.2","high":"9","low":"1","vol":"1234.5","ts":1700000000000,"id":"%d","extra":{"a":1,"b":[1,2,3]},"flag":true}`, i, i, i)
	}
	return json.RawMessage("[" + strings.Join(rows, ",") + "]")
}

func BenchmarkDecodeList(b *testing.B) {
	raw := benchRaw(200)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, err := DecodeList[benchRow](raw); err != nil {
			b.Fatal(err)
		}
	}
}
