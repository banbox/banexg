package backpack

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Signing vectors were produced with an independent implementation (Node.js crypto, Ed25519 seed 0x00..0x1f).
const (
	testSeed = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	testPub  = "A6EHv/POEL4dcN0Y50vAmWfk1jCbpQ1fHdyGZBJVMbg="
)

var testdata = banexgtest.Fixture

func TestSignVector(t *testing.T) {
	cases := []struct{ payload, sig string }{
		// the order cancel example of the official docs
		{"instruction=orderCancel&orderId=28&symbol=SOL_USDC&timestamp=1614550000000&window=5000",
			"Sc77vaFske3KcPu5l72eDv++Eeho7RHAo/jahOcfayscdDaBSH1OXB+Ha1H+StNt50Xd3CAJ38xps+n/vQS7Cg=="},
		// the batch example of the official docs (two orders, timestamp and window once)
		{"instruction=orderExecute&orderType=Limit&price=141&quantity=12&side=Bid&symbol=SOL_USDC_PERP&instruction=orderExecute&orderType=Limit&price=140&quantity=11&side=Bid&symbol=SOL_USDC_PERP&timestamp=1750793021519&window=5000",
			"/RiVIEmATq6bDKSR8I9tEY3qY/MRt45Y5/Wi4mKYjt3SaqoLFfOiYrYNRddqSXfrcDdY/b0n3duPew5JKrn/CA=="},
		// the private stream subscribe message
		{"instruction=subscribe&timestamp=1614550000000&window=5000",
			"Uf+mBpqN/y/EzT77rzrj7ga4mdvZmzq4XW+Lh+9B0K0wLMFJrInMKcACIpSpVaPNzrFEpPhINxEP2rNI3E92CA=="},
	}
	for _, c := range cases {
		got, err := signMessage(testSeed, c.payload)
		if err != nil || got != c.sig {
			t.Fatalf("sign %q: %v %s", c.payload, err, got)
		}
	}
	key, _ := privateKey(testSeed)
	if base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) != testPub {
		t.Fatal("public key of the seed differs")
	}
	// seed+public key (64 bytes) is accepted and gives the same signature
	full, _ := base64.StdEncoding.DecodeString(testSeed)
	full = append(full, key.Public().(ed25519.PublicKey)...)
	if s1, _ := signMessage(base64.StdEncoding.EncodeToString(full), cases[0].payload); s1 != cases[0].sig {
		t.Fatal("64 byte secret signs differently")
	}
	if _, err := signMessage("not-base64!", "x"); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("bad secret: %v", err)
	}
}

func TestSignPayload(t *testing.T) {
	if got := signPayload("balanceQuery", nil, 1614550000000, 5000); got != "instruction=balanceQuery&timestamp=1614550000000&window=5000" {
		t.Fatal(got)
	}
	got := signPayload("orderQueryAll", map[string]interface{}{
		"symbol": "SOL_USDC", "clientId": uint32(7), "postOnly": true, "reduceOnly": false, "limit": 100, "price": 1.5,
		"marketType": []string{"SPOT", "PERP"}, "nothing": nil, "obj": map[string]interface{}{"a": 1}, "list": []int{1},
	}, 1, 5000)
	want := "instruction=orderQueryAll&clientId=7&limit=100&marketType=SPOT&marketType=PERP&postOnly=true&price=1.5&reduceOnly=false&symbol=SOL_USDC&timestamp=1&window=5000"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

type route func(r *recorded) (int, string)

type recorded = banexgtest.Req

func ok(body string) route { return func(*recorded) (int, string) { return 200, body } }

// stubServer serves the market data of testdata plus the extra "METHOD path" routes and records all requests.
func stubServer(t *testing.T, extra map[string]route) (*Backpack, *[]recorded) {
	t.Helper()
	routes := map[string]route{
		"GET /api/v1/markets":    ok(testdata(t, "markets.json")),
		"GET /api/v1/depth":      ok(testdata(t, "depth.json")),
		"GET /api/v1/klines":     ok(testdata(t, "klines.json")),
		"GET /api/v1/tickers":    ok(testdata(t, "tickers.json")),
		"GET /api/v1/markPrices": ok(testdata(t, "markprices.json")),
	}
	for k, v := range extra {
		routes[k] = v
	}
	srv := banexgtest.NewStub(t, func(r *recorded) banexgtest.Reply {
		if rt, ok := routes[r.Method+" "+r.Path]; ok {
			status, out := rt(r)
			return banexgtest.Reply{status, out}
		}
		return banexgtest.Reply{404, `{"code":"RESOURCE_NOT_FOUND","message":"no stub"}`}
	})
	exg, err := New(map[string]interface{}{banexg.OptApiKey: testPub, banexg.OptApiSecret: testSeed})
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostRest] = srv.URL
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, srv.Log()
}

func lastReq(reqs *[]recorded, method, path string) recorded {
	for i := len(*reqs) - 1; i >= 0; i-- {
		if r := (*reqs)[i]; r.Method == method && r.Path == path {
			return r
		}
	}
	return recorded{}
}

// verifySigned checks the headers of a signed request against its own query or body, with canonicalization
// written independently of signPayload: the signed string must verify with the public API key.
func verifySigned(t *testing.T, r recorded, instruction string) map[string]interface{} {
	t.Helper()
	if r.Path == "" {
		t.Fatal("request not recorded")
	}
	fields := map[string]interface{}{}
	var parts []string
	if r.Method == "GET" {
		for k, vs := range mustQuery(t, r.Query) {
			for _, v := range vs {
				parts = append(parts, k+"="+v)
			}
			fields[k] = vs
		}
	} else if r.Body != "" {
		dec := json.NewDecoder(strings.NewReader(r.Body))
		dec.UseNumber()
		if err := dec.Decode(&fields); err != nil {
			t.Fatal(err)
		}
		for k, v := range fields {
			switch x := v.(type) {
			case string:
				parts = append(parts, k+"="+x)
			case bool:
				parts = append(parts, k+"="+strconv.FormatBool(x))
			case json.Number:
				parts = append(parts, k+"="+x.String())
			}
		}
	}
	sort.Strings(parts) // keys are unique and `=` sorts below every key character used here
	msg := "instruction=" + instruction
	for _, p := range parts {
		msg += "&" + p
	}
	h := r.Header
	msg += "&timestamp=" + h.Get("X-Timestamp") + "&window=" + h.Get("X-Window")
	sig, _ := base64.StdEncoding.DecodeString(h.Get("X-Signature"))
	pub, _ := base64.StdEncoding.DecodeString(h.Get("X-API-Key"))
	if h.Get("X-API-Key") != testPub || !ed25519.Verify(pub, []byte(msg), sig) {
		t.Fatalf("bad signature for %q (headers %v)", msg, h)
	}
	return fields
}

func mustQuery(t *testing.T, raw string) map[string][]string {
	t.Helper()
	m := map[string][]string{}
	for _, kv := range strings.Split(raw, "&") {
		if kv == "" {
			continue
		}
		k, v, _ := strings.Cut(kv, "=")
		m[k] = append(m[k], v)
	}
	return m
}

func TestMarketParsing(t *testing.T) {
	exg, _ := stubServer(t, nil)
	spot, err := exg.GetMarket("SOL/USDC")
	if err != nil {
		t.Fatal(err)
	}
	perp, err := exg.GetMarket("SOL/USDC:USDC")
	if err != nil {
		t.Fatal(err)
	}
	if !spot.Spot || spot.ID != "SOL_USDC" || spot.Precision.Price != 0.01 || spot.Precision.Amount != 0.01 || spot.Limits.Amount.Min != 0.01 || !spot.Active {
		t.Fatalf("spot: %+v %+v", spot, spot.Precision)
	}
	if !perp.Linear || !perp.Contract || perp.ID != "SOL_USDC_PERP" || perp.Settle != "USDC" || perp.ContractSize != 1 || perp.Limits.Leverage.Max != 50 || perp.Limits.Price.Max != 1000 {
		t.Fatalf("perp: %+v %+v", perp, perp.Limits)
	}
	if perp.Maker != 0.0002 || spot.Taker != 0.001 {
		t.Fatalf("fees: %v %v", perp.Maker, spot.Taker)
	}
	if m, err := exg.GetMarket("MU.US/USDC"); err != nil || m.Base != "MU.US" || m.ID != "MU.US_USDC" {
		t.Fatalf("stock market: %v %+v", err, m)
	}
	if got := exg.MarketByID("BTC_USDC_PERP", banexg.MarketLinear); got == nil || got.Symbol != "BTC/USDC:USDC" {
		t.Fatalf("by id: %+v", got)
	}
}

func TestPublicData(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	tks, err := exg.FetchTickers([]string{"SOL/USDC:USDC"}, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || len(tks) != 1 {
		t.Fatalf("tickers: %v %v", err, tks)
	}
	tk := tks[0]
	if tk.Symbol != "SOL/USDC:USDC" || tk.Last <= 0 || tk.Open <= 0 || tk.MarkPrice <= 0 || tk.IndexPrice <= 0 || tk.BaseVolume <= 0 {
		t.Fatalf("ticker: %+v", tk)
	}
	if q := lastReq(reqs, "GET", "/api/v1/tickers").Query; q != "marketType=PERP" {
		t.Fatalf("tickers query: %s", q)
	}
	if tk.PreviousClose != tk.Open {
		t.Fatalf("previous close %v open %v", tk.PreviousClose, tk.Open)
	}
	// the percent is a fraction on the wire (-0.0324 means -3.24%)
	if want := tk.Change / tk.Open * 100; abs(tk.Percentage-want) > 0.01 {
		t.Fatalf("percentage %v want ~%v", tk.Percentage, want)
	}
	// the book is sorted whatever the wire order (bids arrive ascending)
	ob, err := exg.FetchOrderBook("SOL/USDC", 5, nil)
	if err != nil || ob.Bids.Price[0] <= ob.Bids.Price[1] || ob.Asks.Price[0] >= ob.Asks.Price[1] || ob.Bids.Price[0] >= ob.Asks.Price[0] || ob.Nonce != 4848192350 || ob.TimeStamp != 1796703863255 {
		t.Fatalf("book: %v %+v", err, ob)
	}
	if q := lastReq(reqs, "GET", "/api/v1/depth").Query; q != "limit=5&symbol=SOL_USDC" {
		t.Fatalf("depth query: %s", q)
	}
	ks, err := exg.FetchOHLCV("SOL/USDC", "1h", 1700000000000, 3, nil)
	if err != nil || len(ks) != 3 || ks[0].Time <= 0 {
		t.Fatalf("klines: %v %v", err, ks)
	}
	q := mustQuery(t, lastReq(reqs, "GET", "/api/v1/klines").Query)
	if q["startTime"][0] != "1700000000" || q["endTime"][0] != "1700010800" || q["interval"][0] != "1h" || q["symbol"][0] != "SOL_USDC" {
		t.Fatalf("klines query: %v", q)
	}
	if ks[0].Quote <= 0 || ks[0].Volume <= 0 || ks[0].TradeNum <= 0 {
		t.Fatalf("kline: %+v", ks[0])
	}
	if _, err = exg.FetchOHLCV("SOL/USDC", "1M", 0, 10, nil); err != nil {
		t.Fatal(err)
	}
	if iv := mustQuery(t, lastReq(reqs, "GET", "/api/v1/klines").Query)["interval"][0]; iv != "1month" {
		t.Fatalf("monthly interval: %s", iv)
	}
	fr, err := exg.FetchFundingRate("SOL/USDC:USDC", nil)
	if err != nil || fr.MarkPrice <= 0 || fr.NextFundingTimestamp <= 0 || fr.Interval != "1h" {
		t.Fatalf("funding: %v %+v", err, fr)
	}
	if _, err = exg.FetchFundingRate("SOL/USDC", nil); err == nil {
		t.Fatal("spot funding rate must fail")
	}
}

func TestCreateOrderRequests(t *testing.T) {
	resp := `{"id":"555","createdAt":1700000000000,"orderType":"Limit","postOnly":true,"price":"150.5","quantity":"0.25","side":"Bid","status":"New","symbol":"SOL_USDC_PERP","timeInForce":"GTC","clientId":42,"executedQuantity":"0","executedQuoteQuantity":"0"}`
	exg, reqs := stubServer(t, map[string]route{"POST /api/v1/order": ok(resp)})
	od, err := exg.CreateOrder("SOL/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.254, 150.512,
		map[string]interface{}{banexg.ParamPostOnly: true, banexg.ParamClientOrderId: "42", banexg.ParamReduceOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	body := verifySigned(t, lastReq(reqs, "POST", "/api/v1/order"), "orderExecute")
	want := map[string]interface{}{"symbol": "SOL_USDC_PERP", "side": "Bid", "orderType": "Limit", "price": "150.51", "quantity": "0.25",
		"postOnly": true, "reduceOnly": true, "clientId": json.Number("42")}
	for k, v := range want {
		if body[k] != v {
			t.Fatalf("body[%s]=%v(%T) want %v: %v", k, body[k], body[k], v, body)
		}
	}
	if _, has := body["timeInForce"]; has {
		t.Fatalf("no tif expected: %v", body)
	}
	if od.ID != "555" || od.ClientOrderID != "42" || od.Status != banexg.OdStatusOpen || od.Type != banexg.OdTypeLimit || !od.PostOnly || od.Symbol != "SOL/USDC:USDC" || od.Side != banexg.OdSideBuy || od.Amount != 0.25 {
		t.Fatalf("order: %+v", od)
	}
	// market order sized in quote currency, IOC
	if _, err = exg.CreateOrder("SOL/USDC", banexg.OdTypeMarket, banexg.OdSideSell, 0, 0,
		map[string]interface{}{banexg.ParamCost: 25.5, banexg.ParamTimeInForce: "IOC"}); err != nil {
		t.Fatal(err)
	}
	body = verifySigned(t, lastReq(reqs, "POST", "/api/v1/order"), "orderExecute")
	if body["quoteQuantity"] != "25.5" || body["orderType"] != "Market" || body["side"] != "Ask" || body["timeInForce"] != "IOC" || body["quantity"] != nil || body["price"] != nil {
		t.Fatalf("market body: %v", body)
	}
	// conditional order: the quantity is a triggerQuantity
	if _, err = exg.CreateOrder("SOL/USDC:USDC", banexg.OdTypeMarket, banexg.OdSideSell, 1, 0,
		map[string]interface{}{banexg.ParamStopLossPrice: 140.0, banexg.ParamReduceOnly: true, banexg.ParamTriggerBy: banexg.TriggerByMark, "takeProfitTriggerPrice": 180.0}); err != nil {
		t.Fatal(err)
	}
	body = verifySigned(t, lastReq(reqs, "POST", "/api/v1/order"), "orderExecute")
	if body["triggerPrice"] != "140" || body["triggerQuantity"] != "1" || body["quantity"] != nil || body["triggerBy"] != "MarkPrice" || body["takeProfitTriggerPrice"] != "180" {
		t.Fatalf("trigger body: %v", body)
	}
	n := len(*reqs)
	for _, bad := range []struct {
		odType string
		amount float64
		price  float64
		params map[string]interface{}
	}{
		{banexg.OdTypeLimit, 1, 0, nil}, // no price
		{banexg.OdTypeStopMarket, 1, 0, nil},
		{banexg.OdTypeMarket, 1, 0, map[string]interface{}{banexg.ParamPostOnly: true}},
		{banexg.OdTypeLimit, 1, 100, map[string]interface{}{banexg.ParamClientOrderId: "abc"}},
		{banexg.OdTypeLimit, 1, 100, map[string]interface{}{banexg.ParamTimeInForce: "IOC", banexg.ParamPostOnly: true}},
		{banexg.OdTypeMarket, 0, 0, nil},
	} {
		if _, err = exg.CreateOrder("SOL/USDC", bad.odType, banexg.OdSideBuy, bad.amount, bad.price, bad.params); err == nil {
			t.Fatalf("expected failure: %+v", bad)
		}
	}
	if _, err = exg.CreateOrder("SOL/USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100, map[string]interface{}{banexg.ParamReduceOnly: true}); err == nil {
		t.Fatal("reduceOnly on spot must fail")
	}
	if len(*reqs) != n {
		t.Fatal("invalid orders must not reach the exchange")
	}
}

func TestOrderQueries(t *testing.T) {
	exg, reqs := stubServer(t, map[string]route{
		"GET /api/v1/orders":          ok(testdata(t, "order_open.json")),
		"GET /wapi/v1/history/orders": ok(testdata(t, "order_history.json")),
		"DELETE /api/v1/order":        ok(`{"id":"9","orderType":"Limit","price":"1","quantity":"2","side":"Ask","status":"Cancelled","symbol":"SOL_USDC","timeInForce":"GTC","createdAt":1}`),
		"GET /api/v1/order": func(*recorded) (int, string) {
			return 404, `{"code":"RESOURCE_NOT_FOUND","message":"Order not found"}`
		},
		"GET /wapi/v1/history/funding": ok(testdata(t, "funding_history.json")),
		"GET /wapi/v1/history/fills":   ok(testdata(t, "fills.json")),
	})
	open, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil || len(open) != 1 {
		t.Fatalf("open orders: %v %v", err, open)
	}
	verifySigned(t, lastReq(reqs, "GET", "/api/v1/orders"), "orderQueryAll")
	o := open[0]
	if o.Symbol != "ETH/USDC" || o.ClientOrderID != "123456789" || o.Status != banexg.OdStatusOpen || !o.PostOnly || o.Price != 3000 || o.Amount != 0.001 || o.Remaining != 0.001 || o.Timestamp != 1753626206762 {
		t.Fatalf("open order: %+v", o)
	}
	if _, err = exg.FetchOpenOrders("SOL/USDC:USDC", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if q := lastReq(reqs, "GET", "/api/v1/orders").Query; q != "symbol=SOL_USDC_PERP" {
		t.Fatalf("symbol filter: %s", q)
	}
	if _, err = exg.FetchOpenOrders("", 0, 0, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear, banexg.ParamFullSnapshot: true}); err != nil {
		t.Fatal(err)
	}
	if q := lastReq(reqs, "GET", "/api/v1/orders").Query; q != "marketType=PERP" {
		t.Fatalf("market filter: %s", q)
	}
	// history: ascending, the trigger order and the quote-sized market order
	hist, err := exg.FetchOrders("ETH/USDC", 0, 10, nil)
	if err != nil || len(hist) != 2 {
		t.Fatalf("history: %v %v", err, hist)
	}
	verifySigned(t, lastReq(reqs, "GET", "/wapi/v1/history/orders"), "orderHistoryQueryAll")
	mk, trig := hist[0], hist[1]
	if mk.ID != "4227701917" || mk.Type != banexg.OdTypeMarket || mk.Status != banexg.OdStatusFilled || mk.Filled != 0.001 || mk.Amount != 0.001 || mk.Cost != 3.81428 || mk.Remaining != 0 || abs(mk.Average-3814.28) > 1e-9 {
		t.Fatalf("market order: %+v", mk)
	}
	if trig.Status != banexg.OdStatusCanceled || trig.TriggerPrice != 4300 || trig.Amount != 0.001 || trig.Side != banexg.OdSideSell || trig.Timestamp != 1753639540897 {
		t.Fatalf("trigger order: %+v", trig)
	}
	// cancel by client id: only clientId is sent
	if _, err = exg.CancelOrder("", "SOL/USDC", map[string]interface{}{banexg.ParamClientOrderId: "9"}); err != nil {
		t.Fatal(err)
	}
	body := verifySigned(t, lastReq(reqs, "DELETE", "/api/v1/order"), "orderCancel")
	if body["symbol"] != "SOL_USDC" || body["clientId"] != json.Number("9") || body["orderId"] != nil || len(body) != 2 {
		t.Fatalf("cancel body: %v", body)
	}
	// a filled order is no longer on the book: FetchOrder falls back to the history by order id
	od, err := exg.FetchOrder("ETH/USDC", "4227701917", nil)
	if err != nil || od.Status != banexg.OdStatusFilled {
		t.Fatalf("fetch order: %v %+v", err, od)
	}
	if q := mustQuery(t, lastReq(reqs, "GET", "/wapi/v1/history/orders").Query); q["orderId"][0] != "4227701917" || q["symbol"][0] != "ETH_USDC" {
		t.Fatalf("history lookup: %v", q)
	}
	if _, err = exg.FetchOrder("ETH/USDC", "1", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("missing order: %v", err)
	}
	// funding payments as income, ascending
	inc, err := exg.FetchIncomeHistory("", "SOL/USDC:USDC", 0, 10, nil)
	if err != nil || len(inc) != 2 || inc[0].Time >= inc[1].Time || inc[0].Income != 0.01 || inc[1].Income != -0.05 || inc[0].Asset != "USDC" || inc[0].IncomeType != IncomeFunding {
		t.Fatalf("income: %v %+v", err, inc)
	}
	if _, err = exg.FetchIncomeHistory("COMMISSION", "", 0, 0, nil); err == nil {
		t.Fatal("unsupported income type must fail")
	}
	// fills
	trades, err := exg.FetchMyTrades("SOL/USDC:USDC", 1, 0, nil)
	if err != nil || len(trades) != 2 {
		t.Fatalf("fills: %v %v", err, trades)
	}
	if q := mustQuery(t, lastReq(reqs, "GET", "/wapi/v1/history/fills").Query); q["from"][0] != "1" || q["sortDirection"][0] != "Desc" {
		t.Fatalf("fills query: %v", q)
	}
	a, b := trades[0], trades[1]
	if a.ID != "9001" || a.Order != "111" || a.Side != banexg.OdSideBuy || a.Maker || a.Fee.Cost != 0.0015 || a.Fee.Currency != "USDC" || a.Timestamp != 1796637600250 || a.Filled != 0.2 {
		t.Fatalf("fill a: %+v", a)
	}
	if !b.Maker || b.ClientID != "7" || abs(b.Filled-0.5) > 1e-12 || b.Cost != 151*0.3 {
		t.Fatalf("fill b: %+v", b)
	}
}

func TestAccount(t *testing.T) {
	exg, reqs := stubServer(t, map[string]route{
		"GET /api/v1/capital":  ok(testdata(t, "capital.json")),
		"GET /api/v1/position": ok(testdata(t, "position.json")),
	})
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	verifySigned(t, lastReq(reqs, "GET", "/api/v1/capital"), "balanceQuery")
	u := bal.Assets["USDC"]
	if u.Free != 1000.25 || u.Used != 23 || u.Total != 1023.25 || bal.Total["SOL"] != 2 || bal.Free["SOL"] != 1.5 {
		t.Fatalf("balance: %+v %+v", u, bal.Total)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 1 {
		t.Fatalf("positions: %v %v", err, pos)
	}
	verifySigned(t, lastReq(reqs, "GET", "/api/v1/position"), "positionQuery")
	p := pos[0]
	if p.Symbol != "SOL/USDC:USDC" || p.Side != banexg.PosSideShort || p.Contracts != 0.5 || p.Leverage != 50 || p.EntryPrice != 150 || p.Notional != 76 ||
		p.UnrealizedPnl != -1 || p.LiquidationPrice != 120.5 || p.MarginMode != banexg.MarginCross || p.ID != "88" || abs(p.InitialMargin-1.52) > 1e-9 {
		t.Fatalf("position: %+v", p)
	}
	if one, err := exg.FetchPositions([]string{"BTC/USDC:USDC"}, nil); err != nil || len(one) != 0 {
		t.Fatalf("closed position must be skipped: %v %v", err, one)
	}
	if q := lastReq(reqs, "GET", "/api/v1/position").Query; q != "symbol=BTC_USDC_PERP" {
		t.Fatalf("position query: %s", q)
	}
}

func TestErrorMapping(t *testing.T) {
	post := &banexg.Entry{Method: "POST", Risky: true}
	cases := []struct {
		api    *banexg.Entry
		status int
		body   string
		code   int
	}{
		{post, 400, `{"code":"INSUFFICIENT_FUNDS","message":"Insufficient funds"}`, errs.CodeInsufficientFunds},
		{post, 400, `{"code":"INSUFFICIENT_MARGIN","message":"x"}`, errs.CodeInsufficientMargin},
		{post, 401, `{"code":"UNAUTHORIZED","message":"Unauthorized"}`, errs.CodeAccKeyError},
		{post, 400, `{"code":"INVALID_CLIENT_REQUEST","message":"Invalid signature"}`, errs.CodeAccKeyError},
		{post, 400, `{"code":"INVALID_CLIENT_REQUEST","message":"Reduce only order would increase position"}`, errs.CodeReduceOnlyRejected},
		{post, 400, `{"code":"INVALID_CLIENT_REQUEST","message":"Client ID already exists"}`, errs.CodeDuplicateRequest},
		{post, 400, `{"code":"INVALID_MARKET","message":"x"}`, errs.CodeSymbolInvalid},
		{post, 404, `{"code":"RESOURCE_NOT_FOUND","message":"Order not found"}`, errs.CodeOrderNotFound},
		{&banexg.Entry{Method: "GET"}, 504, `{"code":"TIMEOUT","message":"timeout"}`, errs.CodeTimeout},
		{&banexg.Entry{Method: "GET"}, 400, `{"code":"SOMETHING_NEW","message":"x"}`, errs.CodeExchangeError},
	}
	for _, c := range cases {
		if err := mapApiError(c.api, c.status, c.body); err == nil || err.Code != c.code {
			t.Fatalf("%s: %v want code %d", c.body, err, c.code)
		}
	}
	if mapApiError(&banexg.Entry{Method: "GET"}, 502, "bad gateway") != nil {
		t.Fatal("non json errors fall back to the generic HTTP error")
	}
}

func TestClientOrderID(t *testing.T) {
	var e *Backpack
	id := e.BuildClientOrderID("bot-a", 123456, "", true)
	if n, err := clientIdOf(id); err != nil || n == 0 {
		t.Fatalf("not a uint32: %s %v", id, err)
	}
	if got := e.ParseClientOrderID("bot-a", id); got != 123456 {
		t.Fatalf("parse: %d", got)
	}
	if got := e.ParseClientOrderID("other-bot-xyz", id); got != 0 && clientNsByte("other-bot-xyz") != clientNsByte("bot-a") {
		t.Fatalf("namespace mismatch must parse to 0, got %d", got)
	}
	if e.ParseClientOrderID("bot-a", "abc") != 0 {
		t.Fatal("garbage id")
	}
}

func TestPrivateRequiresCredentials(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	req := exg.Sign(exg.Apis[MethodGetCapital], nil)
	if req.Error == nil {
		t.Fatal("signing without credentials must fail")
	}
}

func TestPosSideAndTickerBase(t *testing.T) {
	if posSideOf("BTC_USDC_PERP") != banexg.PosSideBoth || posSideOf("SOL_USDC") != "" {
		t.Fatal("pos side of order market")
	}
	exg, _ := stubServer(t, nil)
	o := parseOrder(exg, &Order{Symbol: "BTC_USDC_PERP"}, nil)
	if o.PositionSide != banexg.PosSideBoth {
		t.Fatalf("order %+v", o)
	}
}
