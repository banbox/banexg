package longbridge

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Vectors computed independently with Python hashlib/hmac from the documented algorithm
// (https://open.longbridge.com/docs/api, "Computing X-Api-Signature").
func TestSignature(t *testing.T) {
	got := signature("secret123", "GET", "/v1/trade/order/today", "status=NewStatus&symbol=700.HK", "tok_abc", "appkey1", "1700000000", nil)
	want := "HMAC-SHA256 SignedHeaders=authorization;x-api-key;x-timestamp, Signature=efd7be483a172abe0f1ade18dc243521468a2554213a58d20518c074303ee861"
	if got != want {
		t.Fatalf("get signature\n got %s\nwant %s", got, want)
	}
	got = signature("secret123", "POST", "/v1/trade/order", "", "tok_abc", "appkey1", "1700000000", []byte(`{"symbol":"700.HK","side":"Buy"}`))
	if !strings.HasSuffix(got, "123741fba20a9407437e2110efc453afd84b6c5735255991e513e984fb6017a4") {
		t.Fatalf("post signature %s", got)
	}
}

func TestSymbols(t *testing.T) {
	cases := [][2]string{{"700.HK", "0700.HK"}, {"5.HK", "0005.HK"}, {"1810.HK", "1810.HK"}, {"AAPL.US", "AAPL.US"},
		{"600519.SH", "600519.SH"}, {"BRK.B.US", "BRK.B.US"}}
	for _, c := range cases {
		if toStd(c[0]) != c[1] || toLB(c[1]) != c[0] {
			t.Fatalf("%v: std=%s lb=%s", c, toStd(c[0]), toLB(c[1]))
		}
	}
}

func TestParseStatic(t *testing.T) {
	m := pbEnc{}.str(1, "700.HK").str(3, "TENCENT").str(6, "SEHK").str(7, "HKD").int(8, 100).str(17, "HKEquity")
	mk := parseStatic(pbDecode(m))
	if mk.Symbol != "0700.HK" || mk.ID != "700.HK" || mk.Base != "0700" || mk.Quote != "HKD" || mk.ExgReal != "XHKG" ||
		mk.Precision.Amount != 1 || mk.Limits.Amount.Min != 100 || mk.Stock == nil || mk.Stock.LotSize != 100 || mk.BoardLot() != 100 || mk.Asset != banexg.AssetStock || mk.Type != banexg.MarketSpot {
		t.Fatalf("%+v", mk)
	}
	us := parseStatic(pbDecode(pbEnc{}.str(1, ".DJI.US").str(7, "USD").str(17, "USDJI")))
	// an index has no listing exchange; it follows the calendar of the market it is quoted in
	if us.Asset != banexg.AssetIndex || us.Symbol != ".DJI.US" || us.Stock != nil || us.ExgReal != "" || us.ListingMIC() != "" || us.CalendarMIC() != "XNYS" {
		t.Fatalf("%+v", us)
	}
}

func TestParseOrders(t *testing.T) {
	raw, _ := os.ReadFile("testdata/today_orders.json")
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil || env.err() != nil {
		t.Fatal(err)
	}
	var list orderList
	if err := json.Unmarshal(env.Data, &list); err != nil {
		t.Fatal(err)
	}
	o1, _ := parseOrder(list.Orders[0])
	if o1.Symbol != "0023.HK" || o1.Status != banexg.OdStatusRejected || o1.Type != banexg.OdTypeLimit || o1.Price != 11.9 ||
		o1.Amount != 200 || o1.Side != "buy" || o1.Timestamp != 1651644897000 || o1.Session != banexg.OrdSessionRegular || o1.ExpireTime != 0 {
		t.Fatalf("%+v", o1)
	}
	o2, _ := parseOrder(list.Orders[1])
	if o2.Status != banexg.OdStatusPartFilled || o2.Filled != 100 || o2.Remaining != 200 || o2.Average != 388 || o2.Cost != 38800 || o2.TimeInForce != "GTC" {
		t.Fatalf("%+v", o2)
	}
}

func testExg(t *testing.T, opts map[string]interface{}) *Longbridge {
	t.Helper()
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	hk, _ := parseStatic(pbDecode(pbEnc{}.str(1, "700.HK").str(6, "SEHK").str(7, "HKD").int(8, 100))), 0
	us := parseStatic(pbDecode(pbEnc{}.str(1, "AAPL.US").str(6, "NASD").str(7, "USD").int(8, 1)))
	exg.Markets = banexg.MarketMap{hk.Symbol: hk, us.Symbol: us}
	exg.MarketsById = banexg.MarketArrMap{hk.ID: {hk}, us.ID: {us}}
	return exg
}

func TestOrderBody(t *testing.T) {
	exg := testExg(t, nil)
	hk, _ := exg.Exchange.GetMarket("0700.HK")
	body, err := exg.orderBody(hk, "limit", "BUY", 200, 388.4, map[string]interface{}{banexg.ParamClientOrderId: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if body["symbol"] != "700.HK" || body["order_type"] != "LO" || body["side"] != "Buy" || body["submitted_quantity"] != "200" ||
		body["submitted_price"] != "388.4" || body["time_in_force"] != "Day" || body["client_request_id"] != "c1" {
		t.Fatalf("%v", body)
	}
	// odd lot needs ODD; ELO and GTD via params
	if _, err = exg.orderBody(hk, "limit", "buy", 150, 388, map[string]interface{}{}); err == nil || err.Code != errs.CodePrecisionViolation {
		t.Fatalf("expected lot violation, got %v", err)
	}
	body, err = exg.orderBody(hk, "limit", "sell", 150, 388, map[string]interface{}{ParamOrderType: "odd"})
	if err != nil || body["order_type"] != "ODD" || body["submitted_quantity"] != "150" {
		t.Fatalf("%v %v", body, err)
	}
	body, err = exg.orderBody(hk, "limit", "buy", 100, 10, map[string]interface{}{ParamOrderType: "ELO", banexg.ParamTimeInForce: "GTD", banexg.ParamGoodTillDate: int64(1798732799000)}) // 2026-12-31 23:59:59 HKT
	if err != nil || body["order_type"] != "ELO" || body["time_in_force"] != "GTD" || body["expire_date"] != "2026-12-31" {
		t.Fatalf("%v %v", body, err)
	}
	if _, err = exg.orderBody(hk, "limit", "buy", 100, 10, map[string]interface{}{banexg.ParamPostOnly: true}); err == nil {
		t.Fatal("postOnly must be rejected")
	}
	if _, err = exg.orderBody(hk, "limit", "buy", 100, 10, map[string]interface{}{banexg.ParamTimeInForce: "IOC"}); err == nil {
		t.Fatal("IOC must be rejected")
	}
	us, _ := exg.Exchange.GetMarket("AAPL.US")
	body, err = exg.orderBody(us, "market", "buy", 0.5, 0, map[string]interface{}{banexg.ParamSession: banexg.OrdSessionExt})
	if err != nil || body["order_type"] != "MO" || body["submitted_quantity"] != "0.5" || body["outside_rth"] != "ANY_TIME" {
		t.Fatalf("%v %v", body, err)
	}
}

func TestOrderParams(t *testing.T) {
	exg := testExg(t, nil)
	us, _ := exg.Exchange.GetMarket("AAPL.US")
	// GoodTillDate is a UTC ms; the expire_date is its date in the market zone (2026-12-31 22:00 UTC is already 2026-12-31 17:00 in New York)
	gtd := int64(1798754400000)
	body, err := exg.orderBody(us, "limit", "buy", 1, 10, map[string]interface{}{banexg.ParamGoodTillDate: gtd, banexg.ParamSession: banexg.OrdSessionNight,
		banexg.ParamTrailingDistance: 1.5, banexg.ParamCallbackRate: 2.0})
	if err != nil || body["time_in_force"] != "GTD" || body["expire_date"] != "2026-12-31" || body["outside_rth"] != "OVERNIGHT" ||
		body["trailing_amount"] != "1.5" || body["trailing_percent"] != "2" {
		t.Fatalf("%v %v", body, err)
	}
	if body, err = exg.orderBody(us, "limit", "buy", 1, 10, map[string]interface{}{}); err != nil || body["outside_rth"] != nil {
		t.Fatalf("regular session sends no outside_rth: %v %v", body, err)
	}
	for _, args := range []map[string]interface{}{{banexg.ParamSession: banexg.OrdSessionAll}, {banexg.ParamTimeInForce: "GTD"},
		{banexg.ParamStopLossPrice: 9.0}, {banexg.ParamPositionId: "x"}} {
		if _, err = exg.orderBody(us, "limit", "buy", 1, 10, args); err == nil {
			t.Fatalf("expected error for %v", args)
		}
	}
	var o Order
	if err := json.Unmarshal([]byte(`{"order_id":"1","symbol":"AAPL.US","order_type":"LO","status":"NewStatus","outside_rth":"ANY_TIME","expire_date":"2026-12-31"}`), &o); err != nil {
		t.Fatal(err)
	}
	od := orderFrom(&o, nil)
	if od.Session != banexg.OrdSessionExt || od.ExpireTime != 1798779600000 { // 2027-01-01 00:00 New York
		t.Fatalf("%+v", od)
	}
}

func TestPositions(t *testing.T) {
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(banexgtest.Fixture(t, "stock.json"))
	})
	exg := testExg(t, map[string]interface{}{"ApiKey": "k", "ApiSecret": "s", "Token": "tok", banexg.OptHosts: map[string]interface{}{HostRest: srv.URL}})
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 3 {
		t.Fatalf("%v %v", err, pos)
	}
	if p := pos[0]; p.Symbol != "0700.HK" || p.Contracts != 650 || p.Frozen != 650 || p.Currency != "HKD" {
		t.Fatalf("%+v", p)
	}
	if p := pos[2]; p.Symbol != "TCEHY.US" || p.Frozen != 0 || p.Currency != "USD" {
		t.Fatalf("%+v", p)
	}
}

func TestTickerStatusAndSessions(t *testing.T) {
	q := func(status int64) *banexg.Ticker {
		return parseQuote(pbDecode(pbEnc{}.str(1, "700.HK").str(2, "338").int(10, status)))
	}
	if q(0).Status != "" || q(1).Status != banexg.StatusSuspended || q(10).Status != banexg.StatusSuspended || q(2).Status != "" {
		t.Fatal("trade status mapping")
	}
	exg := testExg(t, nil)
	// the US template of cmd 8: regular 0930-1600, pre 0400-0930, post 1600-2000, overnight 2000-0400
	period := func(b, e, kind int64) pbEnc { return pbEnc{}.int(1, b).int(2, e).int(3, kind) }
	us := pbEnc{}.str(1, "US").msg(2, period(930, 1600, 0)).msg(2, period(400, 930, 1)).msg(2, period(1600, 2000, 2)).msg(2, period(2000, 400, 3))
	exg.periods = map[string]map[string][]pbMsg{"default": {"US": pbDecode(us).msgs(2)}}
	m := parseStatic(pbDecode(pbEnc{}.str(1, "AAPL.US").str(6, "NASD").str(7, "USD").int(8, 1)))
	exg.addExtSessions("default", []*banexg.Market{m})
	want := []banexg.SessionSpec{{Kind: banexg.SessionRegular, Start: 570, End: 960}, {Kind: banexg.SessionPre, Start: 240, End: 570},
		{Kind: banexg.SessionPost, Start: 960, End: 1200}}
	if len(m.Sessions) != 3 || m.Sessions[0] != want[0] || m.Sessions[1] != want[1] || m.Sessions[2] != want[2] {
		t.Fatalf("%v", m.Sessions)
	}
}

func TestAdjustType(t *testing.T) {
	if v, _ := adjustType(banexg.AdjPre); v != adjustForward {
		t.Fatal("pre")
	}
	if _, err := adjustType(banexg.AdjPost); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatal("post must be unsupported")
	}
}

func TestParseCandlesAndDepth(t *testing.T) {
	resp := pbEnc{}.str(1, "700.HK").
		msg(2, pbEnc{}.str(1, "338").str(2, "336").str(3, "333").str(4, "340").int(5, 1000).str(6, "300000").int(7, 1650384000)).
		msg(2, pbEnc{}.str(1, "1").str(2, "1").str(3, "1").str(4, "1").int(7, 1650384060).int(8, 3)) // overnight dropped
	ks := parseCandles(pbDecode(resp))
	if len(ks) != 1 || ks[0].Open != 336 || ks[0].High != 340 || ks[0].Low != 333 || ks[0].Close != 338 || ks[0].Time != 1650384000000 {
		t.Fatalf("%+v", ks)
	}
	m := pbDecode(pbEnc{}.str(1, "700.HK").
		msg(2, pbEnc{}.int(1, 2).str(2, "335.2").int(3, 400).int(4, 1)).msg(2, pbEnc{}.int(1, 1).str(2, "335.0").int(3, 500).int(4, 1)).
		msg(3, pbEnc{}.int(1, 1).str(2, "334.8").int(3, 69400).int(4, 13)))
	ob := parseDepth("0700.HK", m.msgs(2), m.msgs(3), 0, 1)
	if ob.Asks.Price[0] != 335 || ob.Asks.Size[1] != 400 || ob.Bids.Price[0] != 334.8 {
		t.Fatalf("%+v %+v", ob.Asks, ob.Bids)
	}
}

func TestFillFromPush(t *testing.T) {
	exg := testExg(t, nil)
	push := func(status, exec, share string) *banexg.MyTrade {
		return exg.fillFromPush(json.RawMessage(`{"order_id":"9","symbol":"700.HK","side":"Buy","order_type":"LO","status":"` + status +
			`","submitted_quantity":"300","executed_quantity":"` + exec + `","executed_price":"388","last_share":"` + share + `","last_price":"388.2","updated_at":"1648611352"}`))
	}
	if push("NewStatus", "0", "0") != nil {
		t.Fatal("no fill expected")
	}
	a := push("PartialFilledStatus", "100", "100")
	if a == nil || a.Amount != 100 || a.Price != 388.2 || a.Symbol != "0700.HK" || a.Order != "9" || a.Filled != 100 {
		t.Fatalf("%+v", a)
	}
	b := push("FilledStatus", "300", "200")
	if b == nil || b.Amount != 200 || b.State != banexg.OdStatusFilled {
		t.Fatalf("%+v", b)
	}
	if len(exg.fills) != 0 {
		t.Fatal("fills should be cleaned after terminal status")
	}
}

// TestRestSigned runs a legacy-key request and a token refresh against a local HTTP server.
func TestRestSigned(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		uri := r.Path
		if r.Query != "" {
			uri += "?" + r.Query
		}
		mu.Lock()
		seen = append(seen, r.Method+" "+uri+" auth="+r.Header.Get("Authorization"))
		mu.Unlock()
		if !strings.HasPrefix(r.Header.Get("x-api-signature"), "HMAC-SHA256 SignedHeaders=authorization;x-api-key;x-timestamp, Signature=") ||
			r.Header.Get("x-api-key") != "appkey1" || r.Header.Get("x-dc-region") != "ap" {
			t.Errorf("bad auth headers: %v", r.Header)
		}
		switch r.Path {
		case "/v1/token/refresh":
			return banexgtest.OK(`{"code":0,"message":"","data":{"token":"newtok","expired_at":"2030-01-01T00:00:00.000Z"}}`)
		case "/v1/asset/account":
			if r.Header.Get("Authorization") != "newtok" {
				return banexgtest.Reply{401, `{"code":401003,"message":"token expired"}`}
			}
			return banexgtest.OK(banexgtest.Fixture(t, "account.json"))
		}
		return banexgtest.OK("")
	})
	var cbTok banexg.Token
	exg := testExg(t, map[string]interface{}{
		"ApiKey": "appkey1", "ApiSecret": "secret123", "Token": "oldtok",
		banexg.OptHosts:   map[string]interface{}{HostRest: srv.URL},
		banexg.OptOnToken: func(acc string, tok banexg.Token) { cbTok = tok },
	})
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := bal.Assets["HKD"]; bal.Free["HKD"] != 195902464.37 || bal.Used["USD"] != 28723.76 || a.Equity != 24145.90 || a.BuyingPower != 1759070.12 || bal.Assets["USD"].BuyingPower != 0 {
		t.Fatalf("%+v", bal.Free)
	}
	if cbTok.AccessToken != "newtok" || cbTok.ExpiresAt == 0 {
		t.Fatalf("callback %+v", cbTok)
	}
	if len(seen) != 3 || !strings.HasPrefix(seen[1], "GET /v1/token/refresh?expired_at=") {
		t.Fatalf("requests: %v", seen)
	}
}

// TestGateway drives lbConn against a fake binary gateway: auth, request/response, push, gzip-less framing.
func TestGateway(t *testing.T) {
	srv := banexgtest.NewWs(t, func(ws *banexgtest.WsConn, p []byte) {
		pk, ok := parsePacket(p)
		if !ok || pk.typ != pktRequest {
			t.Errorf("bad request packet %v", p)
			return
		}
		reply := func(status byte, body []byte) {
			out := []byte{pktResponse, pk.cmd}
			out = binary.BigEndian.AppendUint32(out, pk.reqID)
			out = append(out, status, byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
			_ = ws.Binary(append(out, body...))
		}
		switch pk.cmd {
		case cmdAuth:
			if pbDecode(pk.body).str(1) != "otp1" {
				reply(5, pbEnc{}.int(1, 1).str(2, "bad otp"))
				return
			}
			reply(0, pbEnc{}.str(1, "sess"))
		case qcmdQuote:
			reply(0, pbEnc{}.msg(1, pbEnc{}.str(1, "700.HK").str(2, "338").str(3, "334.8").int(7, 1651115955)))
			push := pbEnc{}.str(1, "700.HK").int(2, 1).msg(3, pbEnc{}.str(1, "338").int(2, 100).int(3, 1651115956).int(5, 2))
			out := []byte{pktPush, qcmdPushTrade, byte(len(push) >> 16), byte(len(push) >> 8), byte(len(push))}
			_ = ws.Binary(append(out, push...))
		default:
			reply(3, pbEnc{}.int(1, 301600).str(2, "invalid request"))
		}
	})
	srv.OnConnect = func(_ *banexgtest.WsConn, r *http.Request) {
		if r.URL.RawQuery != "version=1&codec=1&platform=9" {
			t.Errorf("handshake query %q", r.URL.RawQuery)
		}
	}
	exg := testExg(t, nil)
	var gotKey string
	exg.SetOnWsChan(func(key string, out interface{}) { gotKey = key })
	pushed := outChan[*banexg.Trade](exg, chanTrades, nil)
	if gotKey != chanTrades {
		t.Fatalf("SetOnWsChan was not called: %q", gotKey)
	}
	c := &lbConn{url: srv.URL, otp: func() (string, *errs.Error) { return "otp1", nil }}
	c.onPush = func(cmd byte, body []byte) {
		exg.onQuotePush(cmd, body)
	}
	body, err := c.call(qcmdQuote, pbEnc{}.strs(1, "700.HK"))
	if err != nil {
		t.Fatal(err)
	}
	tk := parseQuote(pbDecode(body).msgs(1)[0])
	if tk.Symbol != "0700.HK" || tk.Last != 338 || tk.Change < 3.19 || tk.Change > 3.21 || tk.TimeStamp != 1651115955000 {
		t.Fatalf("%+v", tk)
	}
	select {
	case tr := <-pushed:
		if tr.Symbol != "0700.HK" || tr.Price != 338 || tr.Amount != 100 || tr.Side != banexg.OdSideBuy {
			t.Fatalf("%+v", tr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no push")
	}
	if _, err = c.call(99, nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("expected mapped gateway error, got %v", err)
	}
	c.close()
}

func TestCalendarDays(t *testing.T) {
	period := func(b, e, kind int64) pbMsg { return pbDecode(pbEnc{}.int(1, b).int(2, e).int(3, kind)) }
	us := []pbMsg{period(930, 1600, 0), period(400, 930, 1), period(1600, 2000, 2), period(2000, 400, 3)}
	loc := marketLoc("US")
	// unsorted, one date twice (listed as trading day and as half day)
	days, err := calendarDays("US", loc, us, []string{"20261127", "20261125", "20261127", "bad"}, map[string]bool{"20261127": true})
	if err != nil || len(days) != 2 || days[0].Date != "2026-11-25" || !days[1].HalfDay || days[0].HalfDay {
		t.Fatalf("days: %v %+v", err, days)
	}
	if err = banexg.CheckCalendar(days, loc); err != nil {
		t.Fatal(err)
	}
	if s := days[0].Sessions; len(s) != 3 || s[0].Kind != banexg.SessionPre || s[1].Kind != banexg.SessionRegular || s[2].Kind != banexg.SessionPost ||
		s[1].Start != banexg.ClockMS("2026-11-25", loc, banexg.USOpenMin) {
		t.Fatalf("the overnight session is not listed, the rest is sorted: %+v", s)
	}
	hkLoc := marketLoc("HK")
	hk := []pbMsg{period(930, 1200, 0), period(1300, 1600, 0)}
	days, err = calendarDays("HK", hkLoc, hk, []string{"20261224", "20261223"}, map[string]bool{"20261224": true})
	if err != nil || len(days) != 2 || len(days[0].Sessions) != 2 || len(days[1].Sessions) != 1 || banexg.CheckCalendar(days, hkLoc) != nil {
		t.Fatalf("hk half day: %v %+v", err, days)
	}
}

func TestCalendarRange(t *testing.T) {
	loc := marketLoc("HK")
	now := banexg.ClockMS("2026-12-09", loc, 600)
	// the end earlier in the day than the start must still include the last date
	from, to, ok := calRange(banexg.ClockMS("2026-12-01", loc, 900), banexg.ClockMS("2026-12-05", loc, 1), now, loc)
	if !ok || from.Format(time.DateOnly) != "2026-12-01" || to.Format(time.DateOnly) != "2026-12-05" || from.Hour() != 0 {
		t.Fatalf("range %v %v %v", from, to, ok)
	}
	from, _, ok = calRange(banexg.ClockMS("2020-01-01", loc, 0), banexg.ClockMS("2026-12-05", loc, 0), now, loc)
	if span := calSpan(now, loc); !ok || from.Format(time.DateOnly) != span.From || span.From != "2025-12-09" || span.To != "" {
		t.Fatalf("older dates are cut: %v %+v", from, span)
	}
	if _, _, ok = calRange(banexg.ClockMS("2020-01-01", loc, 0), banexg.ClockMS("2020-02-01", loc, 0), now, loc); ok {
		t.Fatal("a range before the served year is empty")
	}
	if _, err := calMarket("XLON"); err == nil {
		t.Fatal("unknown market must fail")
	}
	var _ banexg.CalendarSpanProvider = (*Longbridge)(nil)
	if cn := parseStatic(pbDecode(pbEnc{}.str(1, "688981.SH").str(6, "SSE").str(7, "CNY").int(8, 200))); cn.Stock.Board != banexg.BoardSTAR {
		t.Fatalf("board %q", cn.Stock.Board)
	}
}
