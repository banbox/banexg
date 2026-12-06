package onchain

import (
	"encoding/hex"
	"testing"
)

// Vectors: EIP-712 spec example "Mail" (signer cow, privkey keccak256("cow")).
func TestEIP712Mail(t *testing.T) {
	td := &TypedData{
		Types: map[string][]Field{
			"EIP712Domain": {{"name", "string"}, {"version", "string"}, {"chainId", "uint256"}, {"verifyingContract", "address"}},
			"Person":       {{"name", "string"}, {"wallet", "address"}},
			"Mail":         {{"from", "Person"}, {"to", "Person"}, {"contents", "string"}},
		},
		PrimaryType: "Mail",
		Domain: map[string]interface{}{"name": "Ether Mail", "version": "1", "chainId": 1,
			"verifyingContract": "0xCcCCccccCCCCcCCCCCCcCcCccCcCCCcCcccccccC"},
		Message: map[string]interface{}{
			"from":     map[string]interface{}{"name": "Cow", "wallet": "0xCD2a3d9F938E13CD947Ec05AbC7FE734Df8DD826"},
			"to":       map[string]interface{}{"name": "Bob", "wallet": "0xbBbBBBBbbBBBbbbBbbBbbbbBBbBbbbbBbBbbBBbB"},
			"contents": "Hello, Bob!",
		},
	}
	h, err := td.Hash()
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(h); got != "be609aee343fb3c4b28e1df9e632fca64fcfaede20f02e86244efddf30957bd2" {
		t.Fatalf("digest mismatch %s", got)
	}
	w, err := NewWallet(hex.EncodeToString(Keccak256([]byte("cow"))))
	if err != nil {
		t.Fatal(err)
	}
	if w.Address() != "0xcd2a3d9f938e13cd947ec05abc7fe734df8dd826" {
		t.Fatalf("address %s", w.Address())
	}
	sig, _ := w.SignTypedData(td)
	want := "0x4355c47d63924e8a72e509b65029052eb6c299d53a04e167c5775fd466751c9d07299936d304c153f6443dfa05f40ff007d72911b6f72307f996231605b915621c"
	if sig.Hex() != want {
		t.Fatalf("sig %s", sig.Hex())
	}
}

func TestEIP712Negative(t *testing.T) {
	mk := func(typ string, val interface{}) error {
		td := &TypedData{
			Types:       map[string][]Field{"EIP712Domain": {}, "M": {{"x", typ}}, "S": {{"a", "string"}}},
			PrimaryType: "M", Domain: map[string]interface{}{},
			Message: map[string]interface{}{"x": val},
		}
		if val == "<missing>" {
			td.Message = map[string]interface{}{}
		}
		_, err := td.Hash()
		return err
	}
	bad := []struct {
		typ string
		val interface{}
	}{
		{"string", "<missing>"}, {"string", 5}, {"string", nil}, {"bool", "true"}, {"bool", "<missing>"},
		{"S", "<missing>"}, {"S", map[string]interface{}{}}, {"S[]", "<missing>"}, {"S[]", []interface{}{map[string]interface{}{}}},
		{"uint8", 256}, {"uint8", -1}, {"int8", 128}, {"uint64", 1.5}, {"uint64", "-1"}, {"uint256", "0x10000000000000000000000000000000000000000000000000000000000000000"},
	}
	for _, c := range bad {
		if err := mk(c.typ, c.val); err == nil {
			t.Errorf("expect error for %s=%v", c.typ, c.val)
		}
	}
	good := []struct {
		typ string
		val interface{}
	}{{"bool", false}, {"uint8", 255}, {"int8", -128}, {"uint64", 3.0}, {"string", ""}}
	for _, c := range good {
		if err := mk(c.typ, c.val); err != nil {
			t.Errorf("%s=%v: %v", c.typ, c.val, err)
		}
	}
}
