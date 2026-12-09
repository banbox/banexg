package lighter

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	curve "github.com/elliottech/poseidon_crypto/curve/ecgfp5"
	g "github.com/elliottech/poseidon_crypto/field/goldilocks"
	p2 "github.com/elliottech/poseidon_crypto/hash/poseidon2_goldilocks"
	schnorr "github.com/elliottech/poseidon_crypto/signature/schnorr"
)

type schnorrVectors struct {
	Key  string `json:"key"`
	Pub  string `json:"pub"`
	Auth string `json:"auth"`
	Txs  []struct {
		Name, Hash, Info string
		Type             uint8
	} `json:"txs"`
}

// infoSig splits tx_info into the 80 byte signature and the remaining fields (the Schnorr signature is
// randomized, so everything but the signature must match the official output byte for byte).
func infoSig(t *testing.T, info string) ([]byte, map[string]any) {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal([]byte(info), &m); err != nil {
		t.Fatal(err)
	}
	sig, err := base64.StdEncoding.DecodeString(m["Sig"].(string))
	if err != nil {
		t.Fatal(err)
	}
	delete(m, "Sig")
	return sig, m
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Vectors in testdata/schnorr_vectors.json come from the official lighter-go v1.0.15 (client.NewTxClient with
// a 40 byte key). Signatures are random, so they are checked with the official verifier in both directions.
func TestSchnorrVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/schnorr_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v schnorrVectors
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	key := mustHex(t, v.Key)
	pub := mustHex(t, v.Pub)
	if got := schnorr.SchnorrPkFromSk(curve.ScalarElementFromLittleEndianBytes(key)).ToLittleEndianBytes(); hex.EncodeToString(got) != v.Pub {
		t.Fatalf("public key = %x, want %s", got, v.Pub)
	}
	ks, err := newKeySigner(v.Key)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range signAll(t, ks) {
		var want *struct {
			Name, Hash, Info string
			Type             uint8
		}
		for i := range v.Txs {
			if v.Txs[i].Name == n.name {
				want = &v.Txs[i]
			}
		}
		if want == nil {
			t.Fatalf("no vector %s", n.name)
		}
		if n.tx.Type != want.Type || n.tx.Hash != want.Hash {
			t.Errorf("%s: type/hash = %d/%s, want %d/%s", n.name, n.tx.Type, n.tx.Hash, want.Type, want.Hash)
		}
		hash := mustHex(t, want.Hash)
		gotSig, gotRest := infoSig(t, n.tx.Info)
		wantSig, wantRest := infoSig(t, want.Info)
		a, _ := json.Marshal(gotRest)
		b, _ := json.Marshal(wantRest)
		if string(a) != string(b) {
			t.Errorf("%s: tx_info differs\n got  %s\n want %s", n.name, a, b)
		}
		if err := schnorr.Validate(pub, hash, wantSig); err != nil {
			t.Errorf("%s: official signature rejected: %v", n.name, err)
		}
		if err := schnorr.Validate(pub, hash, gotSig); err != nil {
			t.Errorf("%s: our signature rejected by the official verifier: %v", n.name, err)
		}
	}
	// auth token: official message and signature layout; the signature signs Poseidon2(message elements)
	got, err := authToken(ks, 1700003600, 1, 4)
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{got, v.Auth} {
		i := strings.LastIndex(tok, ":")
		if tok[:i] != "1700003600:1:4" {
			t.Fatalf("auth message = %s", tok[:i])
		}
		elems, err := g.ArrayFromCanonicalLittleEndianBytes([]byte(tok[:i]))
		if err != nil {
			t.Fatal(err)
		}
		if err := schnorr.Validate(pub, p2.HashToQuinticExtension(elems).ToLittleEndianBytes(), mustHex(t, tok[i+1:])); err != nil {
			t.Errorf("auth token %s rejected: %v", tok, err)
		}
	}
}
