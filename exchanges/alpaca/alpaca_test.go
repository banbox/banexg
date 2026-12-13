package alpaca

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var testdata = banexgtest.Fixture

type recorded = banexgtest.Req

// stubServer serves the asset list and records every request; extra maps "METHOD path" to {status, body}.
func stubServer(t *testing.T, extra banexgtest.Routes) (*Alpaca, *[]recorded) {
	t.Helper()
	base := banexgtest.Routes{"GET /v2/assets": banexgtest.OK(testdata(t, "assets.json"))}
	srv := banexgtest.NewStub(t, banexgtest.Table("", banexgtest.Reply{404, `{"code":40410000,"message":"no stub"}`}, extra, base))
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret", banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostTrade], exg.Hosts.Prod[HostData] = srv.URL, srv.URL
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, srv.Log()
}

func last(reqs *[]recorded) recorded {
	return (*reqs)[len(*reqs)-1]
}

var ok = banexgtest.OK

func TestMarketParsing(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	if m, err := exg.GetMarket("AAPL.US"); err != nil || m.NameIn(banexg.LangEn) != "Apple Inc. Common Stock" {
		t.Fatalf("AAPL.US name: %v %v", err, m)
	}
	if q := (*reqs)[0].Query; !strings.Contains(q, "asset_class=us_equity") || !strings.Contains(q, "status=active") {
		t.Fatalf("assets query: %s", q)
	}
	if (*reqs)[0].Header.Get("APCA-API-KEY-ID") != "key" || (*reqs)[0].Header.Get("APCA-API-SECRET-KEY") != "secret" {
		t.Fatalf("auth headers: %v", (*reqs)[0].Header)
	}
	aapl, err := exg.GetMarket("AAPL.US")
	if err != nil {
		t.Fatal(err)
	}
	if aapl.ID != "AAPL" || aapl.Base != "AAPL" || aapl.Quote != "USD" || aapl.Settle != "USD" || aapl.ExgReal != "XNAS" ||
		aapl.Asset != banexg.AssetStock || aapl.Type != banexg.MarketSpot || !aapl.Spot || !aapl.Active ||
		aapl.Precision.Amount != 1e-9 || aapl.Limits.Cost.Min != 1 {
		t.Fatalf("aapl: %+v", aapl)
	}
	brk, err := exg.GetMarket("BRK.B.US")
	if err != nil || brk.ID != "BRK.B" || brk.Precision.Amount != 1 || brk.ExgReal != "XNYS" {
		t.Fatalf("brk: %v %+v", err, brk)
	}
	if zz, _ := exg.GetMarket("ZZZZ.US"); zz.Active || zz.ExgReal != "OTCM" {
		t.Fatalf("inactive: %+v", zz)
	}
	if byID, err := exg.GetMarket("AAPL"); err != nil || byID.Symbol != "AAPL.US" {
		t.Fatalf("by id: %v", err)
	}
	parts, err := exg.PriceSymbolParts("AAPL.US")
	if err != nil || parts != [4]string{"AAPL", "USD", "USD", ""} {
		t.Fatalf("price symbol: %v %v", err, parts)
	}
}

func TestPaperEnv(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptEnv: "test", banexg.OptProxy: "no"})
	if err != nil || exg.GetHost(HostTrade) != "https://paper-api.alpaca.markets" || exg.GetHost(HostWsTrd) != "wss://paper-api.alpaca.markets/stream" {
		t.Fatalf("paper hosts: %v", err)
	}
}

func TestTimeframe(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{"1m": "1Min", "59m": "59Min", "4h": "4Hour", "1d": "1Day", "1w": "1Week", "1M": "1Month", "3M": "3Month"} {
		if got, err := exg.TimeFrame(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"60m", "24h", "2d", "2w", "5M", "1s", ""} {
		if _, err := exg.TimeFrame(in); err == nil || err.Code != errs.CodeInvalidTimeFrame {
			t.Errorf("%q should fail", in)
		}
	}
}

func TestTickerAndBook(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"GET /v2/stocks/snapshots":     ok(testdata(t, "snapshots.json")),
		"GET /v2/stocks/quotes/latest": ok(testdata(t, "quotes.json")),
	})
	tk, err := exg.FetchTicker("AAPL.US", map[string]interface{}{banexg.ParamFeed: "iex"})
	if err != nil {
		t.Fatal(err)
	}
	if q := last(reqs).Query; !strings.Contains(q, "symbols=AAPL") || !strings.Contains(q, "feed=iex") {
		t.Fatalf("query: %s", q)
	}
	if tk.Symbol != "AAPL.US" || tk.Last != 172.61 || tk.Bid != 172.6 || tk.Ask != 172.7 || tk.BidVolume != 2 ||
		tk.Open != 172.62 || tk.PreviousClose != 173.19 || tk.BaseVolume != 56457696 ||
		math.Abs(tk.Change-(172.61-173.19)) > 1e-9 || tk.TimeStamp != 1660731504114 {
		t.Fatalf("ticker: %+v", tk)
	}
	if _, err = exg.FetchTickers(nil, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("empty symbols: %v", err)
	}
	px, err := banexgtest.PriceMap(exg, "AAPL.US", nil)
	if err != nil || px["AAPL.US"] != 172.61 {
		t.Fatalf("price: %v %v", err, px)
	}
	ob, err := exg.FetchOrderBook("AAPL.US", 5, nil)
	if err != nil || ob.Bids.Price[0] != 172.51 || ob.Asks.Price[0] != 172.65 || ob.Asks.Size[0] != 1 || ob.Limit != 1 {
		t.Fatalf("book: %v %+v", err, ob)
	}
}

func TestOHLCV(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{"GET /v2/stocks/AAPL/bars": ok(testdata(t, "bars.json"))})
	ks, err := exg.FetchOHLCV("AAPL.US", "1m", 0, 2, nil)
	if err != nil || len(ks) != 2 {
		t.Fatalf("klines: %v %v", err, ks)
	}
	q := last(reqs).Query
	for _, want := range []string{"timeframe=1Min", "limit=2", "sort=desc", "start=2016-01-01"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %s", q, want)
		}
	}
	// the stub returns ascending bars; the latest-N path reverses the descending page
	if ks[0].Time != 1641200460000 || ks[1].Time != 1641200400000 || ks[1].Open != 178.26 || ks[1].Volume != 1118 ||
		ks[1].TradeNum != 65 || math.Abs(ks[1].Quote-1118*178.235733) > 1e-6 {
		t.Fatalf("kline: %+v %+v", ks[0], ks[1])
	}
	if _, err = exg.FetchOHLCV("AAPL.US", "1d", 1641200400000, 0, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre, banexg.ParamUntil: int64(1641300000000)}); err != nil {
		t.Fatal(err)
	}
	q = last(reqs).Query
	for _, want := range []string{"adjustment=all", "sort=asc", "start=2022-01-03T09%3A00%3A00Z", "end=2022-01-04T12%3A40%3A00Z", "limit=10000"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %s", q, want)
		}
	}
	if _, err = exg.FetchOHLCV("AAPL.US", "1d", 0, 1, map[string]interface{}{banexg.ParamAdjust: "bad"}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("bad adjust: %v", err)
	}
}

func TestOHLCVPostAdjustLocal(t *testing.T) {
	// raw daily bars around the 2:1 split of 2023-08-22 (ex date); ET midnight bars are 04:00Z in August
	bars := `{"bars":[{"t":"2023-08-21T04:00:00Z","o":200,"h":200,"l":200,"c":200,"v":10,"n":1,"vw":200},
	 {"t":"2023-08-22T04:00:00Z","o":100,"h":100,"l":100,"c":100,"v":20,"n":1,"vw":100}],"next_page_token":null}`
	exg, reqs := stubServer(t, banexgtest.Routes{
		"GET /v2/stocks/AAPL/bars":  ok(bars),
		"GET /v1/corporate-actions": ok(testdata(t, "corp_actions.json")),
	})
	ks, err := exg.FetchOHLCV("AAPL.US", "1d", 1692576000000, 0, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPost})
	if err != nil {
		t.Fatal(err)
	}
	var barsQuery string
	for _, r := range *reqs {
		if strings.HasSuffix(r.Path, "/bars") {
			barsQuery = r.Query
		}
	}
	if strings.Contains(barsQuery, "adjustment") {
		t.Fatalf("post adjust must fetch raw bars: %s", barsQuery)
	}
	// earliest bar unchanged, the post-split bar scaled by the split factor (x2)
	if ks[0].Close != 200 || ks[1].Close != 200 {
		t.Fatalf("post adjusted closes: %v %v", ks[0].Close, ks[1].Close)
	}
}

func TestCorpActions(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{"GET /v1/corporate-actions": ok(testdata(t, "corp_actions.json"))})
	since := banexg.DateMS("2023-05-01", banexg.NYLoc)
	acts, err := exg.FetchCorpActions("AAPL.US", since, banexg.DateMS("2023-08-30", banexg.NYLoc), nil)
	if err != nil {
		t.Fatal(err)
	}
	q := last(reqs).Query
	for _, want := range []string{"symbols=AAPL", "start=2023-05-01", "sort=asc", "types="} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %s", q, want)
		}
	}
	if len(acts) != 4 { // spin-off skipped
		t.Fatalf("actions: %d", len(acts))
	}
	want := []struct {
		typ         string
		ratio, cash float64
		ex          string
	}{
		{banexg.CorpDividend, 0, 0.125, "2023-05-04"},
		{banexg.CorpSplit, 1.05, 0, "2023-05-19"},
		{banexg.CorpSplit, 2, 0, "2023-08-22"},
		{banexg.CorpSplit, 0.02, 0, "2023-08-24"},
	}
	for i, w := range want {
		a := acts[i]
		if a.Type != w.typ || math.Abs(a.Ratio-w.ratio) > 1e-12 || a.Cash != w.cash || a.ExTime != banexg.DateMS(w.ex, banexg.NYLoc) || a.Symbol != "AAPL.US" || a.Currency != "USD" {
			t.Errorf("action %d: %+v want %+v", i, a, w)
		}
	}
	if acts[0].PayTime != banexg.DateMS("2023-05-19", banexg.NYLoc) {
		t.Errorf("pay time: %d", acts[0].PayTime)
	}
	// ex-date range filter
	acts, _ = exg.FetchCorpActions("AAPL.US", banexg.DateMS("2023-08-01", banexg.NYLoc), banexg.DateMS("2023-08-23", banexg.NYLoc), nil)
	if len(acts) != 1 || acts[0].Ratio != 2 {
		t.Fatalf("filtered: %+v", acts)
	}
}

func TestCalendar(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{"GET /v3/calendar/XNAS": ok(testdata(t, "calendar.json"))})
	days, err := exg.FetchCalendar("AAPL.US", banexg.DateMS("2025-01-02", banexg.NYLoc), banexg.DateMS("2025-07-03", banexg.NYLoc), nil)
	if err != nil {
		t.Fatal(err)
	}
	if q := last(reqs).Query; !strings.Contains(q, "start=2025-01-02") || !strings.Contains(q, "end=2025-07-03") {
		t.Fatalf("query: %s", q)
	}
	if len(days) != 2 || days[0].HalfDay || !days[1].HalfDay || len(days[0].Sessions) != 4 || len(days[1].Sessions) != 3 {
		t.Fatalf("days: %+v", days)
	}
	reg := days[0].Sessions[2]
	if reg.Kind != banexg.SessionRegular || reg.Start != 1735828200000 || reg.End != 1735851600000 {
		t.Fatalf("regular session: %+v", reg)
	}
	if days[0].Sessions[0].Kind != banexg.SessionNight || days[0].Sessions[3].Kind != banexg.SessionPost {
		t.Fatalf("session kinds: %+v", days[0].Sessions)
	}
	if err := banexg.CheckCalendar(days, banexg.NYLoc); err != nil {
		t.Fatal(err)
	}
}

// The answer is ascending, unique and inside the requested dates whatever Alpaca sends; a value that is neither a
// symbol nor a MIC is refused before any request.
func TestCalendarContract(t *testing.T) {
	day := func(date string) string {
		return `{"date":"` + date + `","core_start":"` + date + `T09:30:00-05:00","core_end":"` + date + `T16:00:00-05:00"}`
	}
	body := `{"market":{"mic":"XNYS","timezone":"America/New_York"},"calendar":[` + day("2026-12-03") + "," + day("2026-12-02") + "," +
		day("2026-12-03") + "," + day("2026-12-04") + `]}`
	exg, reqs := stubServer(t, banexgtest.Routes{"GET /v3/calendar/XNYS": ok(body)})
	days, err := exg.FetchCalendar("xnys", banexg.DateMS("2026-12-02", banexg.NYLoc), banexg.ClockMS("2026-12-03", banexg.NYLoc, 600), nil)
	if err != nil || len(days) != 2 || days[0].Date != "2026-12-02" || days[1].Date != "2026-12-03" || len(days[1].Sessions) != 1 {
		t.Fatalf("days: %v %+v", err, days)
	}
	if err := banexg.CheckCalendar(days, banexg.NYLoc); err != nil {
		t.Fatal(err)
	}
	n := len(*reqs)
	if _, err := exg.FetchCalendar("NYSE-ARCA", 0, 0, nil); err == nil || err.Code != errs.CodeUnsupportMarket {
		t.Fatalf("not a MIC: %v", err)
	}
	if len(*reqs) != n {
		t.Fatal("an unknown market must not be sent")
	}
}

// What the asset record says about shorting and margin reaches the market; the zero commission is vouched for.
func TestMarketRules(t *testing.T) {
	short, long := true, false
	m := parseAsset(&Asset{Symbol: "AAPL", Exchange: "NASDAQ", Status: "active", Tradable: true, MarginLong: 30, MarginShort: 40, Shortable: &short})
	if m.Rules == nil || m.Rules.ShortSell != banexg.TriYes || m.MarginSpec == nil || m.MarginSpec.MaintLong != 0.3 || m.MarginSpec.MaintShort != 0.4 ||
		m.MarginSpec.InitLong != 0 || m.MarginSpec.Source != banexg.MarginSourceVenue {
		t.Fatalf("shortable: %+v %+v", m.Rules, m.MarginSpec)
	}
	if _, _, known := m.MakerTaker(); !known || m.FeeSpec.Currency != "USD" {
		t.Fatalf("zero commission must be known: %+v", m.FeeSpec)
	}
	if m = parseAsset(&Asset{Symbol: "X", Exchange: "OTC", Shortable: &long}); m.Rules.ShortSell != banexg.TriNo || m.MarginSpec != nil {
		t.Fatalf("not shortable: %+v %+v", m.Rules, m.MarginSpec)
	}
	if m = parseAsset(&Asset{Symbol: "X", Exchange: "OTC"}); m.Rules != nil {
		t.Fatalf("a record without the flag says nothing: %+v", m.Rules)
	}
}

func TestAccount(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /v2/account":   ok(testdata(t, "account.json")),
		"GET /v2/positions": ok(testdata(t, "positions.json")),
	})
	bal, err := exg.FetchBalance(nil)
	if err != nil || bal.Total["USD"] != 123346.11 || bal.Free["USD"] != 122086.5 || bal.Info.Map()["buying_power"] != "245432.61" {
		t.Fatalf("balance: %v %+v", err, bal)
	}
	if a := bal.Assets["USD"]; a.Equity != 123346.11 || a.BuyingPower != 245432.61 {
		t.Fatalf("asset: %+v", a)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 2 {
		t.Fatalf("positions: %v %v", err, pos)
	}
	if p := pos[0]; p.Symbol != "AAPL.US" || p.Side != banexg.PosSideLong || p.Contracts != 10 || p.EntryPrice != 100 ||
		p.MarkPrice != 105 || p.Notional != 1050 || p.UnrealizedPnl != 50 || p.Percentage != 5 || p.Frozen != 0 {
		t.Fatalf("long: %+v", p)
	}
	if p := pos[1]; p.Symbol != "BRK.B.US" || p.Side != banexg.PosSideShort || p.Contracts != 2 || p.Notional != 780 {
		t.Fatalf("short: %+v", p)
	}
	only, _ := exg.FetchPositions([]string{"BRK.B.US"}, nil)
	if len(only) != 1 {
		t.Fatalf("filtered: %v", only)
	}
}

func TestOrderBody(t *testing.T) {
	exg, _ := stubServer(t, nil)
	aapl, _ := exg.GetMarket("AAPL.US")
	brk, _ := exg.GetMarket("BRK.B.US")
	type tc struct {
		name           string
		market         *banexg.Market
		typ, side      string
		amount, price  float64
		params, expect map[string]interface{}
	}
	cases := []tc{
		{"limit", aapl, "limit", "BUY", 1.5, 150.456, nil,
			map[string]interface{}{"symbol": "AAPL", "side": "buy", "type": "limit", "time_in_force": "day", "qty": "1.5", "limit_price": "150.46"}},
		{"limit sub dollar", aapl, "limit", "sell", 2, 0.123456, map[string]interface{}{banexg.ParamTimeInForce: "GTC", banexg.ParamSession: banexg.OrdSessionExt, banexg.ParamClientOrderId: "c1"},
			map[string]interface{}{"time_in_force": "gtc", "limit_price": "0.1235", "extended_hours": true, "client_order_id": "c1"}},
		{"market notional", aapl, "market", "buy", 0, 0, map[string]interface{}{banexg.ParamCost: 25.5},
			map[string]interface{}{"type": "market", "notional": "25.5"}},
		{"market opening auction", brk, "market", "buy", 3.9, 0, map[string]interface{}{banexg.ParamTimeInForce: "opg"},
			map[string]interface{}{"time_in_force": "opg", "qty": "3"}},
		{"stop uses price", brk, "stop_market", "sell", 1, 90, nil, map[string]interface{}{"type": "stop", "stop_price": "90"}},
		{"stop trigger", brk, "stop_market", "sell", 1, 0, map[string]interface{}{banexg.ParamTriggerPrice: 91.234}, map[string]interface{}{"type": "stop", "stop_price": "91.23"}},
		{"stop limit", brk, "stop_limit", "sell", 1, 89, map[string]interface{}{banexg.ParamTriggerPrice: 90.0}, map[string]interface{}{"type": "stop_limit", "stop_price": "90", "limit_price": "89"}},
		{"trailing percent", brk, "trailing_stop_market", "sell", 1, 0, map[string]interface{}{banexg.ParamCallbackRate: 2.5}, map[string]interface{}{"type": "trailing_stop", "trail_percent": "2.5"}},
		{"trailing dollar", brk, "trailing_stop_market", "sell", 1, 0, map[string]interface{}{banexg.ParamTrailingDistance: 1.234}, map[string]interface{}{"trail_price": "1.23"}},
		{"passthrough", brk, "limit", "buy", 1, 10, map[string]interface{}{"order_class": "oto"}, map[string]interface{}{"order_class": "oto"}},
	}
	for _, c := range cases {
		body, err := exg.orderBody(c.market, c.typ, c.side, c.amount, c.price, cloneMap(c.params))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		for k, v := range c.expect {
			if body[k] != v {
				t.Errorf("%s: %s = %v (%T), want %v", c.name, k, body[k], body[k], v)
			}
		}
	}
	bad := []tc{
		{"post only", aapl, "limit", "buy", 1, 10, map[string]interface{}{banexg.ParamPostOnly: true}, nil},
		{"reduce only", aapl, "limit", "buy", 1, 10, map[string]interface{}{banexg.ParamReduceOnly: true}, nil},
		{"limit without price", aapl, "limit", "buy", 1, 0, nil, nil},
		{"stop limit without trigger", aapl, "stop_limit", "buy", 1, 10, nil, nil},
		{"notional limit", aapl, "limit", "buy", 0, 10, map[string]interface{}{banexg.ParamCost: 10.0}, nil},
		{"fractional shares of a whole share asset", brk, "limit", "buy", 0.4, 10, nil, nil},
		{"unsupported tif", aapl, "limit", "buy", 1, 10, map[string]interface{}{banexg.ParamTimeInForce: "PO"}, nil},
		{"two trails", aapl, "trailing_stop_market", "buy", 1, 0, map[string]interface{}{banexg.ParamCallbackRate: 1.0, banexg.ParamTrailingDistance: 1.0}, nil},
		{"night session", aapl, "limit", "buy", 1, 10, map[string]interface{}{banexg.ParamSession: banexg.OrdSessionNight}, nil},
		{"good till date", aapl, "limit", "buy", 1, 10, map[string]interface{}{banexg.ParamGoodTillDate: int64(1)}, nil},
		{"order type", aapl, "limit_maker", "buy", 1, 10, nil, nil},
		{"side", aapl, "limit", "hold", 1, 10, nil, nil},
	}
	for _, c := range bad {
		if _, err := exg.orderBody(c.market, c.typ, c.side, c.amount, c.price, cloneMap(c.params)); err == nil {
			t.Errorf("%s: expected error", c.name)
		}
	}
}

func cloneMap(m map[string]interface{}) map[string]interface{} {
	res := map[string]interface{}{}
	for k, v := range m {
		res[k] = v
	}
	return res
}

func TestOrderLifecycle(t *testing.T) {
	order := testdata(t, "order.json")
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /v2/orders": ok(order),
		"GET /v2/orders/7b08df51-c1ac-453c-99f9-323a5f075f0d":    ok(order),
		"PATCH /v2/orders/7b08df51-c1ac-453c-99f9-323a5f075f0d":  ok(order),
		"DELETE /v2/orders/7b08df51-c1ac-453c-99f9-323a5f075f0d": {204, ""},
		"GET /v2/orders:by_client_order_id":                      ok(order),
		"GET /v2/orders":                                         ok("[" + order + "]"),
	})
	od, err := exg.CreateOrder("AAPL.US", "limit", "buy", 2, 150, map[string]interface{}{banexg.ParamTimeInForce: "GTC"})
	if err != nil {
		t.Fatal(err)
	}
	r := last(reqs)
	var sent map[string]interface{}
	_ = json.Unmarshal([]byte(r.Body), &sent)
	if r.Method != "POST" || sent["symbol"] != "AAPL" || sent["qty"] != "2" || sent["limit_price"] != "150" || sent["time_in_force"] != "gtc" || sent["type"] != "limit" {
		t.Fatalf("order request: %+v", r)
	}
	if od.ID != "7b08df51-c1ac-453c-99f9-323a5f075f0d" || od.Symbol != "AAPL.US" || od.Status != banexg.OdStatusOpen ||
		od.Type != banexg.OdTypeLimit || od.Side != "buy" || od.Price != 150 || od.Amount != 2 || od.Remaining != 2 ||
		od.TimeInForce != "GTC" || od.Timestamp != 1702420284577 || od.ClientOrderID != "5680c4bc-9ac1-4a12-a44c-df427ba53032" {
		t.Fatalf("order: %+v", od)
	}
	if _, err = exg.FetchOrder("AAPL.US", "", map[string]interface{}{banexg.ParamClientOrderId: "abc"}); err != nil || !strings.Contains(last(reqs).Query, "client_order_id=abc") {
		t.Fatalf("by client id: %v %+v", err, last(reqs))
	}
	if _, err = exg.FetchOrder("AAPL.US", "", nil); err == nil {
		t.Fatal("fetch order without id must fail")
	}
	edited, err := exg.EditOrder("AAPL.US", od.ID, "buy", 3, 151.5, map[string]interface{}{banexg.ParamTimeInForce: "day"})
	if err != nil || edited == nil {
		t.Fatal(err)
	}
	r = last(reqs)
	sent = nil
	_ = json.Unmarshal([]byte(r.Body), &sent)
	if r.Method != "PATCH" || sent["qty"] != "3" || sent["limit_price"] != "151.5" || sent["time_in_force"] != "day" || sent["order_id"] != nil {
		t.Fatalf("edit request: %+v", r)
	}
	cancel, err := exg.CancelOrder(od.ID, "AAPL.US", nil)
	if err != nil || cancel.Status != banexg.OdStatusCanceling || last(reqs).Method != "DELETE" {
		t.Fatalf("cancel: %v %+v", err, cancel)
	}
	orders, err := exg.FetchOrders("AAPL.US", 1702420000000, 10, map[string]interface{}{banexg.ParamUntil: int64(1702430000000)})
	if err != nil || len(orders) != 1 {
		t.Fatalf("orders: %v %v", err, orders)
	}
	q := last(reqs).Query
	for _, want := range []string{"status=all", "direction=asc", "symbols=AAPL", "limit=10", "after=2023-12-12T22%3A26%3A39.999Z", "until=2023-12-13T01%3A13%3A20.001Z"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %s", q, want)
		}
	}
	if _, err = exg.FetchOpenOrders("", 0, 0, nil); err != nil || !strings.Contains(last(reqs).Query, "status=open") {
		t.Fatalf("open orders: %v %+v", err, last(reqs))
	}
}

func TestStatusMapping(t *testing.T) {
	exg, _ := stubServer(t, nil)
	for raw, want := range map[string]string{
		"new": banexg.OdStatusOpen, "accepted": banexg.OdStatusOpen, "pending_new": banexg.OdStatusOpen,
		"partially_filled": banexg.OdStatusPartFilled, "filled": banexg.OdStatusFilled,
		"canceled": banexg.OdStatusCanceled, "pending_cancel": banexg.OdStatusCanceling,
		"expired": banexg.OdStatusExpired, "done_for_day": banexg.OdStatusExpired, "rejected": banexg.OdStatusRejected,
		"replaced": banexg.OdStatusCanceled,
	} {
		if got := exg.parseOrder(&Order{Status: raw, Type: "stop_limit"}, nil); got.Status != want || got.Type != banexg.OdTypeStopLimit {
			t.Errorf("%s: %s/%s", raw, got.Status, got.Type)
		}
	}
	filled := exg.parseOrder(&Order{Status: "partially_filled", Qty: 10, FilledQty: 4, FilledAvgPrice: 25}, nil)
	if filled.Remaining != 6 || filled.Cost != 100 || filled.Average != 25 {
		t.Fatalf("partial fill: %+v", filled)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   int
	}{
		{403, `{"code":40310000,"message":"insufficient buying power"}`, errs.CodeInsufficientFunds},
		{404, `{"code":40410000,"message":"order not found for 123"}`, errs.CodeOrderNotFound},
		{422, `{"code":42210000,"message":"order is not cancelable"}`, errs.CodeOrderNotCancelable},
		{422, `{"code":42210000,"message":"client_order_id must be unique"}`, errs.CodeDuplicateRequest},
		{422, `{"code":42210000,"message":"qty must be \u003e 0"}`, errs.CodeParamInvalid},
		{422, `{"code":42210000,"message":"asset \"NOPE123\" not found"}`, errs.CodeSymbolInvalid},
		{422, `{"code":42210000,"message":"asset \"AHTIP\" is not tradable"}`, errs.CodeMarketUnavailable},
		{403, `{"code":40310000,"message":"asset \"TSI\" is not fractionable"}`, errs.CodePrecisionViolation},
		{403, `{"buying_power":"199999.96","code":40310000,"cost_basis":"100000300","message":"insufficient buying power"}`, errs.CodeInsufficientFunds},
		{422, `{"code":42210000,"message":"ioc orders are only accepted during market hours"}`, errs.CodeOrderRejected},
		{422, `{"code":42210000,"message":"invalid limit_price 300.001. sub-penny increment does not fulfill minimum pricing criteria"}`, errs.CodePrecisionViolation},
		{403, `{"code":40310000,"message":"cannot open a short sell while a long buy order is open"}`, errs.CodeOrderRejected},
		{422, `{"code":40010001,"message":"invalid order_id"}`, errs.CodeOrderRejected},
		{401, `{"code":40110000,"message":"unauthorized."}`, errs.CodeAccKeyError},
	}
	risky := &banexg.Entry{Risky: true}
	for _, c := range cases {
		err := mapApiError(risky, c.status, c.body)
		if err == nil || err.Code != c.code {
			t.Errorf("%d %s: %v want %d", c.status, c.body, err, c.code)
		}
	}
	if mapApiError(nil, 502, "<html>") != nil {
		t.Error("non json errors fall back to the shared HTTP mapping")
	}
}

func TestWsMessages(t *testing.T) {
	exg, _ := stubServer(t, nil)
	client := &banexg.WsClient{URL: "wss://stream.data.alpaca.markets/v2/iex", AccName: "default"}
	trades := banexg.GetWsOutChan(exg.Exchange, client.Prefix("trades"), func(n int) chan *banexg.Trade { return make(chan *banexg.Trade, n) }, nil)
	books := banexg.GetWsOutChan(exg.Exchange, client.Prefix("book"), func(n int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, n) }, nil)
	candles := banexg.GetWsOutChan(exg.Exchange, client.Prefix("candle"), func(n int) chan *banexg.PairTFKline { return make(chan *banexg.PairTFKline, n) }, nil)
	msg := `[{"T":"success","msg":"authenticated"}]`
	if err := exg.handleDataStream(client, msg); err != nil {
		t.Fatal(err)
	}
	msg = `[{"T":"t","S":"AAPL","i":628,"x":"K","p":162.92,"s":3,"c":["@"],"z":"C","t":"2023-04-06T11:54:26.838232225Z"},
	{"T":"q","S":"AMD","bx":"P","bp":91.9,"bs":1,"ax":"Q","ap":91.98,"as":2,"c":["R"],"z":"C","t":"2023-04-06T11:54:27.924933876Z"},
	{"T":"b","S":"AAPL","o":132.65,"h":136,"l":132.12,"c":134.65,"v":205,"t":"2024-07-24T07:56:00Z","n":16,"vw":133.7}]`
	if err := exg.handleDataStream(client, msg); err != nil {
		t.Fatal(err)
	}
	if tr := <-trades; tr.Symbol != "AAPL.US" || tr.ID != "628" || tr.Price != 162.92 || tr.Amount != 3 || tr.Cost != 162.92*3 || tr.Timestamp != 1680782066838 {
		t.Fatalf("trade: %+v", tr)
	}
	if bk := <-books; bk.Symbol != "AMD" || bk.Bids.Price[0] != 91.9 || bk.Asks.Size[0] != 2 { // AMD is not in the stub markets
		t.Fatalf("book: %+v", bk)
	}
	if c := <-candles; c.Symbol != "AAPL.US" || c.TimeFrame != "1m" || c.Close != 134.65 || c.TradeNum != 16 || c.Time != 1721807760000 {
		t.Fatalf("candle: %+v", c)
	}
}

func TestTradeUpdate(t *testing.T) {
	exg, _ := stubServer(t, nil)
	client := &banexg.WsClient{URL: "wss://api.alpaca.markets/stream", AccName: "default"}
	out := banexg.GetWsOutChan(exg.Exchange, client.Prefix("mytrades"), func(n int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, n) }, nil)
	if err := exg.handleTradeStream(client, `{"stream":"authorization","data":{"status":"authorized","action":"authenticate"}}`); err != nil {
		t.Fatal(err)
	}
	if err := exg.handleTradeStream(client, testdata(t, "trade_update_fill.json")); err != nil {
		t.Fatal(err)
	}
	mt := <-out
	if mt.ID != "2f63ea93-423d-4169-b3f6-3fdafc10c418" || mt.Symbol != "AAPL.US" || mt.Side != "sell" || mt.Amount != 10 ||
		mt.Price != 105.8988475 || mt.Order != "a5be8f5e-fdfa-41f5-a644-7a74fe947a8f" || mt.State != banexg.OdStatusFilled || mt.Filled != 10 {
		t.Fatalf("my trade: %+v", mt)
	}
	// a replaced event carries no fill and no terminal state
	if err := exg.handleTradeStream(client, `{"stream":"trade_updates","data":{"event":"new","order":{"id":"x","symbol":"AAPL","status":"new"}}}`); err != nil {
		t.Fatal(err)
	}
	select {
	case mt = <-out:
		t.Fatalf("unexpected: %+v", mt)
	default:
	}
}

func TestSubMsg(t *testing.T) {
	msg := subMsg(false, "subscribe", []string{"trades|AAPL", "quotes|MSFT", "trades|TSLA"})
	b, _ := json.Marshal(msg)
	if string(b) != `{"action":"subscribe","quotes":["MSFT"],"trades":["AAPL","TSLA"]}` {
		t.Fatalf("subscribe: %s", b)
	}
	b, _ = json.Marshal(subMsg(true, "subscribe", []string{wsTradeStrm}))
	if string(b) != `{"action":"listen","data":{"streams":["trade_updates"]}}` {
		t.Fatalf("listen: %s", b)
	}
	if u, err := (&Alpaca{Exchange: &banexg.Exchange{Hosts: &banexg.ExgHosts{Prod: map[string]string{HostWsData: "wss://x/v2"}}}}).dataURL(map[string]interface{}{banexg.ParamFeed: "sip"}); err != nil || u != "wss://x/v2/sip" {
		t.Fatalf("url: %v %v", u, err)
	}
}

func TestAssetHours(t *testing.T) {
	m := parseAsset(&Asset{Symbol: "AAPL", Exchange: "NASDAQ"})
	if m.TimeZone != banexg.TZNewYork || m.Sessions[0] != (banexg.SessionSpec{Kind: banexg.SessionRegular, Start: 570, End: 960}) {
		t.Fatalf("hours: %s %v", m.TimeZone, m.Sessions)
	}
	if len(m.Sessions) != 3 || m.Sessions[1] != (banexg.SessionSpec{Kind: banexg.SessionPre, Start: 240, End: 570}) ||
		m.Sessions[2] != (banexg.SessionSpec{Kind: banexg.SessionPost, Start: 960, End: 1200}) {
		t.Fatalf("extended hours: %v", m.Sessions)
	}
}

// The real_* fixtures are responses of the paper trading environment (2026-12-08), with ids and account data redacted.
func TestRealResponses(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /v2/assets":        ok(testdata(t, "real_assets.json")),
		"GET /v2/account":       ok(testdata(t, "real_account.json")),
		"GET /v3/calendar/XNYS": ok(testdata(t, "real_calendar.json")),
	})
	for sym, want := range map[string]string{"AAPL.US": "XNAS", "SPY.US": "ARCX", "BRK.B.US": "XNYS", "AHTIP.US": "OTCM", "TSI.US": "XNYS"} {
		m, err := exg.GetMarket(sym)
		if err != nil || m.ExgReal != want || m.TimeZone != banexg.TZNewYork || m.Asset != banexg.AssetStock {
			t.Fatalf("%s: %v %+v", sym, err, m)
		}
	}
	if m, _ := exg.GetMarket("AHTIP.US"); m.Active {
		t.Fatal("a non tradable asset must be inactive")
	}
	if m, _ := exg.GetMarket("SPY.US"); m.Precision.Amount != 1e-9 || m.Limits.Cost.Min != 1 || !m.Stock.Fractional || m.Stock.LotSize != 1 || m.MarginRate != 0.3 {
		t.Fatalf("fractionable: %+v", m.Precision)
	}
	if m, _ := exg.GetMarket("TSI.US"); m.Precision.Amount != 1 {
		t.Fatalf("not fractionable: %+v", m.Precision)
	}
	bal, err := exg.FetchBalance(nil)
	if a := bal.Assets["USD"]; err != nil || bal.Total["USD"] <= 0 || bal.Free["USD"] <= 0 || a.Equity != 100000 || a.BuyingPower != 200000 || a.Margin != 0 {
		t.Fatalf("balance: %v %+v", err, bal)
	}
	days, err := exg.FetchCalendar("", 0, 0, nil)
	if err != nil || len(days) != 2 || !days[0].HalfDay || days[1].HalfDay || len(days[0].Sessions) != 3 {
		t.Fatalf("calendar: %v %+v", err, days)
	}
	var od Order
	if err := json.Unmarshal([]byte(testdata(t, "real_order_notional.json")), &od); err != nil {
		t.Fatal(err)
	}
	o := exg.parseOrder(&od, nil)
	od.ExtendedHours = true // real_order_notional.json has extended_hours=false
	if exg.parseOrder(&od, nil).Session != banexg.OrdSessionExt || o.Session != banexg.OrdSessionRegular {
		t.Fatalf("session: %+v", o)
	}
	if o.Status != banexg.OdStatusOpen || o.Type != banexg.OdTypeMarket || o.Amount != 0 || o.Symbol != "SPY.US" || o.Timestamp == 0 {
		t.Fatalf("notional order: %+v", o)
	}
	client := &banexg.WsClient{URL: "wss://paper-api.alpaca.markets/stream", AccName: "default"}
	out := banexg.GetWsOutChan(exg.Exchange, client.Prefix("mytrades"), func(n int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, n) }, nil)
	if err := exg.handleTradeStream(client, testdata(t, "real_trade_update_canceled.json")); err != nil {
		t.Fatal(err)
	}
	if mt := <-out; mt.State != banexg.OdStatusCanceled || mt.Symbol != "SPY.US" || mt.ClientID != "fixture-2" || mt.Amount != 1 || mt.Price != 300 {
		t.Fatalf("canceled event: %+v", mt)
	}
}

func TestEditAndCalendarRejects(t *testing.T) {
	exg, reqs := stubServer(t, nil)
	n := len(*reqs)
	if _, err := exg.EditOrder("AAPL.US", "1", "buy", 1.5, 0, nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("fractional edit: %v", err)
	}
	if _, err := exg.FetchCalendar("NOPE.US", 0, 0, nil); err == nil || err.Code != errs.CodeSymbolInvalid {
		t.Fatalf("unknown symbol: %v", err)
	}
	if len(*reqs) != n {
		t.Fatalf("nothing should be sent: %v", (*reqs)[n:])
	}
}

// the next page starts after the exact submit time: a time truncated to ms would return the last order again
func TestOrdersPageBoundary(t *testing.T) {
	page := "[" + strings.Repeat(`{"id":"a","submitted_at":"2024-01-02T10:00:00.123456Z"},`, ordersPageMax-1) +
		`{"id":"b","submitted_at":"2024-01-02T10:00:00.123456Z"}]`
	exg, reqs := stubServer(t, banexgtest.Routes{"GET /v2/orders": ok(page)})
	// one more than a page: the second request ends the loop through the limit
	if _, err := exg.FetchOrders("", 0, ordersPageMax+1, nil); err != nil {
		t.Fatal(err)
	}
	if q := last(reqs).Query; !strings.Contains(q, "after=2024-01-02T10%3A00%3A00.123456Z") {
		t.Fatalf("query: %s", q)
	}
}
