package aster

import (
	"net/url"
	"strings"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/exchanges/binance"
	"github.com/banbox/banexg/onchain"
)

// Key pair of the official docs example (signer 0x21cF...1bb0). Expected signatures were produced with the
// official python demo stack: eth_account Account.sign_typed_data over the AsterSignTransaction typed data.
const (
	docUser   = "0x63DD5aCC6b1aa0f563956C0e534DD30B6dcF7C4e"
	docSigner = "0x21cF8Ae13Bb72632562c6Fff438652Ba1a151bb0"
	docKey    = "0x4fd0a42218f3eae43a6ce26d22544e986139a01e5b34a62db53757ffca81bae1"
)

func newTestExg(t *testing.T, opts map[string]interface{}) *Aster {
	t.Helper()
	if opts == nil {
		opts = map[string]interface{}{}
	}
	opts[banexg.OptApiKey], opts[banexg.OptApiSecret], opts[banexg.OptProxy] = docUser, docKey, "no"
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return exg
}

func TestSignMsgVectors(t *testing.T) {
	exg := newTestExg(t, nil)
	w, _ := exg.wallet(docKey)
	if onchain.ChecksumAddress(w.Address()) != docSigner {
		t.Fatalf("signer address %s", onchain.ChecksumAddress(w.Address()))
	}
	order := "nonce=1748310859508867&user=" + docUser + "&signer=" + docSigner +
		"&price=0.5&quantity=20&side=BUY&symbol=ASTERUSDT&timeInForce=GTC&type=LIMIT"
	agent := "user=" + docUser + "&nonce=1748310859508867&agentName=bot&agentAddress=" + docSigner +
		"&expired=1967945395040&signatureChainId=56&canSpotTrade=true&canPerpTrade=true&canWithdraw=false&ipWhitelist="
	cases := []struct {
		chain int
		msg   string
		want  string
	}{
		{chainIDMain, order, "0x667d3a7e4618df6d6aa1bd338e57eed0fc682a5f6f33835e64b23a4f2fb2105c48a5b94234c5be1f3486bd516c884bb9dd77884ed83988950eb358cd6e7bdcfa1b"},
		{chainIDTest, order, "0xfb99c50bc46271709de34714b117529fc81dfcec3f7de249f6d0d18fae70691d55244644a96e64848de5a23c6e13b08cb82eaef9f07fdbb72f68bb4c6fa2c2511c"},
		{chainIDMainWallet, agent, "0x71da00821004ccd6f2b34201e2e4d15db521cb713fd29443a38a43598d9435f75827122d7f433bb46efd27234bf422b0712fd478193e7ec6e423c82bc1f91ec01c"},
	}
	for _, c := range cases {
		got, err := signMsg(w, c.chain, c.msg)
		if err != nil || got != c.want {
			t.Errorf("chain %d: got %s err %v, want %s", c.chain, got, err, c.want)
		}
	}
}

func TestSignRequest(t *testing.T) {
	exg := newTestExg(t, nil)
	api := exg.Apis[binance.MethodFapiPrivatePostOrder]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(api, map[string]interface{}{"symbol": "ASTERUSDT", "side": "BUY", "type": "LIMIT",
		"orderIdList": []string{"a", "b"}})
	if req.Error != nil {
		t.Fatal(req.Error)
	}
	if req.Url != "https://fapi.asterdex.com/fapi/v3/order" || req.Method != "POST" || !req.Private {
		t.Fatalf("bad request %+v", req)
	}
	idx := strings.LastIndex(req.Body, "&signature=")
	msg, sig := req.Body[:idx], req.Body[idx+len("&signature="):]
	vals, _ := url.ParseQuery(msg)
	if vals.Get("user") != docUser || vals.Get("signer") != docSigner || vals.Get("nonce") == "" ||
		vals.Get("orderIdList") != `["a","b"]` || !strings.HasPrefix(msg, "nonce=") {
		t.Fatalf("bad payload %s", msg)
	}
	w, _ := exg.wallet(docKey)
	if want, _ := signMsg(w, chainIDMain, msg); want != sig {
		t.Fatalf("signature over %q mismatch: %s != %s", msg, sig, want)
	}
	n1, n2 := exg.nextNonce(), exg.nextNonce()
	if n2 <= n1 || n1 < 1e15 {
		t.Fatalf("nonce must be increasing microseconds: %d %d", n1, n2)
	}
}

func TestSignGetPublic(t *testing.T) {
	exg := newTestExg(t, nil)
	pub := exg.Apis[binance.MethodFapiPublicGetDepth]
	pub.Url = exg.GetHost(pub.Host) + "/" + pub.Path
	req := exg.Sign(pub, map[string]interface{}{"symbol": "BTCUSDT", "limit": 5})
	if req.Url != "https://fapi.asterdex.com/fapi/v3/depth?limit=5&symbol=BTCUSDT" || req.Private || req.Body != "" {
		t.Fatalf("bad public request %+v", req)
	}
	get := exg.Apis[binance.MethodFapiPrivateGetOpenOrders]
	get.Url = exg.GetHost(get.Host) + "/" + get.Path
	req = exg.Sign(get, nil)
	if !strings.HasPrefix(req.Url, "https://fapi.asterdex.com/fapi/v3/openOrders?nonce=") || !strings.Contains(req.Url, "&signature=0x") || req.Body != "" {
		t.Fatalf("bad private GET %+v", req)
	}
}

func TestHostsAndApis(t *testing.T) {
	exg := newTestExg(t, nil)
	if exg.ID != "aster" || exg.Name != "Aster" {
		t.Fatalf("bad id %s %s", exg.ID, exg.Name)
	}
	if exg.GetHost(binance.HostPublic) != "https://sapi.asterdex.com/api/v3" || exg.GetHost(banexg.MarketLinear) != "wss://fstream.asterdex.com/ws" {
		t.Fatal("bad prod hosts")
	}
	if exg.Apis[binance.MethodFapiPrivateGetLeverageBracket].Path != "leverageBrackets" {
		t.Fatal("leverage brackets path not patched")
	}
	if _, ok := exg.Apis[binance.MethodDapiPublicGetExchangeInfo]; ok {
		t.Fatal("binance dapi endpoints must be removed")
	}
	test := newTestExg(t, map[string]interface{}{banexg.OptEnv: "test"})
	if test.GetHost(binance.HostFApiPrivate) != "https://fapi.asterdex-testnet.com/fapi/v3" || test.signChainID() != chainIDTest {
		t.Fatal("bad testnet config")
	}
}

func TestOnchainAddresses(t *testing.T) {
	exg := newTestExg(t, nil)
	if exg.WalletAddress() != docSigner || exg.AccountAddress() != docUser {
		t.Fatalf("addresses %s %s", exg.WalletAddress(), exg.AccountAddress())
	}
}

func TestWithdrawSignatureTypes(t *testing.T) {
	exg := newTestExg(t, nil)
	w, _ := exg.wallet(docKey)
	sig, err := signWithdraw(w, false, docUser, "BSC", "USDT", "10.1234", "1.234567891", 1748310859508867)
	if err != nil || sig != "0xb4566f6a2edb2620763718007c8d875aa6d00f5abd58ab3b6579ef883946195f0ede29b0d7d1f87c0e0384c22e88e6b224faf4988165cbbae42f49bc9f1698a01c" {
		t.Fatalf("withdraw sig %q %v", sig, err)
	}
}

func TestLoadLeverageBracketsStrings(t *testing.T) {
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		if strings.HasSuffix(r.Path, "/exchangeInfo") {
			return banexgtest.OK(banexgtest.Fixture(t, "exchange_info.json"))
		} else if strings.HasSuffix(r.Path, "/leverageBrackets") {
			return banexgtest.OK(banexgtest.Fixture(t, "leverage_brackets.json"))
		}
		return banexgtest.Reply{404, "404 page not found\n"}
	})
	hosts := map[string]string{binance.HostFApiPublic: srv.URL + "/fapi/v3", binance.HostFApiPrivate: srv.URL + "/fapi/v3"}
	exg := newTestExg(t, map[string]interface{}{banexg.OptHosts: hosts, banexg.OptMarketType: banexg.MarketLinear,
		banexg.OptCareMarkets: []string{banexg.MarketLinear},
		banexg.OptApiCaches:   map[string]int{binance.MethodFapiPrivateGetLeverageBracket: 0}})
	if err := exg.LoadLeverageBrackets(false, nil); err != nil {
		t.Fatal(err)
	}
	b := exg.LeverageBrackets["BTC/USDT:USDT"]
	if b == nil || len(b.Brackets) != 2 || b.Brackets[1].InitialLeverage != 150 || b.Brackets[1].Capacity != 300000 ||
		b.Brackets[1].Floor != 400 || b.Brackets[1].MaintMarginRatio != 0.0033 || b.Brackets[1].Cum != 1 {
		t.Fatalf("bad brackets %+v", b)
	}
}

// The agent is approved by, and for, the account selected in params; floats are never sent in exponent form.
func TestApproveAgentAccountAndFloats(t *testing.T) {
	var form url.Values
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		form, _ = url.ParseQuery(r.Body)
		return banexgtest.OK(`{"code":200}`)
	})
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptHosts: map[string]string{binance.HostFApiPublic: srv.URL},
		banexg.OptAccCreds: map[string]map[string]interface{}{
			"main":  {banexg.OptApiKey: docSigner, banexg.OptApiSecret: docKey},
			"other": {banexg.OptApiKey: docUser, banexg.OptApiSecret: docKey},
		}, banexg.OptAccName: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.ApproveAgent(docSigner, "bot", map[string]interface{}{banexg.ParamAccount: "other"}); err != nil {
		t.Fatal(err)
	}
	if form.Get("user") != docUser {
		t.Fatalf("user of the wrong account: %s", form.Get("user"))
	}
	if got := encodeParams(map[string]interface{}{"quantity": 1000000.0, "price": 0.0000123}); got != "price=0.0000123&quantity=1000000" {
		t.Fatalf("bad floats: %s", got)
	}
}

// Aster has no sapi: account access is read from the balance payload and the fapi position mode.
func TestFetchAccountAccessWithoutSapi(t *testing.T) {
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply { return banexgtest.OK(`{"dualSidePosition":true}`) })
	exg := newTestExg(t, map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear,
		banexg.OptHosts: map[string]string{binance.HostFApiPrivate: srv.URL}})
	res, err := exg.FetchAccountAccess(nil)
	if err != nil || res.PosMode == "" {
		t.Fatalf("%+v %v", res, err)
	}
}
