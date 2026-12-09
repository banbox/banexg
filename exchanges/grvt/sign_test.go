package grvt

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/banbox/banexg/onchain"
)

// Vectors come from the official grvt-pysdk test tests/pysdk/test_grvt_raw_signing_intermediate_steps.py
// (test key published in that test, chain id 326 = testnet).
const (
	vecKey     = "c0663ca94684aead40c41a1cb3a94b68a24296e87245be3a186e882a29a15ee0"
	vecAddr    = "0xee2060eecac18bec7f8f670d751801294911e445"
	vecSub     = "8289849667772468"
	vecNonce   = 828700936
	vecExpiry  = 1730800479321350000
	vecBuilder = "0xAbC1230001230001230001230001230001230001"
)

func vecInput(size, price string) *OrderSignInput {
	return &OrderSignInput{
		SubAccountID: vecSub, TimeInForce: "GOOD_TILL_TIME",
		Legs:   []OrderLeg{{Instrument: "BTC_USDT_Perp", Size: size, LimitPrice: price, IsBuyingAsset: false}},
		Hashes: map[string]string{"BTC_USDT_Perp": "0x030501"}, Decimals: map[string]int{"BTC_USDT_Perp": 9},
		Nonce: vecNonce, Expiration: vecExpiry,
	}
}

func TestSignOrderVectors(t *testing.T) {
	if w := wlt(t); w.Address() != vecAddr {
		t.Fatalf("address %s", w.Address())
	}
	sig1 := "205049c0db6e38fd88e4e46be81db7bc354520d52ec6268d210fa35b86c4f20a5c523d0ff8e6f12542fdcf34a6e6e2c547986b7c8fa53f86a5e656d9ab44b2fd1c"
	sig2 := "4279dbd734584fb07b016bce7d9f029e7f7f80e378dc65cddc06aa6b0c9e064a33835221a0fbcb700de3068169b45572a27756bff479f2887e8c89139e6f96091c"
	builder := vecInput("1.013", "68900.5")
	builder.Builder, builder.BuilderFee = vecBuilder, "0.001"
	cases := []struct {
		name string
		in   *OrderSignInput
		sig  string
		hash string // message_hash (digest) of the vector
	}{
		{"3 decimals", vecInput("1.013", "68900.5"), sig1, "03cb7ca7b353969ab2c00ff92fd472f81f59a84d28fa1aa39128176f21062982"},
		{"9 decimals", vecInput("1.123123123", "68900.777123479"), sig2, ""},
		{"10 decimals truncated", vecInput("1.1231231234", "68900.7771234794"), sig2, ""},
		{"10 decimals not rounded", vecInput("1.1231231239", "68900.7771234799"), sig2, ""},
		{"builder fee", builder,
			"dc2e5a8cf643d1634dfc46d58912b387aec669e1892d95df12d8a1f45255e48a08d91e7b7218ee70ec3cbd605ea7dfa197960468355e1971a5eb3502ed1228711b",
			"46a2a47820e288bb356e9bbca03cb169daf6e082798cb500e00ac8f28867b899"},
	}
	for _, c := range cases {
		td, err := c.in.typedData(chainIDTest)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		digest, err := td.Hash()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if c.hash != "" && hex.EncodeToString(digest) != c.hash {
			t.Errorf("%s: digest %x want %s", c.name, digest, c.hash)
		}
		sig, err := SignOrder(wlt(t), c.in, chainIDTest)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := strings.TrimPrefix(sig.Hex(), "0x"); got != c.sig {
			t.Errorf("%s: signature\n got %s\nwant %s", c.name, got, c.sig)
		}
	}
}

func wlt(t *testing.T) *onchain.Wallet {
	t.Helper()
	wl, err := onchain.NewWallet(vecKey)
	if err != nil {
		t.Fatal(err)
	}
	return wl
}

func TestScaleIntTruncates(t *testing.T) {
	cases := map[string]string{"1.013": "1013000000", "1.1231231239": "1123123123", "0": "0", "68900.5": "68900500000000"}
	for in, want := range cases {
		got, err := scaleInt(in, 1_000_000_000)
		if err != nil || got.String() != want {
			t.Errorf("%s: %v %v want %s", in, got, err, want)
		}
	}
	if _, err := scaleInt("abc", 10); err == nil {
		t.Error("expected error")
	}
}

func TestSignOrderRejectsBadInput(t *testing.T) {
	in := vecInput("1", "1")
	in.TimeInForce = "GTC"
	if _, err := SignOrder(wlt(t), in, chainIDTest); err == nil {
		t.Error("unsupported tif accepted")
	}
	in = vecInput("1", "1")
	in.Legs[0].Instrument = "NOPE"
	if _, err := SignOrder(wlt(t), in, chainIDTest); err == nil {
		t.Error("unknown instrument accepted")
	}
	in = vecInput("1", "1")
	in.SubAccountID = "x"
	if _, err := SignOrder(wlt(t), in, chainIDTest); err == nil {
		t.Error("bad sub account accepted")
	}
}

func TestZeroBuilderIsPlainOrder(t *testing.T) {
	for _, b := range []string{"", "0", "0x0000000000000000000000000000000000000000"} {
		if hasBuilder(b) {
			t.Errorf("%q treated as builder", b)
		}
	}
	if !hasBuilder(vecBuilder) {
		t.Error("builder not detected")
	}
}
