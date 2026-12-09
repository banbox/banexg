package lighter

import (
	"strings"
	"testing"
)

const vecKey = "0x11223344556677889900aabbccddeeff00112233445566778899aabbccddeeff"

func vecCommon() txCommon {
	return txCommon{AccountIndex: 1, ApiKeyIndex: 4, ExpiredAt: 1700000600000, Nonce: 42, chainID: 300}
}

type namedTx struct {
	name string
	tx   *signedTx
}

// signAll signs the transaction set of the vector files (same parameters as the official generators).
func signAll(t *testing.T, ks keySigner) []namedTx {
	t.Helper()
	c := vecCommon()
	var out []namedTx
	add := func(name string, tx *signedTx, err error) {
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out = append(out, namedTx{name, tx})
	}
	tx, err := signCreateOrder(ks, c, &createOrderReq{MarketIndex: 0, ClientOrderIndex: 123456789, BaseAmount: 500, Price: 310000, TimeInForce: tifGTT, OrderExpiry: 1702419200000})
	add("create", tx, err)
	tx, err = signCreateOrder(ks, c, &createOrderReq{MarketIndex: 1, ClientOrderIndex: 7, BaseAmount: 10, Price: 4000000, IsAsk: 1, Type: orderTypeMarket, ReduceOnly: 1})
	add("create_market_reduce", tx, err)
	tx, err = signCancelOrder(ks, c, 0, 281474976710656)
	add("cancel", tx, err)
	tx, err = signModifyOrder(ks, c, 0, 123456789, 600, 311000, 0)
	add("modify", tx, err)
	tx, err = signCancelAll(ks, c, 0, 0)
	add("cancelall", tx, err)
	tx, err = signUpdateLeverage(ks, c, 0, 500, 0)
	add("leverage", tx, err)
	return out
}

// The expected tx_info/hash values come from the official lighter-go (see loadVectors); ECDSA signatures
// are deterministic (RFC 6979), so they must match byte for byte.
func TestSignVectors(t *testing.T) {
	v := loadVectors(t)
	ks, err := newKeySigner(vecKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range signAll(t, ks) {
		got := n.tx
		found := false
		for _, w := range v.Txs {
			if w.Name != n.name {
				continue
			}
			found = true
			if got.Type != w.Type || got.Hash != w.Hash || got.Info != w.Info {
				t.Errorf("%s mismatch\n got  type=%d hash=%s\n %s\n want type=%d hash=%s\n %s", n.name, got.Type, got.Hash, got.Info, w.Type, w.Hash, w.Info)
			}
		}
		if !found {
			t.Fatalf("no vector %s", n.name)
		}
	}
}

func TestAuthToken(t *testing.T) {
	ks, _ := newKeySigner(vecKey)
	got, err := authToken(ks, 1700003600, 1, 4)
	if err != nil {
		t.Fatal(err)
	}
	if want := loadVectors(t).Auth; got != want {
		t.Errorf("auth token = %s, want %s", got, want)
	}
}

func TestKeySignerRejects(t *testing.T) {
	for _, k := range []string{"zz", "0x1234", strings.Repeat("11", 33)} {
		if _, err := newKeySigner(k); err == nil {
			t.Errorf("key %q accepted", k)
		}
	}
	// 40-byte Schnorr keys are accepted and produce a signature
	ks, err := newKeySigner(strings.Repeat("11", 40))
	if err != nil {
		t.Fatal(err)
	}
	if tok, err := authToken(ks, 1700003600, 1, 4); err != nil || tok == "" {
		t.Fatalf("schnorr auth token: %q %v", tok, err)
	}
}
