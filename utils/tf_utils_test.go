package utils

import (
	"fmt"
	"strconv"
	"testing"
	"unsafe"
)

func TestAlignTfSecsOffset(t *testing.T) {
	cases := [][3]int64{
		{604800, 1740988222, 1740960000}, // 2025-03-03 -> 2025-03-03
		{604800, 1741074622, 1740960000}, // 2025-03-04
		{604800, 1741161022, 1740960000}, // 2025-03-05
		{604800, 1741247422, 1740960000}, // 2025-03-06
		{604800, 1741333822, 1740960000}, // 2025-03-07
		{604800, 1741420222, 1740960000}, // 2025-03-08
		{604800, 1741506379, 1740960000}, // 2025-03-09 -> 2025-03-03
		{259200, 1623715200, 1623715200},
		{259200, 1623801600, 1623715200}, // 2021-06-16 -> 2021-06-15
		{259200, 1623888000, 1623715200},
		{259200, 1623974400, 1623974400}, // 2021-06-18 -> 2021-06-15
		{86400, 1741506379, 1741478400},  // 2025-03-09
	}
	for _, v := range cases {
		tfSecs := int(v[0])
		_, offset := GetTfAlignOrigin(tfSecs)
		out := AlignTfSecsOffset(v[1], tfSecs, offset)
		if out != v[2] {
			t.Errorf("fail, input: %v, cur: %v, expect: %v", v[1], out, v[2])
		}
	}
	// 2025-03-06T14:00:00.000Z ->  2025-03-07T00:00:00.000Z
	out := AlignTfSecs(1741269600+50400, 86400)
	fmt.Println(out)
}

// A web server passes strings that alias its request buffer; the cache must not keep them.
func TestTFToSecsCacheDoesNotAliasCallerMemory(t *testing.T) {
	buf := []byte("9w")
	if got := TFToSecs(unsafe.String(&buf[0], len(buf))); got != 9*SecsWeek {
		t.Fatalf("9w = %d", got)
	}
	copy(buf, "9m") // the buffer is reused by the next request
	// growing the map re-hashes the stored keys by their current bytes
	for i := 1; i <= 500; i++ {
		TFToSecs(strconv.Itoa(i) + "s")
	}
	if got := TFToSecs("9m"); got != 9*SecsMin {
		t.Fatalf("9m = %d after the buffer of an earlier call was reused", got)
	}
}
