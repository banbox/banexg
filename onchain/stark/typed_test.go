package stark

import (
	"encoding/json"
	"math/big"
	"os"
	"testing"
)

func TestTypedDataAuth(t *testing.T) {
	b, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Auth struct {
			Chain, Addr, Priv, Hash, Sig string
			Ts, Exp                      int64
		} `json:"auth"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	domain := []Field{{"name", "felt"}, {"chainId", "felt"}, {"version", "felt"}}
	td := &TypedData{
		Types: map[string][]Field{
			"StarkNetDomain": domain,
			"Request":        {{"method", "felt"}, {"path", "felt"}, {"body", "felt"}, {"timestamp", "felt"}, {"expiration", "felt"}},
		},
		PrimaryType: "Request",
		Domain:      map[string]interface{}{"name": "Paradex", "chainId": v.Auth.Chain, "version": "1"},
		Message: map[string]interface{}{"method": "POST", "path": "/v1/auth", "body": "",
			"timestamp": v.Auth.Ts, "expiration": v.Auth.Exp},
	}
	addr := hx(t, v.Auth.Addr)
	h, err := td.MessageHash(addr)
	if err != nil || h.Cmp(hx(t, v.Auth.Hash)) != 0 {
		t.Fatalf("message hash %x %v want %s", h, err, v.Auth.Hash)
	}
	r, s, err := SignTypedData(td, addr, hx(t, v.Auth.Priv), big.NewInt(32))
	if err != nil {
		t.Fatal(err)
	}
	want := `["` + r.String() + `","` + s.String() + `"]`
	if want != v.Auth.Sig {
		t.Fatalf("signature %s want %s", want, v.Auth.Sig)
	}
}

func BenchmarkPedersen(b *testing.B) {
	x, y := big.NewInt(1<<62), new(big.Int).Lsh(big.NewInt(3), 200)
	for i := 0; i < b.N; i++ {
		Pedersen(x, y)
	}
}
