package stark

import (
	"encoding/json"
	"math/big"
	"os"
	"testing"
)

// testdata/poseidon_vectors.json was generated with ccxt 4.x static_dependencies/starknet/hash/poseidon.py
// (a port of scure-starknet); the empty-list and [1] values equal the well known starknet-crypto test values.
func TestPoseidonMany(t *testing.T) {
	raw, err := os.ReadFile("testdata/poseidon_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vecs []struct {
		In  []string `json:"in"`
		Out string   `json:"out"`
	}
	if err = json.Unmarshal(raw, &vecs); err != nil {
		t.Fatal(err)
	}
	if len(vecs) < 6 {
		t.Fatalf("too few vectors: %d", len(vecs))
	}
	for _, v := range vecs {
		in := make([]*big.Int, len(v.In))
		for i, s := range v.In {
			in[i], _ = new(big.Int).SetString(s[2:], 16)
		}
		want, _ := new(big.Int).SetString(v.Out[2:], 16)
		if got := PoseidonMany(in...); got.Cmp(want) != 0 {
			t.Errorf("PoseidonMany(%v) = %x, want %x", v.In, got, want)
		}
	}
}
