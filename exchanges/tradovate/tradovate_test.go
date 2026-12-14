package tradovate

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestFrameCodec(t *testing.T) {
	out, err := encodeReq("order/placeorder", 7, "", `{"a":1}`)
	if err != nil || out != "order/placeorder\n7\n\n{\"a\":1}" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err = encodeReq("a\nb", 1, "", ""); err == nil {
		t.Fatal("line break in endpoint must be rejected")
	}
	kind, _, _, err := parseFrame([]byte("o"))
	if err != nil || kind != 'o' {
		t.Fatal(kind, err)
	}
	if kind, _, _, err = parseFrame([]byte("h")); err != nil || kind != 'h' {
		t.Fatal(kind, err)
	}
	// documented shapes: responses (numeric or string id) and events in one frame
	kind, msgs, _, err := parseFrame([]byte(`a[{"s":200,"i":3,"d":{"x":1}},{"s":200,"i":"4"},{"e":"md","d":{"quotes":[]}}]`))
	if err != nil || kind != 'a' || len(msgs) != 3 {
		t.Fatal(kind, msgs, err)
	}
	if id, ok := msgs[0].id(); !ok || id != 3 {
		t.Fatal(id, ok)
	}
	if id, ok := msgs[1].id(); !ok || id != 4 {
		t.Fatal(id, ok)
	}
	if _, ok := msgs[2].id(); ok || msgs[2].E != "md" {
		t.Fatal("event must have no id")
	}
	kind, _, info, err := parseFrame([]byte(`c[1000,"Normal closure"]`))
	if err != nil || kind != 'c' || !strings.Contains(info, "Normal closure") {
		t.Fatal(kind, info, err)
	}
	for _, bad := range []string{"", "x", "a[{"} {
		if _, _, _, err = parseFrame([]byte(bad)); err == nil {
			t.Fatalf("%q must fail", bad)
		}
	}
}

func TestErrorMapping(t *testing.T) {
	authAPI := &banexg.Entry{Path: "auth/accesstokenrequest"}
	orderAPI := &banexg.Entry{Path: "order/placeorder", Risky: true}
	cases := []struct {
		name string
		got  *errs.Error
		code int
	}{
		{"bad credentials", mapBodyError(authAPI, 200, fixture(t, "auth_error.json")), errs.CodeUnauthorized},
		{"penalty", mapBodyError(authAPI, 200, `{"p-ticket":"abc","p-time":30}`), errs.CodeRateLimit},
		{"closed account", mapBodyError(orderAPI, 200, `{"failureReason":"AccountClosed","failureText":"closed"}`), errs.CodeAccountRestricted},
		{"risk limit", mapBodyError(orderAPI, 200, `{"failureReason":"MaxPosLimitReached"}`), errs.CodeRiskLimit},
		{"bad price", mapBodyError(orderAPI, 200, `{"failureReason":"InvalidPrice"}`), errs.CodePrecisionViolation},
		{"other reject", mapBodyError(orderAPI, 200, `{"failureReason":"Whatever"}`), errs.CodeOrderRejected},
		{"violation", mapBodyError(orderAPI, 200, `{"violations":[{"constraint":"orderQty","description":"must be positive"}]}`), errs.CodeParamInvalid},
		{"http 423", mapApiError(orderAPI, 423, ""), errs.CodeRateLimit},
		{"http 401", mapApiError(orderAPI, 401, "no"), errs.CodeUnauthorized},
		{"risky timeout", mapApiError(orderAPI, 408, ""), errs.CodeExecutionUnknown},
		{"ws 401", statusError(401, json.RawMessage(`"bad token"`)), errs.CodeUnauthorized},
		{"ws 429", statusError(429, nil), errs.CodeRateLimit},
	}
	for _, c := range cases {
		if c.got == nil || c.got.Code != c.code {
			t.Errorf("%s: got %v want code %d", c.name, c.got, c.code)
		}
	}
	for name, got := range map[string]*errs.Error{
		"success":     mapBodyError(orderAPI, 200, `{"orderId":1,"failureReason":"Success"}`),
		"list":        mapBodyError(orderAPI, 200, `[{"id":1}]`),
		"plain 500":   mapApiError(&banexg.Entry{Path: "account/list"}, 500, ""),
		"item 404":    nil,
		"empty penal": nil,
	} {
		if got != nil {
			t.Errorf("%s: unexpected %v", name, got)
		}
	}
	if err := mapApiError(&banexg.Entry{Path: "order/item"}, 404, ""); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Errorf("order/item 404: %v", err)
	}
	// the penalty rides in Error.Data
	if p, ok := penaltyFrom(mapBodyError(authAPI, 200, `{"p-ticket":"abc","p-time":30,"p-captcha":true}`)); !ok || p.Ticket != "abc" || !p.Captcha {
		t.Errorf("penalty data: %+v %v", p, ok)
	}
}

func TestMarkets(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	exg.Clock = fixtureClock
	mkts, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(mkts) != 3 {
		t.Fatalf("options must be skipped, got %d markets", len(mkts))
	}
	es, err := exg.GetMarket("ES2612")
	if err != nil {
		t.Fatal(err)
	}
	if es.ID != "ESZ6" || es.Asset != banexg.AssetFuture || es.ExgReal != "XCME" || es.ContractSize != 50 || es.Base != "ES" ||
		es.Quote != "USD" || !es.Linear || !es.Active || es.TimeZone != "America/Chicago" || es.Precision.Price != 0.25 || es.Expiry == 0 {
		t.Fatalf("%+v %+v", es, es.Precision)
	}
	if es.Product != "ES" || es.Underlying != "ES" || es.Futures == nil || es.Futures.DeliveryMonth != 202612 {
		t.Fatalf("underlying %q %+v", es.Underlying, es.Futures)
	}
	if cl, err := exg.GetMarket("CL2701"); err != nil || cl.ExgReal != "XNYM" || cl.ContractSize != 1000 {
		t.Fatalf("%+v %v", cl, err)
	}
	// raw contract names map to the standard symbol
	if m, err := exg.MapMarket("ESH7", 2026); err != nil || m.Symbol != "ES2703" {
		t.Fatalf("%v %v", m, err)
	}
	if _, err = exg.MapMarket("ZZZ9", 2026); err == nil {
		t.Fatal("unknown contract must fail")
	}
	// login: user name, password, device and application are sent, cid as a number
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(f.requests("POST", "auth/accesstokenrequest")[0].Body), &body)
	if body["name"] != "user" || body["password"] != "pw" || body["sec"] != "sec" || body["cid"] != float64(123) ||
		body["appId"] != "banexg" || body["deviceId"] == "" {
		t.Fatalf("%v", body)
	}
	if got := f.requests("GET", "product/list")[0].Auth; got != "Bearer tok1" {
		t.Fatalf("authorization %q", got)
	}
	if f.logins.Load() != 1 {
		t.Fatalf("the token must be reused, %d logins", f.logins.Load())
	}
	list, err := exg.FetchContracts("es", nil)
	if err != nil || len(list) != 2 || list[0].Symbol != "ES2612" || list[1].Symbol != "ES2703" {
		t.Fatalf("%v %v", list, err)
	}
	if _, err = exg.FetchContracts("XX", nil); err == nil {
		t.Fatal("unknown product must fail")
	}
}

func TestProductsOption(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, map[string]interface{}{banexg.OptProducts: []string{"cl"}})
	mkts, err := exg.LoadMarkets(false, nil)
	if err != nil || len(mkts) != 1 {
		t.Fatal(len(mkts), err)
	}
}

func TestLoginErrors(t *testing.T) {
	f := newFake(t)
	f.setRoute("POST /v1/auth/accesstokenrequest", static(fixture(t, "auth_error.json")))
	exg := newExg(t, f, nil)
	if _, err := exg.LoadMarkets(false, nil); err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("expected unauthorized, got %v", err)
	}
}

func TestPenaltyTicket(t *testing.T) {
	f := newFake(t)
	f.setRoute("POST /v1/auth/accesstokenrequest", func(r rest) (int, string) {
		if !strings.Contains(r.Body, `"p-ticket":"T1"`) {
			return 200, `{"p-ticket":"T1","p-time":0.01,"p-captcha":false}`
		}
		return 200, `{"accessToken":"tokP","mdAccessToken":"mdP","expirationTime":"2999-01-01T00:00:00.000Z","userId":1}`
	})
	exg := newExg(t, f, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(f.requests("POST", "auth/accesstokenrequest")); n != 2 {
		t.Fatalf("expected a retry with the ticket, got %d requests", n)
	}
	// a captcha penalty is not waited out
	f2 := newFake(t)
	f2.setRoute("POST /v1/auth/accesstokenrequest", static(`{"p-ticket":"T2","p-time":3600,"p-captcha":true}`))
	if _, err := newExg(t, f2, nil).LoadMarkets(false, nil); err == nil || err.Code != errs.CodeRateLimit {
		t.Fatalf("expected rate limit, got %v", err)
	}
}

func TestRelogin(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	n := 0
	f.setRoute("GET /v1/account/list", func(r rest) (int, string) {
		if n++; n == 1 {
			return 401, "expired"
		}
		return 200, `[{"id":5,"name":"DEMO5","active":true}]`
	})
	if _, err := exg.FetchAccountAccess(nil); err != nil {
		t.Fatal(err)
	}
	if f.logins.Load() != 2 {
		t.Fatalf("a rejected token must trigger one new login, got %d", f.logins.Load())
	}
}

func TestTradingAccountChoice(t *testing.T) {
	f := newFake(t)
	f.setRoute("GET /v1/account/list", static(`[{"id":5,"name":"DEMO5","active":true},{"id":6,"name":"DEMO6","active":true}]`))
	exg := newExg(t, f, nil)
	if _, err := exg.FetchBalance(nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("several accounts need the option, got %v", err)
	}
	exg2 := newExg(t, f, map[string]interface{}{banexg.OptUID: "demo6"})
	if _, err := exg2.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	if b := f.requests("POST", "cashBalance/getcashbalancesnapshot"); len(b) != 1 || !strings.Contains(b[0].Body, `"accountId":6`) {
		t.Fatalf("%v", b)
	}
}

func TestAccount(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if bal.Total["USD"] != 50250.5 || bal.Used["USD"] != 12000 || bal.Free["USD"] != 38250.5 || bal.Assets["USD"].Total != 50250.5 {
		t.Fatalf("%+v", bal)
	}
	if a := bal.Assets["USD"]; a.Equity != 50250.5 || a.Margin != 12000 || a.UPol != 250.5 || a.MarginFree != 0 {
		t.Fatalf("%+v", a)
	}
	acc, err := exg.FetchAccountAccess(nil)
	if err != nil || !acc.TradeAllowed || !acc.TradeKnown {
		t.Fatalf("%+v %v", acc, err)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 1 {
		t.Fatalf("flat positions are skipped: %v %v", pos, err)
	}
	if p := pos[0]; p.Symbol != "ES2612" || p.Side != banexg.PosSideShort || p.Contracts != 3 || p.EntryPrice != 5000.5 ||
		p.ContractSize != 50 || p.Notional != 3*5000.5*50 {
		t.Fatalf("%+v", p)
	}
	if pos, _ = exg.FetchPositions([]string{"ES2703"}, nil); len(pos) != 0 {
		t.Fatalf("%v", pos)
	}
}

func TestOrders(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	list, err := exg.FetchOrders("ES2612", 0, 0, nil)
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	o := list[0]
	if o.ID != "900" || o.Status != banexg.OdStatusPartFilled || o.Type != banexg.OdTypeLimit || o.Side != banexg.OdSideBuy ||
		o.Amount != 2 || o.Filled != 1 || o.Remaining != 1 || o.Price != 5000.25 || o.Average != 5000.25 || o.ClientOrderID != "c1" ||
		o.TimeInForce != banexg.TimeInForceGTC || o.Cost != 5000.25 || o.Timestamp == 0 || o.PositionSide != banexg.PosSideBoth {
		t.Fatalf("%+v", o)
	}
	if o = list[1]; o.Status != banexg.OdStatusFilled || o.Type != banexg.OdTypeMarket || o.Side != banexg.OdSideSell || o.Average != 5001 ||
		o.TimeInForce != banexg.TimeInForceGTD || o.ExpireTime != time.Date(2026, 12, 31, 21, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("%+v", o)
	}
	open, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil || len(open) != 1 || open[0].ID != "900" {
		t.Fatalf("%v %v", open, err)
	}
	if _, err = exg.FetchOrders("", 0, 0, nil); err == nil {
		t.Fatal("symbol is required")
	}
	one, err := exg.FetchOrder("ES2612", "900", nil)
	if err != nil || one.ID != "900" || one.Status != banexg.OdStatusPartFilled {
		t.Fatalf("%+v %v", one, err)
	}
	trades, err := exg.FetchMyTrades("ES2612", 0, 0, nil)
	if err != nil || len(trades) != 2 {
		t.Fatalf("inactive fills are skipped: %v %v", trades, err)
	}
	if tr := trades[0]; tr.ID != "70" || tr.Side != banexg.OdSideSell || tr.Amount != 1 || tr.Price != 5001 || tr.Cost != 5001 || tr.Order != "901" || tr.PosSide != banexg.PosSideBoth {
		t.Fatalf("%+v", tr)
	}
	if trades, _ = exg.FetchMyTrades("ES2612", 1<<50, 0, nil); len(trades) != 0 {
		t.Fatalf("%v", trades)
	}
}

func TestCreateOrder(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	od, err := exg.CreateOrder("ES2612", banexg.OdTypeLimit, banexg.OdSideBuy, 2, 5000.3, map[string]interface{}{
		banexg.ParamClientOrderId: "my-1", banexg.ParamTimeInForce: "IOC"})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "1234" || od.Status != banexg.OdStatusOpen || od.Symbol != "ES2612" || od.Amount != 2 {
		t.Fatalf("%+v", od)
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(f.requests("POST", "order/placeorder")[0].Body), &body)
	want := map[string]interface{}{"accountSpec": "DEMO5", "accountId": float64(5), "action": "Buy", "symbol": "ESZ6", "orderQty": float64(2),
		"orderType": "Limit", "price": 5000.25, "clOrdId": "my-1", "timeInForce": "IOC", "isAutomated": true}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s: got %v want %v (%v)", k, body[k], v, body)
		}
	}
	// GTD sends the expiry as an ISO time and needs it; the expiry needs GTD
	gtd := time.Date(2026, 12, 31, 21, 0, 0, 0, time.UTC).UnixMilli()
	if _, err = exg.CreateOrder("ES2612", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 5000, map[string]interface{}{
		banexg.ParamTimeInForce: "GTD", banexg.ParamGoodTillDate: gtd}); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests("POST", "order/placeorder")
	_ = json.Unmarshal([]byte(reqs[len(reqs)-1].Body), &body)
	if body["timeInForce"] != "GTD" || body["expireTime"] != "2026-12-31T21:00:00.000Z" {
		t.Fatalf("gtd body %v", body)
	}
	if _, err = exg.CreateOrder("ES2612", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 5000, map[string]interface{}{banexg.ParamTimeInForce: "GTD"}); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("GTD without expiry: %v", err)
	}
	if _, err = exg.CreateOrder("ES2612", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 5000, map[string]interface{}{banexg.ParamGoodTillDate: gtd}); err == nil || len(f.requests("POST", "order/placeorder")) != len(reqs) {
		t.Fatalf("expiry without GTD: %v", err)
	}
	// stop-limit needs a trigger price; stop uses the price when none is given
	if _, err = exg.CreateOrder("ES2612", banexg.OdTypeStopLimit, banexg.OdSideSell, 1, 4990, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("%v", err)
	}
	if _, err = exg.CreateOrder("ES2612", banexg.OdTypeStopMarket, banexg.OdSideSell, 1, 4990, nil); err != nil {
		t.Fatal(err)
	}
	reqs = f.requests("POST", "order/placeorder")
	_ = json.Unmarshal([]byte(reqs[len(reqs)-1].Body), &body)
	if body["orderType"] != "Stop" || body["stopPrice"] != 4990.0 || body["action"] != "Sell" {
		t.Fatalf("%v", body)
	}
	// invalid input never reaches the server
	n := len(f.requests("POST", "order/placeorder"))
	if _, err = exg.CreateOrder("ES2612", banexg.OdTypeMarket, banexg.OdSideBuy, 1.5, 0, nil); err == nil {
		t.Fatal("fractional contracts must fail")
	}
	if _, err = exg.CreateOrder("ES2612", "iceberg", banexg.OdSideBuy, 1, 0, nil); err == nil {
		t.Fatal("unknown type must fail")
	}
	if len(f.requests("POST", "order/placeorder")) != n {
		t.Fatal("invalid orders were sent")
	}
	// the exchange rejects the order
	f.setRoute("POST /v1/order/placeorder", static(`{"failureReason":"RiskCheckTimeout","failureText":"timeout"}`))
	if _, err = exg.CreateOrder("ES2612", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, nil); err == nil || err.Code != errs.CodeExecutionUnknown {
		t.Fatalf("%v", err)
	}
	f.setRoute("POST /v1/order/placeorder", static(`{"failureReason":"MaxPosLimitReached","failureText":"limit"}`))
	if _, err = exg.CreateOrder("ES2612", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, nil); err == nil || err.Code != errs.CodeRiskLimit {
		t.Fatalf("%v", err)
	}
}

func TestTradingNotRetried(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	f.setRoute("POST /v1/order/placeorder", func(r rest) (int, string) { return 500, "boom" })
	_, err := exg.CreateOrder("ES2612", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, nil)
	if err == nil || err.Code != errs.CodeExecutionUnknown {
		t.Fatalf("%v", err)
	}
	if n := len(f.requests("POST", "order/placeorder")); n != 1 {
		t.Fatalf("a trading request must not be retried, got %d requests", n)
	}
}

func TestCancelEdit(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	od, err := exg.CancelOrder("900", "ES2612", map[string]interface{}{ParamIsAutomated: false})
	if err != nil || od.Status != banexg.OdStatusCanceling {
		t.Fatalf("%+v %v", od, err)
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(f.requests("POST", "order/cancelorder")[0].Body), &body)
	if body["orderId"] != 900.0 || body["isAutomated"] != false {
		t.Fatalf("%v", body)
	}
	if _, err = exg.CancelOrder("abc", "ES2612", nil); err == nil {
		t.Fatal("bad id must fail")
	}
	// edit: unspecified fields keep the current version
	if _, err = exg.EditOrder("ES2612", "900", banexg.OdSideBuy, 3, 5001, nil); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(f.requests("POST", "order/modifyorder")[0].Body), &body)
	if body["orderId"] != 900.0 || body["orderQty"] != 3.0 || body["orderType"] != "Limit" || body["price"] != 5001.0 || body["timeInForce"] != "GTC" {
		t.Fatalf("%v", body)
	}
}

func TestSignatureNeverLeaksToken(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range f.rest {
		if strings.Contains(r.Query, "_token") || strings.Contains(r.Body, "_token") || strings.Contains(r.Query, "tok1") {
			t.Fatalf("token leaked into request: %+v", r)
		}
	}
	_ = fmt.Sprint()
}

// a restricted product list separates the markets cache through MarketsKey; Name stays stable
func TestMarketsKeyByProducts(t *testing.T) {
	all, err := New(map[string]interface{}{})
	if err != nil {
		t.Fatal(err)
	}
	some, err := New(map[string]interface{}{banexg.OptProducts: []string{"nq", "es"}})
	if err != nil {
		t.Fatal(err)
	}
	if all.Name != some.Name || all.MarketsKey == some.MarketsKey || some.MarketsKey != "ES,NQ" {
		t.Fatalf("name %q/%q key %q/%q", all.Name, some.Name, all.MarketsKey, some.MarketsKey)
	}
}
