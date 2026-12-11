package ctrader

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func fixture(t *testing.T, name string) json.RawMessage {
	return json.RawMessage(banexgtest.Fixture(t, name))
}

// fake is an Open API proxy speaking the JSON protocol: it answers requests by type from routes (a response
// payload, or a func returning frames), records every request and lets tests push events.
type fake struct {
	t      *testing.T
	ws     *banexgtest.WsStub
	mu     sync.Mutex
	reqs   []Frame
	hb     int
	routes map[int]interface{} // request type -> json.RawMessage | func(Frame) []Frame
}

func resp(typ int, id string, payload interface{}) Frame {
	b, _ := json.Marshal(payload)
	if raw, ok := payload.(json.RawMessage); ok {
		b = raw
	}
	return Frame{PayloadType: typ, ClientMsgID: id, Payload: b}
}

func errFrame(id, code string) Frame {
	return resp(ptErrorRes, id, map[string]string{"errorCode": code, "description": "test " + code})
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, routes: map[int]interface{}{
		ptAppAuthReq:    json.RawMessage(`{}`),
		ptAccountAuth:   json.RawMessage(`{"ctidTraderAccountId":42}`),
		ptAssetListReq:  fixture(t, "assets.json"),
		ptClassListReq:  fixture(t, "classes.json"),
		ptCategoryReq:   fixture(t, "categories.json"),
		ptSymbolsReq:    fixture(t, "symbols.json"),
		ptSymbolByIDReq: fixture(t, "symbols_full.json"),
		ptTraderReq:     fixture(t, "trader.json"),
		ptReconcileReq:  fixture(t, "reconcile.json"),
		ptPnLReq:        fixture(t, "pnl.json"),
		ptSubSpotsReq:   json.RawMessage(`{}`),
		ptUnsubSpotsReq: json.RawMessage(`{}`),
		ptSubDepthReq:   json.RawMessage(`{}`),
		ptUnsubDepthReq: json.RawMessage(`{}`),
		ptSubBarsReq:    json.RawMessage(`{}`),
		ptUnsubBarsReq:  json.RawMessage(`{}`),
		ptTrendbarsReq:  fixture(t, "trendbars.json"),
		ptDealListReq:   fixture(t, "deals.json"),
	}}
	f.ws = banexgtest.NewWs(t, func(c *banexgtest.WsConn, data []byte) {
		var req Frame
		if json.Unmarshal(data, &req) != nil {
			return
		}
		if req.PayloadType == ptHeartbeat {
			f.mu.Lock()
			f.hb++
			f.mu.Unlock()
			return
		}
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		route := f.routes[req.PayloadType]
		f.mu.Unlock()
		switch r := route.(type) {
		case json.RawMessage:
			f.send(resp(resOf(req.PayloadType), req.ClientMsgID, r))
		case func(Frame) []Frame:
			for _, out := range r(req) {
				f.send(out)
			}
		default:
			f.send(errFrame(req.ClientMsgID, "UNSUPPORTED_MESSAGE"))
		}
	})
	return f
}

func (f *fake) send(fr Frame) {
	data, _ := json.Marshal(fr)
	_ = f.ws.Conn(f.t).Text(string(data))
}

func (f *fake) push(typ int, payload string) {
	f.send(Frame{PayloadType: typ, Payload: json.RawMessage(payload)})
}

func (f *fake) requests(typ int) []Frame {
	f.mu.Lock()
	defer f.mu.Unlock()
	var res []Frame
	for _, r := range f.reqs {
		if r.PayloadType == typ {
			res = append(res, r)
		}
	}
	return res
}

func (f *fake) body(t *testing.T, typ int, n int) map[string]interface{} {
	t.Helper()
	rows := f.requests(typ)
	if len(rows) <= n {
		t.Fatalf("request %d #%d missing, got %d", typ, n, len(rows))
	}
	var m map[string]interface{}
	_ = json.Unmarshal(rows[n].Payload, &m)
	return m
}

func (f *fake) wsURL() string { return f.ws.URL }

func newExg(t *testing.T, f *fake, extra map[string]interface{}) *CTrader {
	t.Helper()
	opts := map[string]interface{}{banexg.OptApiKey: "cid", banexg.OptApiSecret: "csecret", banexg.OptToken: "tok1",
		banexg.OptUID: "42", banexg.OptEnv: "test", banexg.OptProxy: "no",
		banexg.OptHosts: map[string]string{HostWs: f.wsURL()}}
	for k, v := range extra {
		opts[k] = v
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

var wait = banexgtest.WaitFor

// Frames captured from demo.ctraderapi.com:5036 (JSON over WebSocket) without credentials.
func TestFrameCodec(t *testing.T) {
	var ver Frame
	live := `{"payloadType":2105,"clientMsgId":"a1","payload":{"version":"102"}}`
	if err := json.Unmarshal([]byte(live), &ver); err != nil || ver.PayloadType != resOf(ptVersionReq) || ver.ClientMsgID != "a1" {
		t.Fatalf("%v %+v", err, ver)
	}
	var er ErrorRes
	bad := `{"payloadType":2142,"clientMsgId":"a2","payload":{"errorCode":"CH_CLIENT_AUTH_FAILURE","description":"clientId or clientSecret is incorrect"}}`
	var f Frame
	_ = json.Unmarshal([]byte(bad), &f)
	_ = json.Unmarshal(f.Payload, &er)
	if f.PayloadType != ptErrorRes || !isUnauthorized(apiError(er.ErrorCode, er.Description)) {
		t.Fatalf("%+v %+v", f, er)
	}
	// documented request example: ProtoOAApplicationAuthReq
	out, _ := json.Marshal(&outFrame{ClientMsgID: "cm_id_2", PayloadType: ptAppAuthReq,
		Payload: map[string]string{"clientId": "34Rsd_T098asHkl", "clientSecret": "validClientSecret"}})
	want := `{"clientMsgId":"cm_id_2","payloadType":2100,"payload":{"clientId":"34Rsd_T098asHkl","clientSecret":"validClientSecret"}}`
	if string(out) != want {
		t.Fatalf("got %s", out)
	}
	// enums decode from numbers and names
	var tr struct{ A, B, C Enum }
	if err := json.Unmarshal([]byte(`{"A":2,"B":"SELL","C":"3"}`), &tr); err != nil || tr.A != 2 || tr.B != 2 || tr.C != 3 {
		t.Fatalf("%v %+v", err, tr)
	}
	if resOf(ptSubBarsReq) != 2165 || resOf(ptUnsubBarsReq) != 2166 || resOf(ptNewOrderReq) != 2107 {
		t.Fatal("response types")
	}
}

func TestAuthFlowAndMarkets(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	mk, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.reqs[0].PayloadType != ptAppAuthReq || f.reqs[1].PayloadType != ptAccountAuth {
		t.Fatalf("auth order %v %v", f.reqs[0].PayloadType, f.reqs[1].PayloadType)
	}
	app := f.body(t, ptAppAuthReq, 0)
	acc := f.body(t, ptAccountAuth, 0)
	if app["clientId"] != "cid" || app["clientSecret"] != "csecret" || acc["accessToken"] != "tok1" || acc["ctidTraderAccountId"] != float64(42) {
		t.Fatalf("auth bodies %v %v", app, acc)
	}
	eur := mk["EUR/USD"]
	if eur == nil || eur.ID != "1" || eur.Asset != banexg.AssetForex || eur.Type != banexg.MarketSpot || !eur.Active {
		t.Fatalf("EUR/USD %+v", eur)
	}
	if eur.Precision.Price != 5 || eur.Precision.Amount != 1000 || eur.Precision.ModeAmount != banexg.PrecModeTickSize ||
		eur.Limits.Amount.Min != 1000 || eur.Limits.Amount.Max != 1e8 || eur.Limits.Leverage.Max != 100 {
		t.Fatalf("limits %+v %+v", eur.Precision, eur.Limits.Amount)
	}
	if x := mk["XAU/USD"]; x == nil || x.Asset != banexg.AssetCFD || x.Precision.Amount != 1 {
		t.Fatalf("XAU %+v", x)
	}
	if d := mk["EUR/USD#EURUSD.r"]; d == nil || d.Active {
		t.Fatalf("duplicate symbol %+v", d)
	}
	if exg.symbolOf(2) != "XAU/USD" {
		t.Fatal(exg.symbolOf(2))
	}
	sym, _ := symOf(eur)
	if sym.PipPosition != 4 || sym.LotSize != 10000000 || sym.SwapLong != -5.2 {
		t.Fatalf("%+v", sym)
	}
	if l, _ := exg.GetLeverage("EUR/USD", 0, ""); l != 100 {
		t.Fatal(l)
	}
}

func TestDiscoverAccountAndRefreshToken(t *testing.T) {
	f := newFake(t)
	f.routes[ptAccountsReq] = json.RawMessage(`{"accessToken":"x","ctidTraderAccount":[{"ctidTraderAccountId":41,"isLive":true},{"ctidTraderAccountId":42,"isLive":false,"traderLogin":7}]}`)
	f.routes[ptAccountAuth] = func(req Frame) []Frame {
		var b struct{ AccessToken string }
		_ = json.Unmarshal(req.Payload, &b)
		if b.AccessToken != "tok2" {
			return []Frame{errFrame(req.ClientMsgID, "CH_ACCESS_TOKEN_INVALID")}
		}
		return []Frame{resp(resOf(ptAccountAuth), req.ClientMsgID, map[string]int{"ctidTraderAccountId": 42})}
	}
	f.routes[ptRefreshReq] = json.RawMessage(`{"accessToken":"tok2","tokenType":"bearer","expiresIn":2628000,"refreshToken":"ref2"}`)
	var got [3]string
	exg := newExg(t, f, map[string]interface{}{banexg.OptUID: "", banexg.OptRefreshToken: "ref1",
		banexg.OptOnToken: func(acc string, tk banexg.Token) { got = [3]string{acc, tk.AccessToken, tk.RefreshToken} }})
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	if rb := f.body(t, ptRefreshReq, 0); rb["refreshToken"] != "ref1" {
		t.Fatalf("%v", rb)
	}
	if n := len(f.requests(ptAccountAuth)); n != 2 {
		t.Fatalf("account auth tried %d times", n)
	}
	// the demo environment picks the isLive=false account 42
	if f.body(t, ptAccountAuth, 1)["ctidTraderAccountId"] != float64(42) {
		t.Fatal("discovered account")
	}
	tok, uid := exg.tokenOf("default")
	if tok != "tok2" || uid != "42" || got != [3]string{"default", "tok2", "ref2"} {
		t.Fatalf("%q %q %v", tok, uid, got)
	}
	if r, _ := exg.Accounts["default"].Data[banexg.OptRefreshToken].(string); r != "ref2" {
		t.Fatal("refresh token not rotated", r)
	}
}

func TestAuthFailureMapped(t *testing.T) {
	f := newFake(t)
	f.routes[ptAppAuthReq] = func(req Frame) []Frame { return []Frame{errFrame(req.ClientMsgID, "CH_CLIENT_AUTH_FAILURE")} }
	exg := newExg(t, f, nil)
	_, err := exg.LoadMarkets(false, nil)
	if err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("%v", err)
	}
}

// Responses arrive out of order and interleaved with pushes: each caller still gets its own answer.
func TestRequestResponseCorrelation(t *testing.T) {
	f := newFake(t)
	var held []Frame
	var mu sync.Mutex
	f.routes[ptTraderReq] = func(req Frame) []Frame { // held until the asset list request arrived
		mu.Lock()
		held = append(held, resp(resOf(ptTraderReq), req.ClientMsgID, fixture(t, "trader.json")))
		mu.Unlock()
		return nil
	}
	f.routes[ptAssetListReq] = func(req Frame) []Frame {
		mu.Lock()
		defer mu.Unlock()
		out := []Frame{{PayloadType: ptTraderUpdate, Payload: json.RawMessage(`{}`)},
			resp(resOf(ptAssetListReq), req.ClientMsgID, fixture(t, "assets.json"))}
		out = append(out, held...)
		return out
	}
	exg := newExg(t, f, nil)
	s, err := exg.sessOf(nil)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var tr struct {
		Trader Trader `json:"trader"`
	}
	var al struct {
		Asset []Asset `json:"asset"`
	}
	var e1, e2 *errs.Error
	wg.Add(2)
	go func() { defer wg.Done(); e1 = s.call(ptTraderReq, nil, &tr) }()
	time.Sleep(50 * time.Millisecond)
	go func() { defer wg.Done(); e2 = s.call(ptAssetListReq, nil, &al) }()
	wg.Wait()
	if e1 != nil || e2 != nil || tr.Trader.Balance != 1000000 || len(al.Asset) != 3 {
		t.Fatalf("%v %v %+v %+v", e1, e2, tr, al)
	}
}

func TestHeartbeat(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	s, _ := exg.sessOf(nil)
	s.beat = 30 * time.Millisecond
	if err := s.ensure(); err != nil {
		t.Fatal(err)
	}
	wait(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.hb >= 3 })
}

func TestPlanOrder(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	mk, _ := exg.LoadMarkets(false, nil)
	m := mk["EUR/USD"]
	plan := func(odType, side string, amount, price float64, args map[string]interface{}) (*plan, *errs.Error) {
		return exg.planOrder(m, odType, side, amount, price, 0, false, args)
	}
	pl, err := plan("market", "buy", 10000, 0, map[string]interface{}{banexg.ParamStopLossPrice: 1.0950, banexg.ParamTakeProfitPrice: 1.12, banexg.ParamTrailing: true,
		banexg.ParamClientOrderId: "my1", banexg.ParamTag: "lbl"})
	if err != nil || !pl.market || pl.sl != 1.095 || pl.tp != 1.12 || !pl.trailing {
		t.Fatalf("%v %+v", err, pl)
	}
	b := pl.body
	if b["orderType"] != otMarket || b["tradeSide"] != sideBuy || b["volume"] != int64(1000000) || b["symbolId"] != int64(1) ||
		b["clientOrderId"] != "my1" || b["label"] != "lbl" || b["stopLoss"] != nil {
		t.Fatalf("market body %v", b)
	}
	pl, err = plan("limit", "sell", 5000.4, 1.123456, map[string]interface{}{banexg.ParamStopLossPrice: 1.13, banexg.ParamTakeProfitPrice: 1.1,
		banexg.ParamGoodTillDate: int64(1893456000000)})
	if err != nil {
		t.Fatal(err)
	}
	b = pl.body
	if b["orderType"] != otLimit || b["limitPrice"] != 1.12346 || b["volume"] != int64(500000) || b["stopLoss"] != 1.13 ||
		b["takeProfit"] != 1.1 || b["timeInForce"] != tifGTD || b["expirationTimestamp"] != int64(1893456000000) || pl.market {
		t.Fatalf("limit body %v", b)
	}
	pl, err = plan("stop_market", "buy", 1000, 0, map[string]interface{}{banexg.ParamTriggerPrice: 1.2})
	if err != nil || pl.body["orderType"] != otStop || pl.body["stopPrice"] != 1.2 {
		t.Fatalf("%v %v", err, pl)
	}
	// stop-limit: limit 20 points (1 point = 1e-5) above the stop
	pl, err = plan("stop_limit", "buy", 1000, 1.2002, map[string]interface{}{banexg.ParamTriggerPrice: 1.2})
	if err != nil || pl.body["orderType"] != otStopLimit || pl.body["slippageInPoints"] != int64(20) || pl.body["stopPrice"] != 1.2 {
		t.Fatalf("%v %v", err, pl)
	}
	pl, err = plan("market", "buy", 1000, 1.1, map[string]interface{}{ParamSlippageInPoints: 25, banexg.ParamTimeInForce: "IOC"})
	if err != nil || pl.body["orderType"] != otMarketRange || pl.body["baseSlippagePrice"] != 1.1 || pl.body["slippageInPoints"] != int64(25) ||
		pl.body["timeInForce"] != tifIOC {
		t.Fatalf("%v %v", err, pl)
	}
	pl, err = exg.planOrder(m, "limit", "sell", 1000, 1.2, 501, false, map[string]interface{}{})
	if err != nil || pl.body["positionId"] != int64(501) {
		t.Fatalf("%v %v", err, pl)
	}
	bad := []struct {
		typ, side string
		amount    float64
		price     float64
		args      map[string]interface{}
	}{
		{"limit", "buy", 1000, 0, nil},    // price required
		{"limit", "buy", 10, 1.1, nil},    // below the volume step
		{"limit", "hold", 1000, 1.1, nil}, // side
		{"limit", "buy", 1000, 1.1, map[string]interface{}{banexg.ParamPostOnly: true}}, // post only
		{"limit_maker", "buy", 1000, 1.1, nil},
		{"trailing_stop_market", "buy", 1000, 1.1, nil},
		{"market", "buy", 1000, 0, map[string]interface{}{banexg.ParamTimeInForce: "GTC"}},  // market accepts IOC/FOK
		{"limit", "buy", 1000, 1.1, map[string]interface{}{banexg.ParamTimeInForce: "GTD"}}, // GTD needs a date
		{"stop_limit", "buy", 1000, 0, nil},
		{"limit", "buy", 1000, 1.1, map[string]interface{}{banexg.ParamTrailing: true}}, // trailing needs a stop loss
	}
	for i, c := range bad {
		if _, err := plan(c.typ, c.side, c.amount, c.price, c.args); err == nil {
			t.Fatalf("case %d should fail: %+v", i, c)
		}
	}
	if _, err := exg.planOrder(m, "limit", "sell", 1000, 1.2, 0, true, map[string]interface{}{}); err == nil {
		t.Fatal("reduceOnly limit without positionId should fail")
	}
}

func execEvent(typ int, order, deal, pos string) string {
	parts := []string{`"ctidTraderAccountId":42`, `"executionType":` + itoa(int64(typ))}
	if order != "" {
		parts = append(parts, `"order":`+order)
	}
	if deal != "" {
		parts = append(parts, `"deal":`+deal)
	}
	if pos != "" {
		parts = append(parts, `"position":`+pos)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

const (
	orderAccepted = `{"orderId":800,"tradeData":{"symbolId":1,"volume":1000000,"tradeSide":1,"openTimestamp":1700000000000},"orderType":1,"orderStatus":1,"clientOrderId":"my1","utcLastUpdateTimestamp":1700000000100}`
	orderFilled   = `{"orderId":800,"tradeData":{"symbolId":1,"volume":1000000,"tradeSide":1,"openTimestamp":1700000000000},"orderType":1,"orderStatus":2,"executedVolume":1000000,"executionPrice":1.10012,"clientOrderId":"my1","utcLastUpdateTimestamp":1700000000400,"positionId":501}`
	dealFilled    = `{"dealId":9001,"orderId":800,"positionId":501,"volume":1000000,"filledVolume":1000000,"symbolId":1,"executionTimestamp":1700000000400,"executionPrice":1.10012,"tradeSide":1,"dealStatus":2,"commission":-350,"moneyDigits":2}`
	posOpen       = `{"positionId":501,"tradeData":{"symbolId":1,"volume":1000000,"tradeSide":1,"openTimestamp":1700000000400},"positionStatus":1,"swap":0,"price":1.10012,"usedMargin":11000,"moneyDigits":2}`
)

// A market order is answered by ACCEPTED (with the request id) then FILLED (found through the order id when the
// server leaves the request id out); the stop loss/take profit is attached to the new position afterwards.
func TestCreateMarketOrderWithProtection(t *testing.T) {
	f := newFake(t)
	f.routes[ptNewOrderReq] = func(req Frame) []Frame {
		return []Frame{resp(ptExecEvent, req.ClientMsgID, json.RawMessage(execEvent(exOrderAccepted, orderAccepted, "", ""))),
			resp(ptExecEvent, "", json.RawMessage(execEvent(exOrderFilled, orderFilled, dealFilled, posOpen)))}
	}
	f.routes[ptAmendSLTPReq] = func(req Frame) []Frame {
		return []Frame{resp(ptExecEvent, req.ClientMsgID, json.RawMessage(execEvent(exOrderReplaced, "", "", posOpen)))}
	}
	exg := newExg(t, f, nil)
	od, err := exg.CreateOrder("EUR/USD", "market", "buy", 10000, 0, map[string]interface{}{
		banexg.ParamStopLossPrice: 1.095, banexg.ParamTakeProfitPrice: 1.12, banexg.ParamTrailing: true, banexg.ParamClientOrderId: "my1"})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "800" || od.Status != banexg.OdStatusFilled || od.Filled != 10000 || od.Average != 1.10012 || od.Side != banexg.OdSideBuy ||
		od.Type != banexg.OdTypeMarket || od.Symbol != "EUR/USD" || od.ClientOrderID != "my1" || od.StopLossPrice != 1.095 ||
		od.Fee == nil || od.Fee.Cost != 3.5 || od.Fee.Currency != "USD" || od.Info.Map()["positionId"] != int64(501) {
		t.Fatalf("%+v fee=%+v", od, od.Fee)
	}
	nb := f.body(t, ptNewOrderReq, 0)
	if nb["volume"] != float64(1000000) || nb["orderType"] != float64(1) || nb["tradeSide"] != float64(1) || nb["stopLoss"] != nil || nb["ctidTraderAccountId"] != float64(42) {
		t.Fatalf("%v", nb)
	}
	ab := f.body(t, ptAmendSLTPReq, 0)
	if ab["positionId"] != float64(501) || ab["stopLoss"] != 1.095 || ab["takeProfit"] != 1.12 || ab["trailingStopLoss"] != true {
		t.Fatalf("%v", ab)
	}
}

func TestOrderRejectedAndUnknown(t *testing.T) {
	f := newFake(t)
	f.routes[ptNewOrderReq] = func(req Frame) []Frame {
		ev := `{"ctidTraderAccountId":42,"executionType":7,"errorCode":"MARKET_CLOSED"}`
		return []Frame{resp(ptExecEvent, req.ClientMsgID, json.RawMessage(ev))}
	}
	f.routes[ptCancelReq] = func(req Frame) []Frame {
		return []Frame{errFrame(req.ClientMsgID, "ORDER_NOT_FOUND")}
	}
	exg := newExg(t, f, nil)
	_, err := exg.CreateOrder("EUR/USD", "market", "buy", 1000, 0, nil)
	if err == nil || err.Code != errs.CodeMarketUnavailable {
		t.Fatalf("%v", err)
	}
	if _, err = exg.CancelOrder("999", "EUR/USD", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("%v", err)
	}
	if _, err = exg.CancelOrder("abc", "EUR/USD", nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("%v", err)
	}
	f.routes[ptNewOrderReq] = func(req Frame) []Frame { return nil } // never answered
	s, _ := exg.sessOf(nil)
	s.timeout = 100 * time.Millisecond
	if _, err = exg.CreateOrder("EUR/USD", "market", "buy", 1000, 0, nil); err == nil || err.Code != errs.CodeExecutionUnknown {
		t.Fatalf("%v", err)
	}
}

// reduceOnly market without a position id closes the opposite positions oldest first; with a position id only that one.
func TestCloseOrders(t *testing.T) {
	f := newFake(t)
	n := 0
	f.routes[ptCloseReq] = func(req Frame) []Frame {
		var b struct{ PositionID, Volume int64 }
		_ = json.Unmarshal(req.Payload, &b)
		n++
		id := int64(900 + n)
		od := `{"orderId":` + itoa(id) + `,"tradeData":{"symbolId":1,"volume":` + itoa(b.Volume) + `,"tradeSide":2},"orderType":1,"orderStatus":2,"executedVolume":` + itoa(b.Volume) +
			`,"executionPrice":1.2,"closingOrder":true,"positionId":` + itoa(b.PositionID) + `}`
		return []Frame{resp(ptExecEvent, req.ClientMsgID, json.RawMessage(execEvent(exOrderFilled, od, "", "")))}
	}
	exg := newExg(t, f, nil)
	// positions 501 (3000 long, older) and 502 (2000 long): selling 4000 closes 501 fully and 1000 of 502 (500 < 501 by time)
	od, err := exg.CreateOrder("EUR/USD", "market", "sell", 4000, 0, map[string]interface{}{banexg.ParamReduceOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	b0, b1 := f.body(t, ptCloseReq, 0), f.body(t, ptCloseReq, 1)
	if b0["positionId"] != float64(501) || b0["volume"] != float64(300000) || b1["positionId"] != float64(502) || b1["volume"] != float64(100000) {
		t.Fatalf("%v %v", b0, b1)
	}
	if od.Filled != 4000 || od.Amount != 4000 || od.Status != banexg.OdStatusFilled || od.Average != 1.2 || !od.ReduceOnly || od.ID != "901" {
		t.Fatalf("%+v", od)
	}
	// explicit position, partial
	if _, err = exg.CreateOrder("EUR/USD", "market", "sell", 1000, 0, map[string]interface{}{banexg.ParamPositionId: 502}); err != nil {
		t.Fatal(err)
	}
	if b := f.body(t, ptCloseReq, 2); b["positionId"] != float64(502) || b["volume"] != float64(100000) {
		t.Fatalf("%v", b)
	}
	// amount <= 0 closes everything on that side; a buy only closes shorts (503)
	if _, err = exg.CreateOrder("EUR/USD", "market", "buy", 0, 0, map[string]interface{}{banexg.ParamReduceOnly: true}); err != nil {
		t.Fatal(err)
	}
	if b := f.body(t, ptCloseReq, 3); b["positionId"] != float64(503) || b["volume"] != float64(100000) {
		t.Fatalf("%v", b)
	}
	// wrong side for the position
	if _, err = exg.CreateOrder("EUR/USD", "market", "buy", 1000, 0, map[string]interface{}{banexg.ParamPositionId: 501}); err == nil || err.Code != errs.CodeReduceOnlyRejected {
		t.Fatalf("%v", err)
	}
}

func TestProtectOrderAndEdit(t *testing.T) {
	f := newFake(t)
	f.routes[ptAmendSLTPReq] = func(req Frame) []Frame {
		return []Frame{resp(ptExecEvent, req.ClientMsgID, json.RawMessage(execEvent(exOrderReplaced, "", "", posOpen)))}
	}
	f.routes[ptOrderDetails] = json.RawMessage(`{"order":` + `{"orderId":700,"tradeData":{"symbolId":1,"volume":100000,"tradeSide":1},"orderType":2,"orderStatus":1,"limitPrice":1.05}` + `}`)
	f.routes[ptAmendOrderReq] = func(req Frame) []Frame {
		od := `{"orderId":700,"tradeData":{"symbolId":1,"volume":200000,"tradeSide":1},"orderType":2,"orderStatus":1,"limitPrice":1.06,"timeInForce":2}`
		return []Frame{resp(ptExecEvent, req.ClientMsgID, json.RawMessage(execEvent(exOrderReplaced, od, "", "")))}
	}
	exg := newExg(t, f, nil)
	od, err := exg.CreateOrder("EUR/USD", "take_profit_market", "sell", 0, 1.15, map[string]interface{}{banexg.ParamPositionId: 501})
	if err != nil {
		t.Fatal(err)
	}
	ab := f.body(t, ptAmendSLTPReq, 0) // the stop loss 1.09 of the position is kept
	if ab["positionId"] != float64(501) || ab["takeProfit"] != 1.15 || ab["stopLoss"] != 1.09 || od.Type != banexg.OdTypeTakeProfitMarket || od.TakeProfitPrice != 1.15 || od.Side != banexg.OdSideSell {
		t.Fatalf("%v %+v", ab, od)
	}
	if _, err = exg.CreateOrder("EUR/USD", "take_profit_market", "sell", 0, 1.0, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("%v", err)
	}
	ed, err := exg.EditOrder("EUR/USD", "700", "", 2000, 1.06, nil)
	if err != nil {
		t.Fatal(err)
	}
	eb := f.body(t, ptAmendOrderReq, 0)
	if eb["orderId"] != float64(700) || eb["volume"] != float64(200000) || eb["limitPrice"] != 1.06 || eb["stopPrice"] != nil ||
		ed.Price != 1.06 || ed.Amount != 2000 || ed.TimeInForce != banexg.TimeInForceGTC || ed.Type != banexg.OdTypeLimit {
		t.Fatalf("%v %+v", eb, ed)
	}
}

// A read-only (NoTrade) account must not send create, edit or cancel requests.
func TestReadOnlyAccountBlocksTrading(t *testing.T) {
	f := newFake(t)
	f.routes[ptOrderDetails] = json.RawMessage(`{"order":{"orderId":700,"tradeData":{"symbolId":1,"volume":100000,"tradeSide":1},"orderType":2,"orderStatus":1,"limitPrice":1.05}}`)
	exg := newExg(t, f, map[string]interface{}{banexg.OptNoTrade: true})
	check := func(what string, err *errs.Error) {
		t.Helper()
		if err == nil || err.Code != errs.CodeNoTrade {
			t.Fatalf("%s: want NoTrade, got %v", what, err)
		}
	}
	_, err := exg.CreateOrder("EUR/USD", "market", "buy", 10000, 0, nil)
	check("create", err)
	_, err = exg.EditOrder("EUR/USD", "700", "", 2000, 1.06, nil)
	check("edit", err)
	_, err = exg.CancelOrder("700", "EUR/USD", nil)
	check("cancel", err)
	for _, typ := range []int{ptNewOrderReq, ptAmendOrderReq, ptCancelReq, ptCloseReq, ptAmendSLTPReq} {
		if n := len(f.requests(typ)); n != 0 {
			t.Fatalf("request type %d sent %d times", typ, n)
		}
	}
}

func TestAccountQueries(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := bal.Assets["USD"]
	// balance 10000.00, unrealized 14.00-1.20-0.20=12.60, margin 11+7+4=22
	if a == nil || !near(a.Total, 10012.6) || !near(a.Used, 22) || !near(a.Free, 9990.6) || !near(a.UPol, 12.6) ||
		!near(a.Equity, 10012.6) || !near(a.Margin, 22) || !near(a.MarginFree, 9990.6) {
		t.Fatalf("%+v", a)
	}
	pos, err := exg.FetchPositions([]string{"EUR/USD"}, nil)
	if err != nil || len(pos) != 3 {
		t.Fatalf("%v %v", err, pos)
	}
	p := pos[0]
	if p.ID != "501" || p.Side != banexg.PosSideLong || p.Contracts != 3000 || p.EntryPrice != 1.1 || !near(p.UnrealizedPnl, 14) || !p.Hedged ||
		p.Leverage != 100 || !near(p.InitialMargin, 11) || pos[2].Side != banexg.PosSideShort ||
		p.StopLossPrice != 1.09 || p.TakeProfitPrice != 1.2 || p.OpenTime != 1700000000000 || pos[1].StopLossPrice != 0 {
		t.Fatalf("%+v", p)
	}
	ods, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil || len(ods) != 1 || ods[0].ID != "700" || ods[0].Type != banexg.OdTypeLimit || ods[0].Price != 1.05 || ods[0].Amount != 1000 ||
		ods[0].Status != banexg.OdStatusOpen || ods[0].ClientOrderID != "c1" || ods[0].ExpireTime != 1893456000000 {
		t.Fatalf("%v %+v", err, ods)
	}
	mts, err := exg.FetchMyTrades("EUR/USD", 0, 0, nil)
	if err != nil || len(mts) != 2 {
		t.Fatalf("%v %v", err, mts)
	}
	if mts[0].ID != "9001" || mts[1].ID != "9002" { // ascending
		t.Fatalf("order %s %s", mts[0].ID, mts[1].ID)
	}
	open, closing := mts[0], mts[1]
	if open.Side != banexg.OdSideBuy || open.PosSide != banexg.PosSideLong || open.ReduceOnly || open.Amount != 3000 || open.Fee.Cost != 10.5 || open.Fee.Currency != "USD" {
		t.Fatalf("%+v", open)
	}
	if closing.Side != banexg.OdSideSell || closing.PosSide != banexg.PosSideLong || !closing.ReduceOnly || closing.Price != 1.105 || closing.Timestamp != 1700000900500 || closing.Order != "801" {
		t.Fatalf("%+v", closing)
	}
	if db := f.body(t, ptDealListReq, 0); db["maxRows"] != float64(1000) || db["toTimestamp"] == nil || db["fromTimestamp"] == nil {
		t.Fatalf("%v", db)
	}
}

func near(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }

func TestFetchOHLCV(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	ks, err := exg.FetchOHLCV("EUR/USD", "1h", 1700000000000, 0, map[string]interface{}{banexg.ParamUntil: int64(1700010000000)})
	if err != nil || len(ks) != 2 {
		t.Fatalf("%v %v", err, ks)
	}
	k := ks[0]
	if k.Time != 28333320*60000 || k.Low != 1.1 || k.Open != 1.1005 || k.Close != 1.101 || k.High != 1.102 || k.Volume != 1200 || ks[0].Time >= ks[1].Time {
		t.Fatalf("%+v", k)
	}
	b := f.body(t, ptTrendbarsReq, 0)
	if b["period"] != float64(9) || b["symbolId"] != float64(1) || b["fromTimestamp"] != float64(1700000000000) || b["toTimestamp"] != float64(1700010000000) || b["count"] != nil {
		t.Fatalf("%v", b)
	}
	ks, err = exg.FetchOHLCV("EUR/USD", "1h", 0, 1, nil)
	if err != nil || len(ks) != 1 || ks[0].Time != 28333380*60000 { // newest
		t.Fatalf("%v %v", err, ks)
	}
	if b = f.body(t, ptTrendbarsReq, 1); b["count"] == nil || b["fromTimestamp"] != nil {
		t.Fatalf("%v", b)
	}
	if _, err = exg.FetchOHLCV("EUR/USD", "7m", 0, 1, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("%v", err)
	}
}

func TestTickerAndSwapRates(t *testing.T) {
	f := newFake(t)
	subscribed := 0
	f.routes[ptSubSpotsReq] = func(req Frame) []Frame {
		subscribed++
		out := []Frame{resp(resOf(ptSubSpotsReq), req.ClientMsgID, json.RawMessage(`{}`))}
		// spot events carry one side only: ask follows bid
		out = append(out, Frame{PayloadType: ptSpotEvent, Payload: json.RawMessage(`{"symbolId":1,"bid":110000,"timestamp":1700000000000}`)},
			Frame{PayloadType: ptSpotEvent, Payload: json.RawMessage(`{"symbolId":1,"ask":110020,"sessionClose":109000,"timestamp":1700000000500}`)})
		return out
	}
	exg := newExg(t, f, nil)
	tk, err := exg.FetchTicker("EUR/USD", nil)
	if err != nil || tk.Bid != 1.1 || tk.Ask != 1.1002 || tk.TimeStamp != 1700000000500 || tk.PreviousClose != 1.09 || !near(tk.Last, 1.1001) ||
		!near(tk.Change, 1.1001-1.09) || !near(tk.Percentage, (1.1001-1.09)/1.09*100) {
		t.Fatalf("%v %+v", err, tk)
	}
	if n := len(f.requests(ptUnsubSpotsReq)); n != 1 { // the temporary subscription is released
		t.Fatalf("unsub %d", n)
	}
	ob, err := exg.FetchOrderBook("EUR/USD", 5, nil)
	if err != nil || ob.Bids.Price[0] != 1.1 || ob.Asks.Price[0] != 1.1002 {
		t.Fatalf("%v %+v", err, ob)
	}
	rates, err := exg.FetchSwapRates([]string{"EUR/USD", "XAU/USD"}, nil)
	if err != nil || len(rates) != 2 {
		t.Fatalf("%v %v", err, rates)
	}
	// EUR/USD: pips swap -5.2 and 1.1 per day, pip 1e-4, price 1.1001 -> x*1e-4*365/1.1001
	wantLong := -5.2 * 1e-4 * 365 / 1.1001
	if !near(rates[0].Long, wantLong) || !near(rates[0].Short, 1.1*1e-4*365/1.1001) {
		t.Fatalf("%+v want %v", rates[0], wantLong)
	}
	// XAU/USD: percentage swap, annual percent / 100
	if !near(rates[1].Long, -0.035) || !near(rates[1].Short, 0.005) {
		t.Fatalf("%+v", rates[1])
	}
}

func TestWatchOrderBooksAndKlines(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	books, err := exg.WatchOrderBooks([]string{"EUR/USD"}, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := f.body(t, ptSubSpotsReq, 0); len(b["symbolId"].([]interface{})) != 1 || len(f.requests(ptSubDepthReq)) != 1 {
		t.Fatalf("%v", b)
	}
	klines, err := exg.WatchOHLCVs([][2]string{{"EUR/USD", "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := f.body(t, ptSubBarsReq, 0); b["period"] != float64(1) || b["symbolId"] != float64(1) {
		t.Fatalf("%v", b)
	}
	// depth quotes: ids 1,2 bids; 3,4 asks; then 2 is replaced and 3 deleted; limit 2 levels
	f.push(ptDepthEvent, `{"symbolId":1,"newQuotes":[{"id":1,"size":100000,"bid":109990},{"id":2,"size":200000,"bid":109980},{"id":3,"size":300000,"ask":110010},{"id":4,"size":50000,"ask":110030},{"id":5,"size":10,"bid":109970}]}`)
	var ob *banexg.OrderBook
	select {
	case ob = <-books:
	case <-time.After(2 * time.Second):
		t.Fatal("no book")
	}
	if ob.Symbol != "EUR/USD" || len(ob.Bids.Price) != 2 || ob.Bids.Price[0] != 1.0999 || ob.Bids.Size[0] != 1000 || ob.Asks.Price[0] != 1.1001 || ob.Asks.Size[0] != 3000 || ob.Asks.Price[1] != 1.1003 {
		t.Fatalf("%+v %+v %+v", ob, ob.Bids, ob.Asks)
	}
	f.push(ptDepthEvent, `{"symbolId":1,"newQuotes":[{"id":2,"size":1,"bid":109995}],"deletedQuotes":[3]}`)
	ob = <-books
	if ob.Bids.Price[0] != 1.09995 || ob.Asks.Price[0] != 1.1003 || len(ob.Asks.Price) != 1 {
		t.Fatalf("%+v %+v", ob.Bids, ob.Asks)
	}
	// a spot event with a live trendbar
	f.push(ptSpotEvent, `{"symbolId":1,"bid":110000,"ask":110020,"trendbar":[{"volume":7,"period":1,"low":109900,"deltaOpen":20,"deltaClose":90,"deltaHigh":120,"utcTimestampInMinutes":28333320},{"volume":1,"period":9,"low":1,"utcTimestampInMinutes":1}]}`)
	select {
	case k := <-klines:
		if k.Symbol != "EUR/USD" || k.TimeFrame != "1m" || k.Time != 28333320*60000 || k.Open != 1.0992 || k.Close != 1.0999 || k.High != 1.1002 || k.Volume != 7 {
			t.Fatalf("%+v", k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no kline")
	}
	if err = exg.UnWatchOrderBooks([]string{"EUR/USD"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.requests(ptUnsubDepthReq)) != 1 {
		t.Fatal("depth not unsubscribed")
	}
}

func TestWatchMyTradesBalancePositions(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	trades, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	bals, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	poss, err := exg.WatchPositions(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range []interface{}{bals, poss} { // initial snapshots
		switch c := ch.(type) {
		case chan *banexg.Balances:
			if b := <-c; b.Assets["USD"] == nil {
				t.Fatal("balance")
			}
		case chan []*banexg.Position:
			if p := <-c; len(p) != 3 {
				t.Fatal("positions")
			}
		}
	}
	f.push(ptExecEvent, execEvent(exPartialFill, orderFilled, dealFilled, posOpen))
	select {
	case mt := <-trades:
		if mt.ID != "9001" || mt.Symbol != "EUR/USD" || mt.Side != banexg.OdSideBuy || mt.Price != 1.10012 || mt.Amount != 10000 || mt.Order != "800" ||
			mt.ClientID != "my1" || mt.Type != banexg.OdTypeMarket || mt.Fee.Cost != 3.5 || mt.Fee.Currency != "USD" || mt.Filled != 10000 {
			t.Fatalf("%+v", mt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no trade")
	}
	select {
	case <-bals:
	case <-time.After(2 * time.Second):
		t.Fatal("no balance push")
	}
	select {
	case <-poss:
	case <-time.After(2 * time.Second):
		t.Fatal("no positions push")
	}
}

// After the connection drops, a watching session reconnects, authenticates again and restores its subscriptions.
func TestReconnectRestoresSubscriptions(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	if _, err := exg.WatchOrderBooks([]string{"EUR/USD"}, 0, nil); err != nil {
		t.Fatal(err)
	}
	f.ws.Drop(t)
	wait(t, func() bool { return len(f.requests(ptSubSpotsReq)) >= 2 && len(f.requests(ptSubDepthReq)) >= 2 })
	if n := len(f.requests(ptAccountAuth)); n != 2 {
		t.Fatalf("account auth %d", n)
	}
}

func TestSessionEndedByServerReconnects(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	if _, err := exg.WatchMyTrades(nil); err != nil {
		t.Fatal(err)
	}
	f.push(ptTokenInvalid, `{"ctidTraderAccountIds":[42],"reason":"expired"}`)
	wait(t, func() bool { return len(f.requests(ptAccountAuth)) >= 2 })
}

func TestCalendar(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	// Mon 2025-12-22 .. Fri 2025-12-26: sessions Mon 00:00 - Fri 22:00 UTC, except the holiday Thu 25th
	start := time.Date(2025, 12, 21, 0, 0, 0, 0, time.UTC).UnixMilli()
	end := time.Date(2025, 12, 29, 0, 0, 0, 0, time.UTC).UnixMilli()
	days, err := exg.FetchCalendar("EUR/USD", start, end, nil)
	if err != nil {
		t.Fatal(err)
	}
	// the multi-day interval is cut at every midnight: each date it trades on is a trading day, the holiday is not
	want := []string{"2025-12-22", "2025-12-23", "2025-12-24", "2025-12-26", "2025-12-29"} // the end date is included
	if len(days) != len(want) {
		t.Fatalf("days %+v", days)
	}
	if err := banexg.CheckCalendar(days, time.UTC); err != nil {
		t.Fatal(err)
	}
	for i, d := range days {
		day, _ := time.Parse(time.DateOnly, want[i])
		end := day.AddDate(0, 0, 1)
		if want[i] == "2025-12-26" {
			end = day.Add(22 * time.Hour)
		}
		if d.Date != want[i] || len(d.Sessions) != 1 || d.Sessions[0].Kind != banexg.SessionRegular ||
			d.Sessions[0].Start != day.UnixMilli() || d.Sessions[0].End != end.UnixMilli() {
			t.Fatalf("day %s: %+v %+v", want[i], d, d.Sessions[0])
		}
	}
	// the range is by date, both ends included
	mid := time.Date(2025, 12, 23, 15, 0, 0, 0, time.UTC).UnixMilli()
	if one, err := exg.FetchCalendar("EUR/USD", mid, mid, nil); err != nil || len(one) != 1 || one[0].Date != "2025-12-23" ||
		one[0].Sessions[0].End-one[0].Sessions[0].Start != 86400000 {
		t.Fatalf("single date: %v %+v", err, one)
	}
	if _, err = exg.FetchCalendar("XNAS", start, end, nil); err == nil {
		t.Fatal("an exchange code is not served")
	}
	if _, err = exg.FetchCalendar("XXX/YYY", start, end, nil); err == nil {
		t.Fatal("unknown symbol")
	}
}

func TestReplayWsMsg(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	exg.WsDecoder = nil
	trades, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	frame, _ := json.Marshal(Frame{PayloadType: ptExecEvent, Payload: json.RawMessage(execEvent(exOrderFilled, orderFilled, dealFilled, posOpen))})
	raw, _ := json.Marshal([]string{"default", string(frame)})
	if err := exg.WsReplayFn["wsMsg"](&banexg.WsLog{Name: "wsMsg", Content: string(raw)}); err != nil {
		t.Fatal(err)
	}
	select {
	case mt := <-trades:
		if mt.ID != "9001" {
			t.Fatalf("%+v", mt)
		}
	case <-time.After(time.Second):
		t.Fatal("no replayed trade")
	}
}

// A protobuf JSON printer writes int64 as strings and enums as names (the shape OpenApiPy's MessageToDict shows
// in the cTrader forum): both must decode.
func TestStringyPayloads(t *testing.T) {
	raw := `{"ctidTraderAccountId":"42","executionType":"ORDER_FILLED","position":{"positionId":"4084654","tradeData":{"symbolId":"1","volume":"300000","tradeSide":"SELL","comment":"123"},"positionStatus":"POSITION_STATUS_OPEN","swap":"0","price":1.1,"usedMargin":"5500"},"order":{"orderId":"9","tradeData":{"symbolId":"1","volume":"300000","tradeSide":"SELL"},"orderType":"MARKET","orderStatus":"ORDER_STATUS_FILLED","executedVolume":"300000","executionPrice":1.1,"clientOrderId":"777"}}`
	var ev ExecEvent
	if err := json.Unmarshal(normalizeNums([]byte(raw)), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.ExecutionType != exOrderFilled || ev.Position.PositionID != 4084654 || ev.Position.TradeData.TradeSide != sideSell ||
		ev.Position.TradeData.Comment != "123" || ev.Order.OrderStatus != osFilled || ev.Order.OrderType != otMarket || ev.Order.ClientOrderID != "777" ||
		ev.Position.UsedMargin != 5500 {
		t.Fatalf("%+v %+v", ev.Position, ev.Order)
	}
	plain := []byte(`{"symbolId":1,"bid":110000}`)
	if string(normalizeNums(plain)) != string(plain) {
		t.Fatal("plain payload must be untouched")
	}
	var d DepthEvent
	if err := json.Unmarshal(normalizeNums([]byte(`{"symbolId":"1","newQuotes":[{"id":"7","size":"100","bid":"109990"}],"deletedQuotes":["3","4"]}`)), &d); err != nil ||
		d.NewQuotes[0].ID != 7 || d.DeletedQuotes[1] != 4 {
		t.Fatalf("%v %+v", err, d)
	}
}

// A netting account has one net position per symbol: its fills report PosSideBoth.
func TestDealPosSideNetting(t *testing.T) {
	e := newExg(t, newFake(t), nil)
	d := &Deal{SymbolID: 1, TradeSide: sideBuy, Volume: 100, FilledVolume: 100, ExecutionPrice: 1.1}
	for hedged, want := range map[bool]string{true: banexg.PosSideLong, false: banexg.PosSideBoth} {
		if got := e.dealToMyTrade(d, nil, &accInfo{hedged: hedged}, nil).PosSide; got != want {
			t.Errorf("hedged=%v PosSide %s want %s", hedged, got, want)
		}
	}
}

func TestScheduleSessions(t *testing.T) {
	const h, d = 3600, 86400
	sym := &Symbol{ScheduleTimeZone: "America/New_York", Schedule: []Interval{
		{StartSecond: 17 * h, EndSecond: d},                // Sun 17:00 - Mon 00:00
		{StartSecond: d, EndSecond: 2*d + 17*h},            // Mon 00:00 - Tue 17:00
		{StartSecond: 2*d + 17*h + 30, EndSecond: 3*d - 1}, // Tue 17:00:30 - 23:59:59
	}}
	got := scheduleSessions(sym)
	want := []banexg.SessionSpec{
		{Kind: banexg.SessionRegular, Days: 1 << time.Sunday, Start: 17 * 60, End: 1440},
		{Kind: banexg.SessionRegular, Days: 1 << time.Monday, Start: 0, End: 1440 + 17*60},
		{Kind: banexg.SessionRegular, Days: 1 << time.Tuesday, Start: 17*60 + 1, End: 1440}, // seconds round to the nearest minute
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sessions %+v", got)
	}
	// Sunday 2026-03-08 is the US DST start: the 17:00 local open is 21:00 UTC (EDT)
	m := &banexg.Market{TimeZone: sym.ScheduleTimeZone, Sessions: got}
	if ss := m.SessionsOn("2026-03-08"); len(ss) != 1 || ss[0].Start != time.Date(2026, 3, 8, 21, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("dst day %+v", ss)
	}
}

func TestMarketSpec(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	mk, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	eur := mk["EUR/USD"]
	if eur.Rules == nil || eur.Rules.ShortSell != banexg.TriYes || mk["XAU/USD"].Rules.ShortSell != banexg.TriNo {
		t.Fatalf("short selling flag: %+v %+v", eur.Rules, mk["XAU/USD"].Rules)
	}
	// commissions of ProtoOASymbol: 30 USD per million USD (the default type) is a fraction of the traded value,
	// 3.5 USD per 100 oz lot an amount per unit, 0.005% of value a fraction; a minimum in another currency is not mapped
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }
	fee := func(sym string) banexg.FeeItem {
		fs := mk[sym].FeeSpec
		if fs == nil || fs.Source != banexg.FeeSourceAccount || len(fs.Items) != 1 || fs.Items[0].Type != banexg.FeeCommission {
			t.Fatalf("%s fee spec: %+v", sym, fs)
		}
		return fs.Items[0]
	}
	if it := fee("EUR/USD"); it.Basis != banexg.FeeBasisNotional || !near(it.Rate, 3e-5) || !near(it.Min, 0.1) || it.Currency != "" {
		t.Fatalf("eur fee %+v", it)
	}
	if it := fee("XAU/USD"); it.Basis != banexg.FeeBasisUnit || !near(it.Rate, 0.035) || !near(it.Min, 1) || it.Currency != "USD" {
		t.Fatalf("xau fee %+v", it)
	}
	if it := fee("EUR/USD#EURUSD.r"); it.Basis != banexg.FeeBasisNotional || !near(it.Rate, 5e-5) || it.Min != 0 {
		t.Fatalf("pct fee %+v", it)
	}
	if feeSpec(&Symbol{}, "USD") != nil || eur.Settle != "USD" || eur.Quote != "USD" {
		t.Fatalf("no rate must stay unknown; settle %q", eur.Settle)
	}
	if eur.Forex == nil || eur.Forex.PipSize != 0.0001 || mk["XAU/USD"].Forex != nil || eur.Status != "" {
		t.Fatalf("eur %+v xau %+v", eur.Forex, mk["XAU/USD"].Forex)
	}
	// the schedule Mon 00:00 - Fri 22:00 UTC is one template starting on Monday
	want := []banexg.SessionSpec{{Kind: banexg.SessionRegular, Days: 1 << time.Monday, Start: 0, End: 4*1440 + 22*60}}
	if eur.TimeZone != "UTC" || !reflect.DeepEqual(eur.Sessions, want) {
		t.Fatalf("sessions %q %+v", eur.TimeZone, eur.Sessions)
	}
}

func TestTradingModeStatus(t *testing.T) {
	for mode, want := range map[int]struct {
		active bool
		status string
	}{tmEnabled: {true, ""}, 1: {false, ""}, 2: {false, ""}, tmCloseOnly: {true, banexg.StatusCloseOnly}} {
		m := buildMarket(&LightSymbol{SymbolID: 1, SymbolName: "X"}, &Symbol{TradingMode: Enum(mode)}, nil, "Forex", &accInfo{ccy: "USD"})
		if m.Active != want.active || m.Status != want.status {
			t.Errorf("mode %d: active=%v status=%q", mode, m.Active, m.Status)
		}
	}
}

// A connection lost after the order left leaves its outcome unknown, and canonical slippage / triggerBy translate.
func TestOrderOutcomeAndCanonicalOptions(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	mk, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	pl, err := exg.planOrder(mk["EUR/USD"], "market", "buy", 1000, 1.1, 0, false, map[string]interface{}{banexg.ParamSlippage: 0.001})
	if err != nil || pl.body["slippageInPoints"] != int64(110) {
		t.Fatalf("%v %v", err, pl)
	}
	pl, err = exg.planOrder(mk["EUR/USD"], "stop_market", "sell", 1000, 1.1, 0, false, map[string]interface{}{banexg.ParamTriggerBy: banexg.TriggerByAsk})
	if err != nil || pl.body["stopTriggerMethod"] != triggerIn["OPPOSITE"] {
		t.Fatalf("%v %v", err, pl)
	}
	s, _ := exg.sessOf(nil)
	f.routes[ptNewOrderReq] = func(req Frame) []Frame { // the client loses the connection instead of an answer
		s.mu.Lock()
		ws := s.ws
		s.mu.Unlock()
		s.drop(ws)
		return nil
	}
	if _, err = exg.CreateOrder("EUR/USD", "market", "buy", 1000, 0, nil); err == nil || err.Code != errs.CodeExecutionUnknown {
		t.Fatalf("%v", err)
	}
}
