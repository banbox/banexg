package dydx

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

// goldenWire renders a signed request exactly as it would be sent.
func goldenWire(t *testing.T, e *banexg.Exchange, method string, params map[string]interface{}) string {
	t.Helper()
	api := *e.Apis[method]
	api.Url = e.GetHost(api.Host) + "/" + api.Path
	req := e.Sign(&api, params)
	if req.Error != nil {
		return method + " error " + fmt.Sprint(req.Error.Code)
	}
	var head []string
	for k, v := range req.Headers {
		head = append(head, k+"="+strings.Join(v, ","))
	}
	slices.Sort(head)
	acc := ""
	if req.Private {
		acc = " acc=" + req.AccName
	}
	return fmt.Sprintf("%s %s [%s] %s private=%v%s", req.Method, req.Url, strings.Join(head, " "), req.Body, req.Private, acc)
}

func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiSecret: "0x01"})
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, c := range []struct {
		method string
		params map[string]interface{}
	}{
		{MethodMarkets, nil},
		{MethodMarkets, map[string]interface{}{"ticker": "BTC-USD", "limit": 1}},
		{MethodBook, map[string]interface{}{"ticker": "BTC-USD"}},
		{MethodSubaccount, map[string]interface{}{"address": "dydx1abc", "subaccount": 0}},
		{MethodFills, map[string]interface{}{"address": "dydx1abc", "createdBeforeOrAt": "2026-01-01T00:00:00.000Z", "subaccountNumber": 128}},
		{MethodBroadcast, map[string]interface{}{"tx_bytes": "a+b/c=", "mode": "BROADCAST_MODE_SYNC"}},
	} {
		got = append(got, goldenWire(t, exg.Exchange, c.method, c.params))
	}
	want := []string{
		`GET https://indexer.dydx.trade/v4/perpetualMarkets [Accept=application/json]  private=false`,
		`GET https://indexer.dydx.trade/v4/perpetualMarkets?limit=1&ticker=BTC-USD [Accept=application/json]  private=false`,
		`GET https://indexer.dydx.trade/v4/orderbooks/perpetualMarket/BTC-USD [Accept=application/json]  private=false`,
		`GET https://indexer.dydx.trade/v4/addresses/dydx1abc/subaccountNumber/0 [Accept=application/json]  private=false`,
		`GET https://indexer.dydx.trade/v4/fills?address=dydx1abc&createdBeforeOrAt=2026-01-01T00%3A00%3A00.000Z&subaccountNumber=128 [Accept=application/json]  private=false`,
		`POST https://dydx-rest.publicnode.com/cosmos/tx/v1beta1/txs [Accept=application/json Content-Type=application/json] {"mode":"BROADCAST_MODE_SYNC","tx_bytes":"a+b/c="} private=false`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n`%s`", strings.Join(got, "`,\n`"))
	}
}

// Perpetual only venue: the default market type must match its markets.
func TestDefaultMarketTypeLinear(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if exg.MarketType != banexg.MarketLinear {
		t.Fatalf("market type %s", exg.MarketType)
	}
}
