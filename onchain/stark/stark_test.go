package stark

import (
	"encoding/json"
	"math/big"
	"os"
	"testing"
)

// testdata/vectors.json was generated with the official paradex-py 0.11.1 (starknet_crypto_py,
// starknet-py 0.30.0) using throwaway test keys; see the readme of the paradex package.
type vectors struct {
	Prefix       string            `json:"prefix"`
	Shortstrings map[string]string `json:"shortstrings"`
	Selectors    map[string]string `json:"selectors"`
	Pedersen     [][]string        `json:"pedersen"`
	HashOnElems  []json.RawMessage `json:"hash_on_elements"`
	Pubkeys      [][]string        `json:"pubkeys"`
	Address      []string          `json:"address"`
	Signatures   []sigVec          `json:"signatures"`
	StarknetPy   []sigVec          `json:"starknet_py_sigs"`
}

type sigVec struct {
	Priv string `json:"priv"`
	Hash string `json:"hash"`
	Seed *int64 `json:"seed"`
	R    string `json:"r"`
	S    string `json:"s"`
}

func hx(t *testing.T, s string) *big.Int {
	t.Helper()
	n, ok := new(big.Int).SetString(s[2:], 16)
	if !ok {
		t.Fatalf("bad hex %s", s)
	}
	return n
}

func load(t *testing.T) *vectors {
	t.Helper()
	b, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func TestPrimitives(t *testing.T) {
	v := load(t)
	if addrPrefix.Cmp(hx(t, v.Prefix)) != 0 {
		t.Fatal("contract address prefix")
	}
	for s, want := range v.Shortstrings {
		if ShortString(s).Cmp(hx(t, want)) != 0 {
			t.Errorf("shortstring %q", s)
		}
	}
	for s, want := range v.Selectors {
		if Selector(s).Cmp(hx(t, want)) != 0 {
			t.Errorf("selector %q", s)
		}
	}
	for _, p := range v.Pedersen {
		if got := Pedersen(hx(t, p[0]), hx(t, p[1])); got.Cmp(hx(t, p[2])) != 0 {
			t.Errorf("pedersen(%s,%s)=%x want %s", p[0], p[1], got, p[2])
		}
	}
	for _, raw := range v.HashOnElems {
		var item []json.RawMessage
		_ = json.Unmarshal(raw, &item)
		var in []string
		var want string
		_ = json.Unmarshal(item[0], &in)
		_ = json.Unmarshal(item[1], &want)
		elems := make([]*big.Int, len(in))
		for i, s := range in {
			elems[i] = hx(t, s)
		}
		if HashOnElements(elems...).Cmp(hx(t, want)) != 0 {
			t.Errorf("hash on elements %v", in)
		}
	}
	for _, p := range v.Pubkeys {
		got, err := PublicKey(hx(t, p[0]))
		if err != nil || got.Cmp(hx(t, p[1])) != 0 {
			t.Errorf("pubkey of %s: %v %v", p[0], got, err)
		}
	}
	cd := []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)}
	if got := ComputeAddress(big.NewInt(0x123abc), big.NewInt(0x77), big.NewInt(0), cd); got.Cmp(hx(t, v.Address[0])) != 0 {
		t.Errorf("address %x", got)
	}
	if got := ComputeAddress(big.NewInt(0x123abc), big.NewInt(0x77), big.NewInt(0x99), cd); got.Cmp(hx(t, v.Address[1])) != 0 {
		t.Errorf("address with deployer %x", got)
	}
}

func TestSignByteExact(t *testing.T) {
	v := load(t)
	all := append(append([]sigVec{}, v.Signatures...), v.StarknetPy...)
	if len(all) == 0 {
		t.Fatal("no vectors")
	}
	for _, sv := range all {
		var seed *big.Int
		if sv.Seed != nil {
			seed = big.NewInt(*sv.Seed)
		}
		priv, h := hx(t, sv.Priv), hx(t, sv.Hash)
		r, s, err := Sign(h, priv, seed)
		if err != nil {
			t.Fatal(err)
		}
		if r.Cmp(hx(t, sv.R)) != 0 || s.Cmp(hx(t, sv.S)) != 0 {
			t.Errorf("sign(%s,%s): got r=%x s=%x want %s %s", sv.Priv, sv.Hash, r, s, sv.R, sv.S)
		}
		pub, _ := PublicKey(priv)
		if !Verify(h, r, s, pub) {
			t.Errorf("verify failed for %s", sv.Hash)
		}
		if Verify(new(big.Int).Add(h, big.NewInt(1)), r, s, pub) {
			t.Errorf("verify accepted a wrong hash")
		}
	}
}
