package oanda

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// goldenWire renders a signed request.
func goldenWire(t *testing.T, e *banexg.Exchange, method string, params map[string]interface{}) string {
	t.Helper()
	api := *e.Apis[method]
	api.Url = e.GetHost(api.Host) + "/" + api.Path
	req := e.Sign(&api, utils.SafeParams(params))
	if req.Error != nil {
		t.Fatalf("%s: %v", method, req.Error)
	}
	var head []string
	for k, v := range req.Headers {
		head = append(head, k+"="+strings.Join(v, ","))
	}
	slices.Sort(head)
	return fmt.Sprintf("%s %s [%s] %s private=%v acc=%s", req.Method, req.Url, strings.Join(head, " "), req.Body, req.Private, req.AccName)
}

func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key"})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{
		goldenWire(t, exg.Exchange, MethodAccounts, nil),
		goldenWire(t, exg.Exchange, MethodCandles, map[string]interface{}{"accountID": "a-1", "instrument": "EUR_USD", "from": "1.5", "count": 3}),
		goldenWire(t, exg.Exchange, MethodPostOrder, map[string]interface{}{"accountID": "a-1", "order": map[string]interface{}{"type": "MARKET"}}),
		goldenWire(t, exg.Exchange, MethodCancelOrder, map[string]interface{}{"accountID": "a-1", "orderSpecifier": "@c1"}),
		goldenWire(t, exg.Exchange, MethodTxStream, map[string]interface{}{"accountID": "a-1"}),
	}
	want := []string{
		`GET https://api-fxtrade.oanda.com/v3/accounts [Accept-Datetime-Format=UNIX Authorization=Bearer key]  private=true acc=default`,
		`GET https://api-fxtrade.oanda.com/v3/accounts/a-1/instruments/EUR_USD/candles?count=3&from=1.5 [Accept-Datetime-Format=UNIX Authorization=Bearer key]  private=true acc=default`,
		`POST https://api-fxtrade.oanda.com/v3/accounts/a-1/orders [Accept-Datetime-Format=UNIX Authorization=Bearer key Content-Type=application/json] {"order":{"type":"MARKET"}} private=true acc=default`,
		`PUT https://api-fxtrade.oanda.com/v3/accounts/a-1/orders/@c1/cancel [Accept-Datetime-Format=UNIX Authorization=Bearer key]  private=true acc=default`,
		`GET https://stream-fxtrade.oanda.com/v3/accounts/a-1/transactions/stream [Accept-Datetime-Format=UNIX Authorization=Bearer key]  private=true acc=default`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
