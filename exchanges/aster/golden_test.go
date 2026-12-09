package aster

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/exchanges/binance"
	"github.com/banbox/banexg/utils"
)

var goldenNonce = regexp.MustCompile(`nonce=\d{16}`)

// goldenWire renders a signed request: the signature is verified against signMsg and masked, as is the nonce.
func goldenWire(t *testing.T, exg *Aster, method string, params map[string]interface{}) string {
	t.Helper()
	api := *exg.Apis[method]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(&api, params)
	if req.Error != nil {
		t.Fatalf("%s: %v", method, req.Error)
	}
	url, body := req.Url, req.Body
	for _, text := range []*string{&url, &body} {
		payload, sig, ok := strings.Cut(*text, "&signature=")
		if !ok || !strings.HasPrefix(sig, "0x") {
			continue
		}
		if i := strings.Index(payload, "?"); i >= 0 {
			payload = payload[i+1:]
		}
		w, _ := exg.wallet(docKey)
		if want, _ := signMsg(w, chainIDMain, payload); sig != want {
			t.Fatalf("%s: bad signature", method)
		}
		*text = goldenNonce.ReplaceAllString(strings.TrimSuffix(*text, sig)+"ok", "nonce=n")
	}
	var head []string
	for k, v := range req.Headers {
		head = append(head, k+"="+strings.Join(v, ","))
	}
	slices.Sort(head)
	return fmt.Sprintf("%s %s %s [%s] %s private=%v risky=%v", req.AccName, req.Method, url,
		strings.Join(head, " "), body, req.Private, api.Risky)
}

func TestGoldenRequests(t *testing.T) {
	exg := newTestExg(t, nil)
	type p = map[string]interface{}
	cases := []struct {
		method string
		params p
	}{
		{binance.MethodFapiPublicGetDepth, p{"symbol": "BTCUSDT", "limit": 5, banexg.ParamSettleCoins: []string{"USDT"}}},
		{binance.MethodPublicGetTime, nil},
		{binance.MethodFapiPrivateGetOpenOrders, nil},
		{binance.MethodFapiPrivatePostOrder, p{"symbol": "BTCUSDT", "quantity": "0.5", "reduceOnly": true, banexg.ParamAccount: "default"}},
		{binance.MethodFapiPrivateDeleteOrder, p{"orderId": "7", "symbol": "BTCUSDT"}},
		{binance.MethodFapiPrivatePostListenKey, nil},
		{binance.MethodFapiPrivatePutListenKey, nil},
		{binance.MethodPublicPostUserDataStream, nil},
		{binance.MethodPrivatePostOrder, p{"symbol": "ASTERUSDT"}},
		{MethodRegisterAgent, p{"user": docUser, "ipWhitelist": ""}},
		{MethodWithdrawFee, p{"chainId": "56", "asset": "USDT"}},
		{MethodWalletTransfer, p{"asset": "USDT", "amount": "1"}},
	}
	var got []string
	for _, c := range cases {
		got = append(got, goldenWire(t, exg, c.method, utils.SafeParams(c.params)))
	}
	want := []string{
		`default GET https://fapi.asterdex.com/fapi/v3/depth?limit=5&symbol=BTCUSDT []  private=false risky=false`,
		`default GET https://sapi.asterdex.com/api/v3/time []  private=false risky=false`,
		`default GET https://fapi.asterdex.com/fapi/v3/openOrders?nonce=n&user=0x63DD5aCC6b1aa0f563956C0e534DD30B6dcF7C4e&signer=0x21cF8Ae13Bb72632562c6Fff438652Ba1a151bb0&signature=ok []  private=true risky=false`,
		`default POST https://fapi.asterdex.com/fapi/v3/order [Content-Type=application/x-www-form-urlencoded] nonce=n&user=0x63DD5aCC6b1aa0f563956C0e534DD30B6dcF7C4e&signer=0x21cF8Ae13Bb72632562c6Fff438652Ba1a151bb0&quantity=0.5&reduceOnly=true&symbol=BTCUSDT&signature=ok private=true risky=true`,
		`default DELETE https://fapi.asterdex.com/fapi/v3/order?nonce=n&user=0x63DD5aCC6b1aa0f563956C0e534DD30B6dcF7C4e&signer=0x21cF8Ae13Bb72632562c6Fff438652Ba1a151bb0&orderId=7&symbol=BTCUSDT&signature=ok []  private=true risky=true`,
		`default POST https://fapi.asterdex.com/fapi/v3/listenKey [Content-Type=application/x-www-form-urlencoded] nonce=n&user=0x63DD5aCC6b1aa0f563956C0e534DD30B6dcF7C4e&signer=0x21cF8Ae13Bb72632562c6Fff438652Ba1a151bb0&signature=ok private=true risky=false`,
		`default PUT https://fapi.asterdex.com/fapi/v3/listenKey [Content-Type=application/x-www-form-urlencoded] nonce=n&user=0x63DD5aCC6b1aa0f563956C0e534DD30B6dcF7C4e&signer=0x21cF8Ae13Bb72632562c6Fff438652Ba1a151bb0&signature=ok private=true risky=false`,
		`default POST https://sapi.asterdex.com/api/v3/userDataStream [Content-Type=application/x-www-form-urlencoded]  private=false risky=false`,
		`default POST https://sapi.asterdex.com/api/v3/order [Content-Type=application/x-www-form-urlencoded] nonce=n&user=0x63DD5aCC6b1aa0f563956C0e534DD30B6dcF7C4e&signer=0x21cF8Ae13Bb72632562c6Fff438652Ba1a151bb0&symbol=ASTERUSDT&signature=ok private=true risky=true`,
		`default POST https://fapi.asterdex.com/fapi/v3/registerAndApproveAgent [Content-Type=application/x-www-form-urlencoded] ipWhitelist=&user=0x63DD5aCC6b1aa0f563956C0e534DD30B6dcF7C4e private=false risky=true`,
		`default GET https://sapi.asterdex.com/api/v3/aster/withdraw/estimateFee?asset=USDT&chainId=56 []  private=false risky=false`,
		`default POST https://fapi.asterdex.com/fapi/v3/asset/wallet/transfer [Content-Type=application/x-www-form-urlencoded] nonce=n&user=0x63DD5aCC6b1aa0f563956C0e534DD30B6dcF7C4e&signer=0x21cF8Ae13Bb72632562c6Fff438652Ba1a151bb0&amount=1&asset=USDT&signature=ok private=true risky=true`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
