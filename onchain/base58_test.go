package onchain

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestBase58(t *testing.T) {
	cases := map[string]string{"": "", "00": "1", "0000": "11", "61": "2g", "626262": "a3gV", "00000001": "1112", "ff": "5Q"}
	for h, want := range cases {
		raw, _ := hex.DecodeString(h)
		if got := Base58Encode(raw); got != want {
			t.Errorf("encode %s = %q want %q", h, got, want)
		}
		back, err := Base58Decode(want)
		if err != nil || !bytes.Equal(back, raw) {
			t.Errorf("decode %q = %x %v", want, back, err)
		}
	}
	for _, bad := range []string{"0", "O", "I", "l", "ab+c", "a b"} {
		if _, err := Base58Decode(bad); err == nil {
			t.Errorf("decode %q must fail", bad)
		}
	}
	rnd := make([]byte, 64)
	for i := range rnd {
		rnd[i] = byte(i * 7)
	}
	rnd[0], rnd[1] = 0, 0
	if back, err := Base58Decode(Base58Encode(rnd)); err != nil || !bytes.Equal(back, rnd) {
		t.Fatalf("round trip %x %v", back, err)
	}
}
