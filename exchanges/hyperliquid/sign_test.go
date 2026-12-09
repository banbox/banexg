package hyperliquid

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/banbox/banexg/onchain"
)

const testKey = "0x0123456789012345678901234567890123456789012345678901234567890123"

func mustWallet(t *testing.T) *onchain.Wallet {
	t.Helper()
	w, err := onchain.NewWallet(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// eqHex compares hex numbers ignoring leading zeros (python to_hex(int) strips them).
func eqHex(a, b string) bool {
	x, _ := new(big.Int).SetString(strings.TrimPrefix(a, "0x"), 16)
	y, _ := new(big.Int).SetString(strings.TrimPrefix(b, "0x"), 16)
	return x != nil && y != nil && x.Cmp(y) == 0
}

func checkSig(t *testing.T, name string, got onchain.Signature, r, s string, v int) {
	t.Helper()
	if !eqHex(got.R, r) || !eqHex(got.S, s) || got.V != v {
		t.Fatalf("%s: got r=%s s=%s v=%d, want r=%s s=%s v=%d", name, got.R, got.S, got.V, r, s, v)
	}
}

func TestPackMsg(t *testing.T) {
	cases := []struct {
		in   interface{}
		want string
	}{
		{nil, "c0"}, {true, "c3"}, {false, "c2"},
		{0, "00"}, {127, "7f"}, {128, "cc80"}, {255, "ccff"}, {256, "cd0100"}, {65536, "ce00010000"},
		{100000000000, "cf000000174876e800"}, {uint64(1) << 63, "cf8000000000000000"},
		{-1, "ff"}, {-32, "e0"}, {-33, "d0df"}, {-129, "d1ff7f"}, {-40000, "d2ffff63c0"},
		{"", "a0"}, {"abc", "a3616263"},
		{strings.Repeat("a", 32), "d920" + hex.EncodeToString([]byte(strings.Repeat("a", 32)))},
		{[]interface{}{}, "90"}, {[]interface{}{1, "a"}, "9201a161"},
		{omap{{"type", "dummy"}, {"n", 1}}, "82a474797065a564756d6d79a16e01"},
		{1.5, "cb3ff8000000000000"},
	}
	for _, c := range cases {
		got, err := packMsg(nil, c.in)
		if err != nil || hex.EncodeToString(got) != c.want {
			t.Errorf("pack %v: got %x err %v, want %s", c.in, got, err, c.want)
		}
	}
	long := make([]interface{}, 16)
	for i := range long {
		long[i] = 0
	}
	if got, _ := packMsg(nil, long); hex.EncodeToString(got[:3]) != "dc0010" {
		t.Errorf("array16 header: %x", got[:3])
	}
	if _, err := packMsg(nil, struct{}{}); err == nil {
		t.Errorf("expected error for unsupported type")
	}
}

func TestFloatToWire(t *testing.T) {
	cases := map[float64]string{1670.1: "1670.1", 0.0147: "0.0147", 100: "100", 1e-8: "0.00000001", 123123123123: "123123123123", -0.0: "0"}
	for in, want := range cases {
		if got, err := floatToWire(in); err != nil || got != want {
			t.Errorf("floatToWire(%v)=%q,%v want %q", in, got, err, want)
		}
	}
	if _, err := floatToWire(0.000012312312); err == nil {
		t.Errorf("expected rounding error")
	}
}

// Vectors below are from hyperliquid-python-sdk tests/signing_test.py.
func TestPhantomAgentHash(t *testing.T) {
	spec := &orderSpec{asset: 4, isBuy: true, price: 1670.1, amt: 0.0147, tif: "Ioc"}
	w, err := spec.wire()
	if err != nil {
		t.Fatal(err)
	}
	h, err := actionHash(orderAction([]interface{}{w}, "na"), "", 1677777606040, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(h); got != "0fcbeda5ae3c4950a548021552a4fea2226858c4453571bf3f24ba017eac2908" {
		t.Fatalf("hash %s", got)
	}
}

func TestSignL1Vectors(t *testing.T) {
	w := mustWallet(t)
	dummy := omap{{"type", "dummy"}, {"num", 100000000000}}
	sign := func(action interface{}, vault string, main bool) onchain.Signature {
		sig, err := signL1(w, action, vault, 0, 0, main)
		if err != nil {
			t.Fatal(err)
		}
		return sig
	}
	checkSig(t, "dummy main", sign(dummy, "", true), "0x53749d5b30552aeb2fca34b530185976545bb22d0b3ce6f62e31be961a59298", "0x755c40ba9bf05223521753995abb2f73ab3229be8ec921f350cb447e384d8ed8", 27)
	checkSig(t, "dummy test", sign(dummy, "", false), "0x542af61ef1f429707e3c76c5293c80d01f74ef853e34b76efffcb57e574f9510", "0x17b8b32f086e8cdede991f1e2c529f5dd5297cbe8128500e00cbaf766204a613", 28)
	vault := "0x1719884eb866cb12b2287399b15f7db5e7d775ea"
	checkSig(t, "vault main", sign(dummy, vault, true), "0x3c548db75e479f8012acf3000ca3a6b05606bc2ec0c29c50c515066a326239", "0x4d402be7396ce74fbba3795769cda45aec00dc3125a984f2a9f23177b190da2c", 28)
	checkSig(t, "vault test", sign(dummy, vault, false), "0xe281d2fb5c6e25ca01601f878e4d69c965bb598b88fac58e475dd1f5e56c362b", "0x7ddad27e9a238d045c035bc606349d075d5c5cd00a6cd1da23ab5c39d4ef0f60", 27)

	order := func(spec *orderSpec) omap {
		wire, err := spec.wire()
		if err != nil {
			t.Fatal(err)
		}
		return orderAction([]interface{}{wire}, "na")
	}
	plain := order(&orderSpec{asset: 1, isBuy: true, price: 100, amt: 100, tif: "Gtc"})
	checkSig(t, "order main", sign(plain, "", true), "0xd65369825a9df5d80099e513cce430311d7d26ddf477f5b3a33d2806b100d78e", "0x2b54116ff64054968aa237c20ca9ff68000f977c93289157748a3162b6ea940e", 28)
	checkSig(t, "order test", sign(plain, "", false), "0x82b2ba28e76b3d761093aaded1b1cdad4960b3af30212b343fb2e6cdfa4e3d54", "0x6b53878fc99d26047f4d7e8c90eb98955a109f44209163f52d8dc4278cbbd9f5", 27)
	cloid := order(&orderSpec{asset: 1, isBuy: true, price: 100, amt: 100, tif: "Gtc", cloid: "0x00000000000000000000000000000001"})
	checkSig(t, "cloid main", sign(cloid, "", true), "0x41ae18e8239a56cacbc5dad94d45d0b747e5da11ad564077fcac71277a946e3", "0x3c61f667e747404fe7eea8f90ab0e76cc12ce60270438b2058324681a00116da", 27)
	checkSig(t, "cloid test", sign(cloid, "", false), "0xeba0664bed2676fc4e5a743bf89e5c7501aa6d870bdb9446e122c9466c5cd16d", "0x7f3e74825c9114bc59086f1eebea2928c190fdfbfde144827cb02b85bbe90988", 28)
	tpsl := order(&orderSpec{asset: 1, isBuy: true, price: 100, amt: 100, trigPx: 103, tpsl: "sl", trigMarket: true})
	checkSig(t, "tpsl main", sign(tpsl, "", true), "0x98343f2b5ae8e26bb2587daad3863bc70d8792b09af1841b6fdd530a2065a3f9", "0x6b5bb6bb0633b710aa22b721dd9dee6d083646a5f8e581a20b545be6c1feb405", 27)
	checkSig(t, "tpsl test", sign(tpsl, "", false), "0x971c554d917c44e0e1b6cc45d8f9404f32172a9d3b3566262347d0302896a2e4", "0x206257b104788f80450f8e786c329daa589aa0b32ba96948201ae556d5637eac", 28)

	sub := omap{{"type", "subAccountTransfer"}, {"subAccountUser", "0x1d9470d4b963f552e6f671a81619d395877bf409"}, {"isDeposit", true}, {"usd", 10}}
	checkSig(t, "subtransfer main", sign(sub, "", true), "0x43592d7c6c7d816ece2e206f174be61249d651944932b13343f4d13f306ae602", "0x71a926cb5c9a7c01c3359ec4c4c34c16ff8107d610994d4de0e6430e5cc0f4c9", 28)
	checkSig(t, "createSub main", sign(omap{{"type", "createSubAccount"}, {"name", "example"}}, "", true), "0x51096fe3239421d16b671e192f574ae24ae14329099b6db28e479b86cdd6caa7", "0xb71f7d293af92d3772572afb8b102d167a7cef7473388286bc01f52a5c5b423", 27)
	checkSig(t, "schedule main", sign(omap{{"type", "scheduleCancel"}}, "", true), "0x6cdfb286702f5917e76cd9b3b8bf678fcc49aec194c02a73e6d4f16891195df9", "0x6557ac307fa05d25b8d61f21fb8a938e703b3d9bf575f6717ba21ec61261b2a0", 27)
	checkSig(t, "schedule test", sign(omap{{"type", "scheduleCancel"}}, "", false), "0xc75bb195c3f6a4e06b7d395acc20bbb224f6d23ccff7c6a26d327304e6efaeed", "0x342f8ede109a29f2c0723bd5efb9e9100e3bbb493f8fb5164ee3d385908233df", 28)
	timed := omap{{"type", "scheduleCancel"}, {"time", 123456789}}
	checkSig(t, "schedule time main", sign(timed, "", true), "0x609cb20c737945d070716dcc696ba030e9976fcf5edad87afa7d877493109d55", "0x16c685d63b5c7a04512d73f183b3d7a00da5406ff1f8aad33f8ae2163bab758b", 28)
}

func TestSignUserVectors(t *testing.T) {
	w := mustWallet(t)
	mk := func(typ string) omap {
		return omap{{"destination", "0x5e9ee1089755c3435139848e47e6635505d5a13a"}, {"amount", "1"}, {"time", uint64(1687816341423)},
			{"type", typ}, {"signatureChainId", signatureChainID}, {"hyperliquidChain", "Testnet"}}
	}
	sig, err := signUser(w, userSignedTypes["usdSend"], mk("usdSend"))
	if err != nil {
		t.Fatal(err)
	}
	checkSig(t, "usdSend", sig, "0x637b37dd731507cdd24f46532ca8ba6eec616952c56218baeff04144e4a77073", "0x11a6a24900e6e314136d2592e2f8d502cd89b7c15b198e1bee043c9589f9fad7", 27)
	sig, err = signUser(w, userSignedTypes["withdraw3"], mk("withdraw3"))
	if err != nil {
		t.Fatal(err)
	}
	checkSig(t, "withdraw3", sig, "0x8363524c799e90ce9bc41022f7c39b4e9bdba786e5f9c72b20e43e1462c37cf9", "0x58b1411a775938b83e29182e8ef74975f9054c8e97ebf5ec2dc8d51bfc893881", 28)
}
