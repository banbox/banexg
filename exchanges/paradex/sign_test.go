package paradex

import (
	"encoding/json"
	"math/big"
	"os"
	"testing"
)

type signVectors struct {
	Auth struct {
		Chain, Addr, Priv, Hash, Sig string
		Ts, Exp                      int64
	} `json:"auth"`
	Orders []struct {
		Market, Type, Side, Size, Price, Hash, Sig, ID string
		Ts                                             int64
		ChainSize                                      string `json:"chain_size"`
		ChainPrice                                     string `json:"chain_price"`
	} `json:"orders"`
}

func loadVectors(t *testing.T) *signVectors {
	t.Helper()
	data, err := os.ReadFile("testdata/sign_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v signVectors
	if err = json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

// chainText turns the hex felt of the vectors into the text the API serves as starknet_chain_id.
func chainText(t *testing.T, hex string) string {
	return string(bigHex(t, hex).Bytes())
}

func bigHex(t *testing.T, s string) *big.Int {
	t.Helper()
	n, ok := new(big.Int).SetString(s, 0)
	if !ok {
		t.Fatalf("bad number %q", s)
	}
	return n
}

// The vectors were produced by paradex-py 0.11.1 (see testdata/sign_vectors.json).
func TestAuthVector(t *testing.T) {
	v := loadVectors(t).Auth
	td := authTypedData(chainText(t, v.Chain), v.Ts, v.Exp)
	addr, priv := bigHex(t, v.Addr), bigHex(t, v.Priv)
	h, herr := td.MessageHash(addr)
	if herr != nil || h.Cmp(bigHex(t, v.Hash)) != 0 {
		t.Fatalf("hash %v %v want %s", h, herr, v.Hash)
	}
	sig, serr := signTyped(td, addr, priv)
	if serr != nil || sig != v.Sig {
		t.Fatalf("sig %s %v want %s", sig, serr, v.Sig)
	}
}

func TestOrderVectors(t *testing.T) {
	vs := loadVectors(t)
	addr, priv := bigHex(t, vs.Auth.Addr), bigHex(t, vs.Auth.Priv)
	for _, v := range vs.Orders {
		price := v.Price
		if v.Type == "MARKET" {
			price = ""
		}
		o := &orderSign{Market: v.Market, Side: v.Side, Type: v.Type, Size: v.Size, Price: price, Timestamp: v.Ts, ModifyID: v.ID}
		if cs, _ := chainValue(v.Size); cs != v.ChainSize {
			t.Fatalf("%s size %s want %s", v.Market, cs, v.ChainSize)
		}
		td, err := orderTypedData(chainText(t, vs.Auth.Chain), o)
		if err != nil {
			t.Fatal(err)
		}
		h, herr := td.MessageHash(addr)
		if herr != nil || h.Cmp(bigHex(t, v.Hash)) != 0 {
			t.Fatalf("%s %s hash %v %v want %s", v.Market, v.Type, h, herr, v.Hash)
		}
		sig, serr := signTyped(td, addr, priv)
		if serr != nil || sig != v.Sig {
			t.Fatalf("%s %s sig %s %v want %s", v.Market, v.Type, sig, serr, v.Sig)
		}
	}
}

func TestChainValue(t *testing.T) {
	for in, want := range map[string]string{"0.5": "50000000", "98.12345678": "9812345678", "0": "0", "12": "1200000000"} {
		if got, err := chainValue(in); err != nil || got != want {
			t.Errorf("%s: %s %v want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{"0.123456789", "-1", "abc"} {
		if _, err := chainValue(bad); err == nil {
			t.Errorf("%s should fail", bad)
		}
	}
}
