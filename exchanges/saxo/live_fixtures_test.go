package saxo

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// These tests replay responses recorded from the Saxo SIM environment (testdata/live_*.json, identifiers
// anonymized). They pin what the service really answers.

func decodeFixture[T any](t *testing.T, name string) []*T {
	t.Helper()
	var page pagesOf
	if err := json.Unmarshal([]byte(banexgtest.Fixture(t, name)), &page); err != nil {
		t.Fatal(err)
	}
	items, _, err := utils.DecodeRows[T](page.Data)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestLiveStockCatalog(t *testing.T) {
	exg, _ := newStub(t, nil, nil, nil)
	exchanges := map[string]*ExchangeInfo{}
	for _, ex := range decodeFixture[ExchangeInfo](t, "live_exchanges.json") {
		exchanges[ex.ExchangeId] = ex
	}
	byUic := map[int64]*banexg.Market{}
	for _, d := range decodeFixture[Details](t, "live_details_stock.json") {
		m := exg.parseDetails(d, exchanges[d.Exchange.ExchangeId], banexg.MarketMap{})
		if m == nil {
			t.Fatalf("%s not parsed", d.Symbol)
		}
		byUic[d.Uic] = m
	}
	cases := []struct {
		uic              int64
		symbol, mic, tz  string
		minAmount, price float64
	}{
		{211, "AAPL.US", "XNAS", "America/New_York", 1, 0.0001},
		{20926697, "ONDS.US", "XNAS", "America/New_York", 1, 0.0001}, // NASDAQ small cap segment
		{7391391, "TCEHY.US", "OTCM", "America/New_York", 1, 0.0001},
		{16135, "RHMG.DE", "XETR", "Europe/Berlin", 1, 0.0001},
		{878, "RR.GB", "XLON", "Europe/London", 1, 0.0001},
		{21308815, "TOI.CV", "XTSX", "America/Toronto", 1, 0.005},     // IsoMic XTNX is a segment: Mic is the operating MIC
		{26751, "PRY.IT", "XMIL", "Europe/Rome", 1, 0.0001},           // IsoMic MTAA
		{32603144, "AL2SI.FR", "XPAR", "Europe/Paris", 1, 0.0001},     // IsoMic ALXP: Euronext Growth Paris
		{57718561, "DADC.DK", "XCSE", "Europe/Copenhagen", 1, 0.0001}, // IsoMic DSME: First North
		{107671, "KOMB.CZ", "XPRA", "Europe/Prague", 1, 0.0001},
		{13567296, "601138.SH", "XSHG", "Asia/Shanghai", 100, 0.01}, // Stock Connect segment XSSC: lots of 100 to buy
	}
	for _, c := range cases {
		m := byUic[c.uic]
		if m == nil || m.Symbol != c.symbol || m.ExgReal != c.mic || m.TimeZone != c.tz || m.Limits.Amount.Min != c.minAmount ||
			m.Precision.Price != c.price || m.Asset != banexg.AssetStock {
			t.Errorf("%d: %+v", c.uic, m)
		}
	}
	// whole shares unless the account trades fractions (AmountDecimals says 4 for AAPL although it is refused)
	if got := byUic[211].Precision; got.Amount != 0 {
		t.Errorf("AAPL amount precision %+v", got)
	}
	frac, _ := newStub(t, nil, nil, map[string]interface{}{OptFractional: true})
	for _, d := range decodeFixture[Details](t, "live_details_stock.json") {
		if m := frac.parseDetails(d, exchanges[d.Exchange.ExchangeId], banexg.MarketMap{}); d.Uic == 211 && m.Precision.Amount != 4 {
			t.Errorf("fractional AAPL %+v", m.Precision)
		}
	}
	// stock spec, regular sessions from the MIC table and the tick table of the recorded schemes
	if m := byUic[211]; m.Stock == nil || !m.Stock.Fractional || m.Stock.LotSize != 0 || len(m.Sessions) != 1 || m.Sessions[0].Start != 570 ||
		len(m.Ticks) != 2 || m.Ticks[1].Upto != 0 || m.Ticks[1].Tick != 0.01 || m.TickAt(0.9999) != 0.0001 || m.TickAt(1) != 0.01 {
		t.Errorf("AAPL %+v %+v %+v", m.Stock, m.Sessions, m.Ticks)
	}
	if m := byUic[13567296]; m.Stock == nil || m.Stock.LotSize != 100 || m.Stock.Fractional || len(m.Ticks) != 0 {
		t.Errorf("601138.SH %+v ticks %v", m.Stock, m.Ticks)
	}
	if m := byUic[107671]; m.Stock.Fractional { // AmountDecimals is 4 but there is no fractional lot size
		t.Errorf("KOMB %+v", m.Stock)
	}
	// band dependent ticks of the recorded schemes
	round := func(uic int64, px float64) float64 {
		got, err := exg.PrecPrice(byUic[uic], px)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, c := range []struct {
		uic      int64
		in, want float64
	}{{211, 150.123, 150.12}, {211, 0.55555, 0.5556}, {26751, 12.3456, 12.345}, {26751, 300.26, 300.3}, {21308815, 0.4731, 0.475}, {21308815, 3.456, 3.46}} {
		if got := round(c.uic, c.in); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("round %d %v = %v, want %v", c.uic, c.in, got, c.want)
		}
	}
}

func TestLiveForexCatalog(t *testing.T) {
	exg, _ := newStub(t, nil, nil, nil)
	ex := &ExchangeInfo{ExchangeId: "SBFX"} // the interbank exchange has no MIC
	want := map[string]struct {
		asset string
		tick  float64
	}{"EUR/USD": {banexg.AssetForex, 1e-5}, "USD/JPY": {banexg.AssetForex, 0.001}, "XAU/USD": {banexg.AssetCFD, 0.01}}
	for _, d := range decodeFixture[Details](t, "live_details_fx.json") {
		m := exg.parseDetails(d, ex, banexg.MarketMap{})
		w, ok := want[m.Symbol]
		if !ok || m.Asset != w.asset || m.Precision.Price != w.tick || m.ExgReal != "" || m.Limits.Amount.Min <= 0 {
			t.Errorf("%+v", m)
		}
		delete(want, m.Symbol)
	}
	if len(want) != 0 {
		t.Errorf("missing %v", want)
	}
}

func TestLiveErrors(t *testing.T) {
	var bodies map[string]json.RawMessage
	if err := json.Unmarshal([]byte(banexgtest.Fixture(t, "live_errors.json")), &bodies); err != nil {
		t.Fatal(err)
	}
	risky := &banexg.Entry{Risky: true}
	for name, code := range map[string]int{"small": errs.CodePrecisionViolation, "margin": errs.CodeInsufficientMargin,
		"tick": errs.CodePrecisionViolation, "far": errs.CodeOrderRejected, "frac": errs.CodeOrderRejected, "model": errs.CodeParamInvalid} {
		if err := mapApiError(risky, http.StatusBadRequest, string(bodies[name])); err == nil || err.Code != code {
			t.Errorf("%s: %v, want code %d", name, err, code)
		}
	}
	if err := mapApiError(risky, http.StatusNotFound, banexgtest.Fixture(t, "live_delete_404.json")); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Errorf("cancel unknown order: %v", err)
	}
	if err := mapApiError(risky, http.StatusConflict, ""); err == nil || err.Code != errs.CodeDuplicateRequest {
		t.Errorf("409: %v", err)
	}
	// 403 "Access denied." (no market data subscription) carries ErrorCode "None": the root maps the status
	if err := mapApiError(&banexg.Entry{}, http.StatusForbidden, banexgtest.Fixture(t, "live_chart_denied.json")); err != nil {
		t.Errorf("403: %v", err)
	}
}

func TestLiveOrders(t *testing.T) {
	exg, _ := newStub(t, nil, nil, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	open := decodeFixture[OrderRaw](t, "live_orders_me.json")
	od := exg.parseOrder(open[0], nil)
	if od.Symbol != "EUR/USD" || od.Status != banexg.OdStatusOpen || od.Type != banexg.OdTypeLimit || od.Price != 0.9 || od.Amount != 1000 ||
		od.Side != banexg.OdSideBuy || od.TimeInForce != banexg.TimeInForceGTC || od.Timestamp <= 0 {
		t.Errorf("open order %+v", od)
	}
	states := map[string]bool{}
	for _, o := range decodeFixture[OrderRaw](t, "live_activities_fill.json") {
		od = exg.parseOrder(o, nil)
		states[o.OrderType+"/"+o.Status+"/"+o.SubStatus] = true
		switch o.Status {
		case "FinalFill":
			if od.Status != banexg.OdStatusFilled || od.Filled != od.Amount || od.Average <= 0 {
				t.Errorf("filled %+v", od)
			}
		case "Cancelled":
			if od.Status != banexg.OdStatusCanceled {
				t.Errorf("cancelled %+v", od)
			}
		case "Placed":
			if o.SubStatus == "Rejected" && od.Status != banexg.OdStatusRejected {
				t.Errorf("rejected %+v", od)
			}
		}
	}
	if !states["Market/FinalFill/Confirmed"] || !states["Limit/Placed/Rejected"] {
		t.Errorf("fixture lacks the main states: %v", states)
	}
}

func TestLivePositionsAndBalance(t *testing.T) {
	exg, _ := newStub(t, map[string][2]interface{}{
		"GET /openapi/port/v1/netpositions/me": {200, banexgtest.Fixture(t, "live_netpositions.json")},
		"GET /openapi/port/v1/balances":        {200, banexgtest.Fixture(t, "live_balance.json")},
	}, nil, nil)
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 1 || pos[0].Symbol != "EUR/USD" || pos[0].Side != "long" || pos[0].Contracts != 1000 || pos[0].EntryPrice <= 1 {
		t.Fatalf("positions %+v %v", pos, err)
	}
	// the recorded Exposure (1000) is in EUR, the base currency of EURUSD: the notional is valued in USD
	if want := 1000 * 1.08484; math.Abs(pos[0].Notional-want) > 1e-9 {
		t.Fatalf("notional %v want %v", pos[0].Notional, want)
	}
	if pos[0].Currency != "EUR" { // ExposureCurrency
		t.Fatalf("position currency %q", pos[0].Currency)
	}
	bal, err := exg.FetchBalance(nil)
	if err != nil || bal.Total["EUR"] != 999977.25 || bal.Free["EUR"] != 999977.25 {
		t.Fatalf("balance %+v %v", bal, err)
	}
	if a := bal.Assets["EUR"]; a.Equity != 999977.25 || a.MarginFree != 999977.25 || a.Margin != 0 {
		t.Fatalf("margin account fields %+v", a)
	}
}

func TestLivePrices(t *testing.T) {
	exg, _ := newStub(t, map[string][2]interface{}{
		"GET /openapi/trade/v1/infoprices/list": {200, `{"Data":[` + banexgtest.Fixture(t, "live_infoprices_noaccess.json") + `]}`}}, nil, nil)
	if _, err := exg.FetchTicker("AAPL.US", nil); err == nil || err.Code != errs.CodeForbidden {
		t.Errorf("ticker without market data access: %v", err)
	}
	if _, err := exg.FetchOrderBook("AAPL.US", 0, nil); err == nil || err.Code != errs.CodeForbidden {
		t.Errorf("book without market data access: %v", err)
	}
	var depth Price
	if err := json.Unmarshal([]byte(banexgtest.Fixture(t, "live_infoprices_depth.json")), &depth); err != nil {
		t.Fatal(err)
	}
	book := exg.bookOf(&depth, 0)
	if p, sz := book.Asks.Level(0); p != 1.08468 || sz != 10000000 {
		t.Errorf("ask level %v %v", p, sz)
	}
	var sample struct{ Data []ChartSample }
	if err := json.Unmarshal([]byte(banexgtest.Fixture(t, "live_chart_fx.json")), &sample); err != nil || len(sample.Data) != 5 {
		t.Fatal(err)
	}
	o, h, l, c := sample.Data[0].pick(true, "mid")
	if math.Abs(o-1.08556) > 1e-9 || h < o || l > o || c <= 0 {
		t.Errorf("mid sample %v %v %v %v", o, h, l, c)
	}
}

// The recorded stream frames: price deltas merge into the snapshot, the order event is a fill.
func TestLiveStreamFrames(t *testing.T) {
	var frames []string
	if err := json.Unmarshal([]byte(banexgtest.Fixture(t, "live_frames.json")), &frames); err != nil {
		t.Fatal(err)
	}
	var depth map[string]interface{}
	if err := json.Unmarshal([]byte(banexgtest.Fixture(t, "live_infoprices_depth.json")), &depth); err != nil {
		t.Fatal(err)
	}
	refs := map[string]int{}
	var fills int
	exg, _ := newStub(t, nil, nil, nil)
	for _, f := range frames {
		raw, err := base64.StdEncoding.DecodeString(f)
		if err != nil {
			t.Fatal(err)
		}
		msgs, err := parseFrames(raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			refs[m.Ref]++
			var items []json.RawMessage
			for _, it := range payloadItems(m.Payload) {
				items = append(items, it)
			}
			switch m.Ref {
			case "p21-FxSpot":
				var delta map[string]interface{}
				if err = json.Unmarshal(m.Payload, &delta); err != nil {
					t.Fatal(err)
				}
				mergeDelta(depth, delta)
			case "ens-orders":
				for _, it := range items {
					if o, _, err := utils.DecodeItem[OrderRaw](it); err == nil && o.FillAmount > 0 {
						fills++
						if tr := exg.myTrade(o, "id", nil); tr.Price <= 0 || tr.Amount != 1000 || tr.Symbol != "EUR/USD" && tr.Symbol != "21:FxSpot" {
							t.Errorf("fill %+v", tr)
						}
					}
				}
			case "balance":
				var b map[string]interface{}
				if err = json.Unmarshal(m.Payload, &b); err != nil || b["CashAvailableForTrading"] == nil {
					t.Errorf("balance delta %v %v", b, err)
				}
			}
		}
	}
	if refs["p21-FxSpot"] < 10 || refs["balance"] != 1 || refs["ens-orders"] != 2 || fills == 0 {
		t.Errorf("frames %v fills %d", refs, fills)
	}
	if q, _ := depth["Quote"].(map[string]interface{}); q == nil || q["Bid"] == nil || q["Ask"] == nil {
		t.Errorf("merged quote %v", depth["Quote"])
	}
}
