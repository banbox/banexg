package lighter

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

type vectors struct {
	Auth     string `json:"auth"`
	Pub      string `json:"pub"`
	Poseidon []struct {
		In  []uint64 `json:"in"`
		Out string   `json:"out"`
	} `json:"poseidon"`
	Txs []struct {
		Name string `json:"name"`
		Type uint8  `json:"type"`
		Info string `json:"info"`
		Hash string `json:"hash"`
	} `json:"txs"`
}

// loadVectors reads testdata/sign_vectors.json, generated with the official lighter-go v1.0.14
// (ECDSA key 0x11223344...eeff, chain 300, account 1, api key 4, nonce 42, expiredAt 1700000600000).
func loadVectors(t *testing.T) *vectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/sign_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func TestPoseidonVectors(t *testing.T) {
	for _, c := range loadVectors(t).Poseidon {
		if got := hex.EncodeToString(hashToFp5(c.In)); got != c.Out {
			t.Errorf("hash(%v) = %s, want %s", c.In, got, c.Out)
		}
	}
}
