package databento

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
		goldenWire(t, exg.Exchange, MethodGetRange, map[string]interface{}{"dataset": "GLBX.MDP3", "symbols": "ESZ6,ES.c.0", "limit": 5}),
		goldenWire(t, exg.Exchange, MethodDatasetRange, map[string]interface{}{"dataset": "GLBX.MDP3"}),
		goldenWire(t, exg.Exchange, MethodDatasetRange, nil),
	}
	want := []string{
		`POST https://hist.databento.com/v0/timeseries.get_range [Accept=application/json Authorization=Basic a2V5Og== Content-Type=application/x-www-form-urlencoded] dataset=GLBX.MDP3&limit=5&symbols=ESZ6%2CES.c.0 private=true acc=default`,
		`GET https://hist.databento.com/v0/metadata.get_dataset_range?dataset=GLBX.MDP3 [Accept=application/json Authorization=Basic a2V5Og==]  private=true acc=default`,
		`GET https://hist.databento.com/v0/metadata.get_dataset_range [Accept=application/json Authorization=Basic a2V5Og==]  private=true acc=default`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
