package dydx

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// The vectors in testdata/tx_vectors.json were produced by the official dydx v4-client-py-v2 (KeyPair, Wallet,
// Builder) with the official v4_proto classes for a one-off test key; see testdata/README of readme.md.

type vecInput struct {
	ClientID, Flags, ClobPairID, Subaccount uint32
	Side                                    string
	Quantums, Subticks                      uint64
	GoodTilBlock, GoodTilBlockTime          uint32
	TIF                                     uint32 `json:"tif"`
	ReduceOnly                              bool
	ClientMetadata                          uint32
}

type vecCase struct {
	Input   json.RawMessage `json:"input"`
	MsgAny  string          `json:"msg_any"`
	Body    string          `json:"body"`
	AuthInf string          `json:"auth_info"`
	SignDoc string          `json:"sign_doc"`
	Sig     string          `json:"signature"`
	TxRaw   string          `json:"tx_raw"`
}

type vectors struct {
	ChainID       string `json:"chainId"`
	AccountNumber uint64 `json:"accountNumber"`
	Sequence      uint64 `json:"sequence"`
	PrivateKey    string `json:"privateKey"`
	PublicKey     string `json:"publicKey"`
	Address       string `json:"address"`
	Mnemonics     []struct {
		Mnemonic   string `json:"mnemonic"`
		PrivateKey string `json:"privateKey"`
		PublicKey  string `json:"publicKey"`
		Address    string `json:"address"`
	} `json:"mnemonics"`
	Cases map[string]*vecCase `json:"cases"`
}

func loadVectors(t *testing.T) *vectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/tx_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func TestKeyDerivationMatchesOfficial(t *testing.T) {
	v := loadVectors(t)
	k, err := parseKey(v.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(k.pub) != v.PublicKey || k.address != v.Address {
		t.Fatalf("hex key: got %x %s want %s %s", k.pub, k.address, v.PublicKey, v.Address)
	}
	if len(v.Mnemonics) < 2 {
		t.Fatal("mnemonic vectors missing")
	}
	for _, m := range v.Mnemonics {
		mk, err := parseKey(m.Mnemonic)
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(mk.priv.Serialize()) != m.PrivateKey || hex.EncodeToString(mk.pub) != m.PublicKey || mk.address != m.Address {
			t.Fatalf("mnemonic %q: got %x %x %s want %s %s %s", m.Mnemonic, mk.priv.Serialize(), mk.pub, mk.address, m.PrivateKey, m.PublicKey, m.Address)
		}
	}
}

// The public key of a real on-chain account (node REST account_info of dydx17udq...) must give its address.
func TestAddressOfChainPubKey(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString("AprCOTi/DEL08rTHp6W8jzeWH25mTfbi3hTuJXTKRuBe")
	if err != nil {
		t.Fatal(err)
	}
	if got := addressOf(raw); got != "dydx17udqjp3nveac2qwytd4u3q4j7kv9hnm8y0n7yh" {
		t.Fatalf("address %s", got)
	}
}

func TestBech32RoundTrip(t *testing.T) {
	if !validAddress("dydx1ewmv35ecx9d9tlzhd6aztnrdkpz6zh9aly6d84") {
		t.Fatal("valid address rejected")
	}
	for _, bad := range []string{"dydx1ewmv35ecx9d9tlzhd6aztnrdkpz6zh9aly6d85", "cosmos1ewmv35ecx9d9tlzhd6aztnrdkpz6zh9aly6d84", "", "dydx1"} {
		if validAddress(bad) {
			t.Fatalf("invalid address accepted: %q", bad)
		}
	}
}

func TestTxBytesMatchOfficialClient(t *testing.T) {
	v := loadVectors(t)
	k, err := parseKey(v.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	p := &txParams{ChainID: v.ChainID, AccountNumber: v.AccountNumber, Sequence: v.Sequence}
	for name, c := range v.Cases {
		var in vecInput
		if err := json.Unmarshal(c.Input, &in); err != nil {
			t.Fatal(err)
		}
		id := orderID{Owner: k.address, Subaccount: in.Subaccount, ClientID: in.ClientID, Flags: in.Flags, ClobPairID: in.ClobPairID}
		var msg []byte
		if in.Side == "" {
			msg = (&cancelOrder{ID: id, GoodTilBlock: in.GoodTilBlock, GoodTilTime: in.GoodTilBlockTime}).msg()
		} else {
			side := uint32(sideBuy)
			if in.Side == "sell" {
				side = sideSell
			}
			msg = (&placeOrder{ID: id, Side: side, Quantums: in.Quantums, Subticks: in.Subticks, GoodTilBlock: in.GoodTilBlock,
				GoodTilTime: in.GoodTilBlockTime, TimeInForce: in.TIF, ReduceOnly: in.ReduceOnly, ClientMetadata: in.ClientMetadata}).msg()
		}
		if got := hex.EncodeToString(msg); got != c.MsgAny {
			t.Fatalf("%s msg_any:\n got %s\nwant %s", name, got, c.MsgAny)
		}
		tx := buildTx(k, p, msg)
		if got := hex.EncodeToString(tx); got != c.TxRaw {
			t.Fatalf("%s tx_raw:\n got %s\nwant %s", name, got, c.TxRaw)
		}
	}
	if len(v.Cases) < 5 {
		t.Fatalf("expected 5 vector cases, got %d", len(v.Cases))
	}
}
