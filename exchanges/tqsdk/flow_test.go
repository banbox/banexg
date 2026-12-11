package tqsdk

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

func TestMarkets(t *testing.T) {
	e := loadedExg(t)
	m := e.mustMarket(t, "SR2701")
	if m.ID != "CZCE.SR701" || m.Precision.Amount != 1 || m.Precision.Price != 1 || m.ContractSize != 10 || !m.Linear {
		t.Fatalf("market %+v", m)
	}
	if got, err := e.MapMarket("CZCE.SR701", 0); err != nil || got.Symbol != m.Symbol {
		t.Fatalf("map by tq id: %v %v", got, err)
	}
	if exch := extOf(m).exchange; exch != "CZCE" || m.ExgReal != "XZCE" {
		t.Fatalf("exchange %v %s", exch, m.ExgReal)
	}
	if m.Expiry == 0 || m.Active == false {
		t.Fatalf("expiry/active %+v", m)
	}
	// 1 lot of SR (10 t) at 5000 with the china rules; amounts are lots
	fee, err := e.CalculateFee(m.Symbol, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 5000, false, nil)
	if err != nil || fee.Cost <= 0 {
		t.Fatalf("fee %+v %v", fee, err)
	}
}

func TestCalendar(t *testing.T) {
	e := loadedExg(t)
	raw := time.Date(2026, 10, 1, 0, 0, 0, 0, cst).UnixMilli()
	days, err := e.FetchCalendar("CZCE", raw, raw+10*86400000, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range days {
		if d.Date < "2026-10-01" || d.Date == "2026-10-03" || d.Date == "2026-10-04" {
			t.Fatalf("weekend or out of range: %s", d.Date)
		}
	}
	if len(days) == 0 || len(days) > 8 {
		t.Fatalf("days %d", len(days))
	}
	raw = time.Date(2026, 11, 2, 0, 0, 0, 0, cst).UnixMilli()
	days, err = e.FetchCalendar("SR2701", raw, raw+86400000*5, nil)
	if err != nil || len(days) == 0 || len(days[len(days)-1].Sessions) == 0 {
		t.Fatalf("sessions %v %v", days, err)
	}
}

func TestOffsetResolve(t *testing.T) {
	e := loadedExg(t)
	s := e.session(urlTd, "default")
	s.setUser("u")
	s.st.apply([]tree{mustTree(t, `{"trade":{"u":{"positions":{"SHFE.rb2601":{"volume_long_his":2,"volume_long_today":3}}}}}`)})
	rb := &banexg.Market{ID: "SHFE.rb2601", Ext: &ext{exchange: "SHFE", tqID: "SHFE.rb2601"}}
	cz := &banexg.Market{ID: "CZCE.SR701", Ext: &ext{exchange: "CZCE", tqID: "CZCE.SR701"}}
	cases := []struct {
		m    *banexg.Market
		args map[string]interface{}
		vol  float64
		want string
		fail bool
	}{
		{rb, nil, 1, "OPEN", false},
		{rb, map[string]interface{}{banexg.ParamOffset: banexg.OffsetClose}, 2, "CLOSE", false},
		{rb, map[string]interface{}{banexg.ParamReduceOnly: true}, 3, "", true}, // 2 yesterday, 3 today: mixed
		{rb, map[string]interface{}{banexg.ParamOffset: banexg.OffsetCloseToday}, 3, "CLOSETODAY", false},
		{cz, map[string]interface{}{banexg.ParamOffset: banexg.OffsetClose}, 5, "CLOSE", false},
		{cz, map[string]interface{}{banexg.ParamOffset: banexg.OffsetCloseToday}, 1, "", true},
		{cz, map[string]interface{}{banexg.ParamOffset: banexg.OffsetOpen, banexg.ParamReduceOnly: true}, 1, "", true},
	}
	for i, c := range cases {
		got, err := s.orderOffset(c.m, "SELL", c.vol, c.args)
		if (err != nil) != c.fail || got != c.want {
			t.Fatalf("case %d: got %q err %v", i, got, err)
		}
	}
	// the order and position output carry the same distinction
	for _, c := range []struct {
		m    *banexg.Market
		off  string
		want string
	}{{rb, "OPEN", banexg.OffsetOpen}, {rb, "CLOSE", banexg.OffsetCloseYesterday}, {rb, "CLOSETODAY", banexg.OffsetCloseToday},
		{cz, "CLOSE", banexg.OffsetClose}} {
		if got := offsetOf(tree{"offset": c.off}, c.m); got != c.want {
			t.Fatalf("offsetOf %s %s: %s", c.m.ID, c.off, got)
		}
	}
}

func TestTickerAndKlines(t *testing.T) {
	f := newFakeDiff(t)
	e := f.exchange(t, nil)
	f.onReq = func(c *fakeWs, req tree) {
		switch req["aid"] {
		case "subscribe_quote":
			c.push(`{"quotes":{"CZCE.SR701":{"instrument_id":"CZCE.SR701","datetime":"2026-12-07 10:00:00.500000","last_price":5300,"bid_price1":5299,"bid_volume1":3,"ask_price1":5301,"ask_volume1":4,"ask_price2":NaN,"pre_settlement":5280,"pre_close":5270,"open_interest":900}}}`)
		case "set_chart":
			id := req["chart_id"].(string)
			dur := fmt.Sprint(int64(req["duration"].(float64)))
			c.push(fmt.Sprintf(`{"charts":{%q:{"left_id":10,"right_id":11,"more_data":false,"ready":true}},"klines":{"CZCE.SR701":{%q:{"last_id":11,"data":{"10":{"datetime":1796608800000000000,"open":1,"high":2,"low":1,"close":2,"volume":5},"11":{"datetime":1796608860000000000,"open":2,"high":3,"low":2,"close":3,"volume":6}}}}}}`, id, dur))
		}
	}
	tk, err := e.FetchTicker("SR2701", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Last != 5300 || tk.Change != 30 || tk.PrevSettle != 5280 || tk.Info.Map()["open_interest"] != 900.0 {
		t.Fatalf("ticker %+v", tk)
	}
	ks, err := e.FetchOHLCV("SR2701", "1m", 0, 2, nil)
	if err != nil || len(ks) != 2 || ks[1].Close != 3 || ks[0].Time != 1796608800000 {
		t.Fatalf("klines %v %v", ks, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(f.requests("set_chart")) < 2 && time.Now().Before(deadline) { // open and drop
		time.Sleep(20 * time.Millisecond)
	}
	if n := len(f.requests("set_chart")); n != 2 {
		t.Fatalf("set_chart requests %d", n)
	}
}

func TestTradeFlow(t *testing.T) {
	f := newFakeDiff(t)
	e := f.exchange(t, nil)
	f.onReq = func(c *fakeWs, req tree) {
		switch req["aid"] {
		case "req_login":
			c.push(`{"trade":{"user-1":{"session":{"user_id":"user-1","trading_day":"20261207"},"accounts":{"CNY":{"balance":100000,"available":90000,"margin":10000}},"trade_more_data":false}}}`)
		case "insert_order":
			id := req["order_id"].(string)
			c.push(fmt.Sprintf(`{"trade":{"user-1":{"orders":{%q:{"order_id":%q,"exchange_id":"CZCE","instrument_id":"SR701","direction":"BUY","offset":"OPEN","volume_orign":2,"volume_left":2,"price_type":"LIMIT","limit_price":5300,"status":"ALIVE","exchange_order_id":"X1","insert_date_time":1796608800000000000,"time_condition":"GFD"}}}}}`, id, id))
		case "cancel_order":
			id := req["order_id"].(string)
			c.push(fmt.Sprintf(`{"trade":{"user-1":{"orders":{%q:{"status":"FINISHED","last_msg":"已撤单"}}}}}`, id))
		}
	}
	bal, err := e.FetchBalance(nil)
	if err != nil || bal.Total["CNY"] != 100000 || bal.Free["CNY"] != 90000 {
		t.Fatalf("balance %+v %v", bal, err)
	}
	if a := bal.Assets["CNY"]; a.Equity != 100000 || a.Margin != 10000 || a.MarginFree != 90000 {
		t.Fatalf("asset %+v", a)
	}
	od, err := e.CreateOrder("SR2701", banexg.OdTypeLimit, banexg.OdSideBuy, 2, 5300, nil)
	if err != nil {
		t.Fatal(err)
	}
	if od.Status != banexg.OdStatusOpen || od.Amount != 2 || od.Offset != banexg.OffsetOpen || od.Symbol != "SR2701" && !strings.Contains(od.Symbol, "SR") {
		t.Fatalf("order %+v", od)
	}
	reqs := f.requests("insert_order")
	if len(reqs) != 1 || reqs[0]["offset"] != "OPEN" || reqs[0]["user_id"] != "user-1" || reqs[0]["volume"] != 2.0 {
		b, _ := json.Marshal(reqs)
		t.Fatalf("insert request %s", b)
	}
	open, err := e.FetchOpenOrders("", 0, 0, nil)
	if err != nil || len(open) != 1 {
		t.Fatalf("open %v %v", open, err)
	}
	cn, err := e.CancelOrder(od.ID, od.Symbol, nil)
	if err != nil || cn.Status != banexg.OdStatusCanceled {
		t.Fatalf("cancel %+v %v", cn, err)
	}
	if _, err = e.CancelOrder(od.ID, od.Symbol, nil); err == nil {
		t.Fatal("canceling a finished order must fail")
	}
	if _, err = e.CreateOrder("SR2701", banexg.OdTypeLimit, banexg.OdSideBuy, 1.5, 5300, nil); err == nil {
		t.Fatal("fractional lots must fail")
	}
}

// Position.Today is the today volume of the side; the yesterday volume is the rest
func TestPositionToday(t *testing.T) {
	e := loadedExg(t)
	s := e.session(urlTd, "default")
	s.setUser("u")
	s.st.apply([]tree{mustTree(t, `{"trade":{"u":{"positions":{"SHFE.rb2601":{"exchange_id":"SHFE","instrument_id":"rb2601","volume_long":5,"volume_long_his":2,"volume_long_today":3,"volume_long_frozen":2}}}}}`)})
	for _, p := range s.positions(nil) {
		if p.Side == "long" && (p.Contracts != 5 || p.Today != 3 || p.Frozen != 2) {
			t.Fatalf("position %+v", p)
		}
		return
	}
	t.Skip("rb2601 is not in the fixture catalog")
}

// Night sessions are listed under the trading day they settle in; the eve of a holiday has none.
func TestCalendarNightSessions(t *testing.T) {
	e := loadedExg(t)
	at := func(y int, mo time.Month, d, h int) int64 { return time.Date(y, mo, d, h, 0, 0, 0, cst).UnixMilli() }
	// 2026-09-25 (Fri) and 10-01..10-07 are holidays: 09-24 Thu, 09-28 Mon .. 09-30 Wed, 10-08 Thu, 10-09 Fri, 10-12 Mon trade
	days, err := e.FetchCalendar("SR2701", at(2026, 9, 24, 12), at(2026, 10, 12, 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = banexg.CheckCalendar(days, cst); err != nil {
		t.Fatal(err)
	}
	byDate := map[string]*banexg.TradingDay{}
	var dates []string
	for _, d := range days {
		byDate[d.Date] = d
		dates = append(dates, d.Date)
	}
	if want := []string{"2026-09-24", "2026-09-28", "2026-09-29", "2026-09-30", "2026-10-08", "2026-10-09", "2026-10-12"}; !reflect.DeepEqual(dates, want) {
		t.Fatalf("dates %v", dates)
	}
	night := func(date string) int64 {
		if s := byDate[date].Sessions[0]; s.Kind == banexg.SessionNight {
			return s.Start
		}
		return 0
	}
	if night("2026-09-24") != at(2026, 9, 23, 21) || night("2026-09-29") != at(2026, 9, 28, 21) || night("2026-10-09") != at(2026, 10, 8, 21) {
		t.Fatal("the previous trading day's night session belongs to the day")
	}
	if night("2026-10-12") != at(2026, 10, 9, 21) {
		t.Fatal("friday night belongs to monday")
	}
	if night("2026-09-28") != 0 || night("2026-10-08") != 0 {
		t.Fatal("no night session on the eve of a holiday")
	}
	if s := byDate["2026-10-08"].Sessions; len(s) != 3 || s[0].Start != time.Date(2026, 10, 8, 9, 0, 0, 0, cst).UnixMilli() {
		t.Fatalf("day sessions %+v", s)
	}
	// by MIC or exchange code: the dates only
	byMic, err := e.FetchCalendar("XZCE", at(2026, 9, 24, 12), at(2026, 10, 12, 0), nil)
	if err != nil || len(byMic) != len(days) || byMic[0].Sessions != nil {
		t.Fatalf("dates only %v %v", byMic, err)
	}
	if _, err = e.FetchCalendar("XNYS", 0, 0, nil); err == nil {
		t.Fatal("an unknown market must fail")
	}
	// only the covered years are answered
	span, err := e.FetchCalendarSpan("SHFE", nil)
	if err != nil || span.From != "2003-01-01" || span.To != "2027-12-31" {
		t.Fatalf("span %+v %v", span, err)
	}
	days, err = e.FetchCalendar("SHFE", at(2027, 12, 30, 0), at(2028, 1, 10, 0), nil)
	if err != nil || len(days) != 2 || days[1].Date != "2027-12-31" {
		t.Fatalf("clipped to the known range: %v %v", days, err)
	}
	if days, err = e.FetchCalendar("SHFE", at(2028, 1, 3, 0), at(2028, 1, 10, 0), nil); err != nil || len(days) != 0 {
		t.Fatalf("beyond the known range: %v %v", days, err)
	}
}

// trading_time of the contract list becomes Market.Sessions; the fixture values equal the china rules, so the
// session templates (and the calendar built from them) are the same as before.
func TestMarketSessionsFromTradingTime(t *testing.T) {
	e := loadedExg(t)
	m := e.mustMarket(t, "SR2701")
	want := []banexg.SessionSpec{{Kind: banexg.SessionRegular, Start: 540, End: 615}, {Kind: banexg.SessionRegular, Start: 630, End: 690},
		{Kind: banexg.SessionRegular, Start: 810, End: 900}, {Kind: banexg.SessionNight, Start: 1260, End: 1380}}
	if m.TimeZone != "Asia/Shanghai" || !reflect.DeepEqual(m.Sessions, want) {
		t.Fatalf("sessions %s %+v", m.TimeZone, m.Sessions)
	}
	rule, err := e.rules.MapMarket("SR701", 2027)
	if err != nil || !reflect.DeepEqual(rule.Sessions, m.Sessions) {
		t.Fatalf("china rules differ: %+v %v", rule.Sessions, err)
	}
	// a listed night session past midnight, and unparsable data falling back to the rules
	c := &contract{}
	c.TradingTime.Night = [][2]string{{"21:00:00", "25:00:00"}, {"23:00:00", "02:30:00"}}
	if got := c.sessions(); len(got) != 2 || got[0].End != 1500 || got[1].End != 1590 {
		t.Fatalf("night %+v", got)
	}
	c.TradingTime.Day = [][2]string{{"bad", "10:00:00"}}
	if c.sessions() != nil {
		t.Fatal("unparsable trading_time must fall back")
	}
}

func TestMarketContractFields(t *testing.T) {
	e := loadedExg(t)
	m := e.mustMarket(t, "SR2701")
	if m.Underlying != "SR" || m.Futures == nil || m.Futures.DeliveryMonth != 202701 || m.Limits.Market.Max != 200 || m.MarginRate != 0.14 {
		t.Fatalf("future %+v %+v", m, m.Futures)
	}
	if m.Product != "SR" || m.ListingMIC() != "XZCE" || m.Rules == nil || m.Rules.CloseMode != banexg.CloseModeFlag ||
		m.Rules.PriceLimit != banexg.TriYes || m.Rules.Delivery != banexg.DeliveryPhysical || m.FeeSpec == nil || len(m.FeeSpec.Items) != 1 {
		t.Fatalf("rules %q %+v %+v", m.Product, m.Rules, m.FeeSpec)
	}
	if ms := m.MarginSpec; ms == nil || ms.InitLong != 0.14 || ms.InitShort != 0.14 {
		t.Fatalf("margin spec %+v", ms)
	}
	raw, err := os.ReadFile("testdata/symbols_sample.json")
	if err != nil {
		t.Fatal(err)
	}
	list, perr := parseContracts(raw)
	if perr != nil {
		t.Fatal(perr)
	}
	opt, perr := e.buildMarket(list["CZCE.SR709C6200"])
	if perr != nil || opt.Underlying != "CZCE.SR709" || opt.Limits.Market.Max != 5 || opt.Futures != nil || opt.MarginRate != 0 {
		t.Fatalf("option %+v %v", opt, perr)
	}
	// per-lot margin of the listing, lower-case product of SHFE, and the shared china market stays untouched
	base := &banexg.Market{ID: "rb2601", ExgReal: "XSGE", Asset: banexg.AssetFuture, Product: "rb", ContractSize: 10, Precision: &banexg.Precision{Price: 1},
		MarginSpec: &banexg.MarginSpec{InitLong: 0.13, InitShort: 0.13}, Rules: &banexg.TradeRules{PriceLimit: banexg.TriYes, LimitUpPct: 0.05}}
	rb := overlay(base, &contract{Class: classFuture, ExchangeID: "SHFE", InstrumentID: "SHFE.rb2601", ProductID: "rb", Margin: 4200})
	if rb.Product != "rb" || rb.Underlying != "rb" || rb.Settle != "CNY" || extOf(rb).exchange != "SHFE" || rb.ExgReal != "XSGE" || rb.MarginSpec.InitLongAmt != 4200 || rb.MarginSpec.InitShortAmt != 4200 || rb.MarginSpec.InitLong != 0.13 ||
		rb.Rules.CloseMode != banexg.CloseModeTodayFlag || rb.Rules.LimitUpPct != 0.05 {
		t.Fatalf("overlay %+v %+v", rb.MarginSpec, rb.Rules)
	}
	if base.MarginSpec.InitLongAmt != 0 || base.Rules.CloseMode != "" {
		t.Fatal("overlay changed the shared china market")
	}
	// the per-lot commission of the list fills in only where the rules have no fee table
	if rb.FeeSpec != nil {
		t.Fatalf("no fee in the rules and none listed: %+v", rb.FeeSpec)
	}
	listed := overlay(base, &contract{Class: classFuture, ExchangeID: "SHFE", InstrumentID: "SHFE.rb2601", ProductID: "rb", Commission: 3.5})
	if fs := listed.FeeSpec; fs == nil || fs.Currency != "CNY" || fs.Source != banexg.FeeSourceVenue || len(fs.Items) != 1 ||
		fs.Items[0].Basis != banexg.FeeBasisContract || fs.Items[0].Rate != 3.5 {
		t.Fatalf("listed commission: %+v", fs)
	}
	ruled := *base
	ruled.FeeSpec = &banexg.FeeSpec{Currency: "CNY", Items: []banexg.FeeItem{{Basis: banexg.FeeBasisNotional, Rate: 1e-4}}}
	if fs := overlay(&ruled, &contract{Class: classFuture, ExchangeID: "SHFE", InstrumentID: "SHFE.rb2601", ProductID: "rb", Commission: 3.5}).FeeSpec; fs.Items[0].Rate != 1e-4 {
		t.Fatalf("the rules win: %+v", fs)
	}
}

// The listing decides whether a contract trades, also in its delivery month.
func TestListedContractIsActive(t *testing.T) {
	m := &banexg.Market{ID: "rb2601", ExgReal: "SHFE", Active: false, ContractSize: 10, Precision: &banexg.Precision{Price: 1}}
	if !overlay(m, &contract{Class: classFuture, ExchangeID: "SHFE", InstrumentID: "SHFE.rb2601"}).Active {
		t.Fatal("listed contract inactive")
	}
}
