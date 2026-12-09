package ig

import (
	"encoding/json"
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
	body := req.Body
	var v interface{}
	if body != "" && json.Unmarshal([]byte(body), &v) == nil { // map order is not fixed: compare with sorted keys
		data, _ := json.Marshal(v)
		body = string(data)
	}
	var head []string
	for k, v := range req.Headers {
		head = append(head, k+"="+strings.Join(v, ","))
	}
	slices.Sort(head)
	return fmt.Sprintf("%s %s [%s] %s private=%v acc=%s", req.Method, req.Url, strings.Join(head, " "), body, req.Private, req.AccName)
}

func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", OptUsername: "user", banexg.OptPassword: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	exg.setSession("default", &session{cst: "c", xst: "x"})
	got := []string{
		goldenWire(t, exg.Exchange, MethodLogin, map[string]interface{}{"identifier": "user", "password": "pw"}),
		goldenWire(t, exg.Exchange, MethodEncKey, nil),
		goldenWire(t, exg.Exchange, MethodSearch, map[string]interface{}{"searchTerm": "EUR/USD"}),
		goldenWire(t, exg.Exchange, MethodOpenPos, map[string]interface{}{"epic": "E", "size": 1.5}),
		goldenWire(t, exg.Exchange, MethodClosePos, map[string]interface{}{"dealId": "D1"}),
		goldenWire(t, exg.Exchange, MethodDelWork, map[string]interface{}{"dealId": "D1"}),
		goldenWire(t, exg.Exchange, MethodSwitchAcc, map[string]interface{}{"accountId": "X"}),
		goldenWire(t, exg.Exchange, MethodPrices, map[string]interface{}{"epic": "E"}),
	}
	want := []string{
		`POST https://api.ig.com/gateway/deal/session [Accept=application/json; charset=UTF-8 Content-Type=application/json; charset=UTF-8 Version=2 X-Ig-Api-Key=key] {"identifier":"user","password":"pw"} private=true acc=default`,
		`GET https://api.ig.com/gateway/deal/session/encryptionKey [Accept=application/json; charset=UTF-8 Content-Type=application/json; charset=UTF-8 Version=1 X-Ig-Api-Key=key]  private=true acc=default`,
		`GET https://api.ig.com/gateway/deal/markets?searchTerm=EUR%2FUSD [Accept=application/json; charset=UTF-8 Content-Type=application/json; charset=UTF-8 Cst=c Version=1 X-Ig-Api-Key=key X-Security-Token=x]  private=true acc=default`,
		`POST https://api.ig.com/gateway/deal/positions/otc [Accept=application/json; charset=UTF-8 Content-Type=application/json; charset=UTF-8 Cst=c Version=2 X-Ig-Api-Key=key X-Security-Token=x] {"epic":"E","size":1.5} private=true acc=default`,
		`POST https://api.ig.com/gateway/deal/positions/otc [Accept=application/json; charset=UTF-8 Content-Type=application/json; charset=UTF-8 Cst=c Version=1 X-Ig-Api-Key=key X-Security-Token=x _method=DELETE] {"dealId":"D1"} private=true acc=default`,
		`DELETE https://api.ig.com/gateway/deal/workingorders/otc/D1 [Accept=application/json; charset=UTF-8 Content-Type=application/json; charset=UTF-8 Cst=c Version=2 X-Ig-Api-Key=key X-Security-Token=x]  private=true acc=default`,
		`PUT https://api.ig.com/gateway/deal/session [Accept=application/json; charset=UTF-8 Content-Type=application/json; charset=UTF-8 Cst=c Version=1 X-Ig-Api-Key=key X-Security-Token=x] {"accountId":"X"} private=true acc=default`,
		`GET https://api.ig.com/gateway/deal/prices/E [Accept=application/json; charset=UTF-8 Content-Type=application/json; charset=UTF-8 Cst=c Version=3 X-Ig-Api-Key=key X-Security-Token=x]  private=true acc=default`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("wire changed:\n%s", strings.Join(got, "\n"))
	}
}
