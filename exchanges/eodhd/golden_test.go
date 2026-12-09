package eodhd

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
		goldenWire(t, exg.Exchange, MethodEOD, map[string]interface{}{"id": "AAPL.US", "period": "d", "order": "a", "from": "2020-01-01"}),
		goldenWire(t, exg.Exchange, MethodExchanges, nil),
		goldenWire(t, exg.Exchange, MethodExchangeInfo, map[string]interface{}{"id": "US", banexg.ParamAccount: "default"}),
	}
	want := []string{
		`GET https://eodhd.com/api/eod/AAPL.US?fmt=json&from=2020-01-01&order=a&period=d [Accept=application/json Authorization=Bearer key]  private=true acc=default`,
		`GET https://eodhd.com/api/exchanges-list/?fmt=json [Accept=application/json Authorization=Bearer key]  private=true acc=default`,
		`GET https://eodhd.com/api/v2/exchange-details/US?fmt=json [Accept=application/json Authorization=Bearer key]  private=true acc=default`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
