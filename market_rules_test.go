package banexg

import (
	"testing"
	"time"
)

func TestTriAndTradeRules(t *testing.T) {
	var zero Tri
	if zero.Known() || !zero.Or(true) || zero.Or(false) || TriOf(true) != TriYes || TriOf(false) != TriNo || TriNo.Or(true) {
		t.Fatal("tri")
	}
	var nilRules *TradeRules
	if _, ok := nilRules.SellLock(); ok {
		t.Fatal("nil rules must be unknown")
	}
	def := &TradeRules{SellLockDays: Days(1), ShortSell: TriNo, PriceLimit: TriYes, LimitUpPct: 0.1, LimitDownPct: 0.1,
		OddLot: OddLotCloseAll, MinBuyQty: 100, BuyQtyStep: 100, SettleDays: Days(1), StampDuty: TriYes}
	got := (&TradeRules{SellLockDays: Days(0), StampDuty: TriNo}).Merge(def)
	if n, ok := got.SellLock(); !ok || n != 0 {
		t.Fatalf("known T+0 must survive the merge: %d %v", n, ok)
	}
	if got.StampDuty != TriNo || got.ShortSell != TriNo || got.LimitUpPct != 0.1 || got.MinBuyQty != 100 || got.OddLot != OddLotCloseAll {
		t.Fatalf("merge: %+v", got)
	}
	if n, ok := got.Settle(); !ok || n != 1 {
		t.Fatalf("settle: %d %v", n, ok)
	}
	cp := nilRules.Merge(def)
	*cp.SellLockDays = 5
	if *def.SellLockDays != 1 {
		t.Fatal("merge must copy the defaults")
	}
}

func TestFeeItemAndMakerTaker(t *testing.T) {
	ct := 0.0
	item := FeeItem{Type: FeeExchange, Basis: FeeBasisContract, Rate: 3, CloseToday: &ct}
	if item.RateOf("") != 3 || item.RateOf(OffsetOpen) != 3 || item.RateOf(OffsetClose) != 3 || item.RateOf(OffsetCloseToday) != 0 {
		t.Fatal("close today free")
	}
	cl := 1.5
	item = FeeItem{Rate: 3, Close: &cl}
	if item.RateOf(OffsetCloseToday) != 1.5 || item.RateOf(OffsetCloseYesterday) != 1.5 || item.RateOf(OffsetOpen) != 3 {
		t.Fatal("close-today falls back to close")
	}
	m := &Market{}
	if _, _, known := m.MakerTaker(); known {
		t.Fatal("zero rates without a spec are unknown")
	}
	m.FeeSpec = &FeeSpec{RatesKnown: true}
	if _, _, known := m.MakerTaker(); !known {
		t.Fatal("vouched zero is known")
	}
	if _, taker, known := (&Market{Taker: 0.001}).MakerTaker(); !known || taker != 0.001 {
		t.Fatal("non-zero is known")
	}
}

func TestExchangeMIC(t *testing.T) {
	for in, want := range map[string]string{"SHFE": "XSGE", "XSGE": "XSGE", "CME": "XCME", "XNAS": "XNAS", "CZCE": "XZCE",
		"XZZZ": "XZZZ", "": "", "binance": "", "NYMEX": "XNYM"} {
		if got := ExchangeMIC(in); got != want {
			t.Errorf("ExchangeMIC(%q)=%q want %q", in, got, want)
		}
	}
	m := &Market{ExgReal: "DCE"}
	if m.ListingMIC() != "XDCE" || m.CalendarMIC() != "XDCE" {
		t.Fatal("listing mic")
	}
	m = &Market{Calendar: "XSHG"}
	if m.ListingMIC() != "" || m.CalendarMIC() != "XSHG" {
		t.Fatal("calendar mic")
	}
}

func TestStdFinItems(t *testing.T) {
	items := map[string]float64{"total_revenue": 5, "total_mv": 2, "dv_ratio": 3, "other": 7, "n_income": 1, "net_income": 9, "c_pay": 4}
	StdFinItems(items, map[string]FinField{"total_revenue": {Std: FinRevenue}, "total_mv": {Std: FinMarketCap, Scale: 10000},
		"dv_ratio": {Std: FinDividendYield, Scale: 0.01}, "n_income": {Std: FinNetIncome}, "c_pay": {Std: FinCapex, Scale: -1}, "missing": {Std: FinPE}})
	if items[FinRevenue] != 5 || items[FinMarketCap] != 20000 || items[FinDividendYield] != 0.03 || items["other"] != 7 || items[FinCapex] != -4 {
		t.Fatalf("mapped: %v", items)
	}
	if _, ok := items["total_revenue"]; ok {
		t.Fatal("source name must be replaced")
	}
	if items[FinNetIncome] != 9 || items["n_income"] != 1 {
		t.Fatalf("an existing standard field is not overwritten: %v", items)
	}
}

func calDay(date string, sess ...*TradingSession) *TradingDay {
	return &TradingDay{Date: date, Sessions: sess}
}

func TestNormCalendar(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	at := func(date string, min int) int64 { return ClockMS(date, loc, min) }
	ses := func(kind, date string, start, end int) *TradingSession {
		return &TradingSession{Kind: kind, Start: at(date, start), End: at(date, end)}
	}
	// unsorted, duplicated days and sessions, touching pieces
	in := []*TradingDay{
		calDay("2026-01-06", ses(SessionRegular, "2026-01-06", 780, 900), ses(SessionRegular, "2026-01-06", 540, 690)),
		nil,
		calDay("2026-01-05", ses(SessionRegular, "2026-01-05", 540, 600), ses(SessionRegular, "2026-01-05", 600, 690)),
		{Date: "2026-01-06", HalfDay: true, Sessions: []*TradingSession{ses(SessionRegular, "2026-01-06", 540, 690),
			ses(SessionNight, "2026-01-05", 1260, 1500)}},
	}
	out, err := NormCalendar(in, loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Date != "2026-01-05" || len(out[0].Sessions) != 1 || out[0].Sessions[0].End != at("2026-01-05", 690) {
		t.Fatalf("day 1: %+v", out[0])
	}
	d := out[1]
	if !d.HalfDay || len(d.Sessions) != 3 || d.Sessions[0].Kind != SessionNight || d.Sessions[1].Start != at("2026-01-06", 540) ||
		d.Sessions[2].Start != at("2026-01-06", 780) {
		t.Fatalf("day 2: %+v", d)
	}
	if in[0].Sessions[0].Start != at("2026-01-06", 780) {
		t.Fatal("input must stay untouched")
	}
	// a day session through midnight is cut, later pieces become their own days
	out, err = NormCalendar([]*TradingDay{calDay("2026-01-05", &TradingSession{Kind: SessionRegular, Start: at("2026-01-05", 60), End: at("2026-01-07", 120)})}, loc)
	if err != nil || len(out) != 3 || out[0].Sessions[0].End != at("2026-01-06", 0) || out[1].Sessions[0].End != at("2026-01-07", 0) ||
		out[2].Date != "2026-01-07" || out[2].Sessions[0].End != at("2026-01-07", 120) {
		t.Fatalf("split: %v %+v", err, out)
	}
	for name, bad := range map[string][]*TradingDay{
		"end before start": {calDay("2026-01-05", ses(SessionRegular, "2026-01-05", 600, 540))},
		"unknown kind":     {calDay("2026-01-05", ses("lunch", "2026-01-05", 540, 600))},
		"bad date":         {calDay("20260105", ses(SessionRegular, "2026-01-05", 540, 600))},
		"night under its start date": {calDay("2026-01-05", ses(SessionRegular, "2026-01-05", 540, 900), ses(SessionNight, "2026-01-05", 1260, 1500)),
			calDay("2026-01-06", ses(SessionRegular, "2026-01-06", 540, 900))},
		"mixed empty": {calDay("2026-01-05"), calDay("2026-01-06", ses(SessionRegular, "2026-01-06", 540, 900))},
	} {
		if _, err := NormCalendar(bad, loc); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// dates only is a valid answer
	if out, err = NormCalendar([]*TradingDay{calDay("2026-01-06"), calDay("2026-01-05"), calDay("2026-01-05")}, loc); err != nil || len(out) != 2 || out[0].Date != "2026-01-05" {
		t.Fatalf("dates only: %v %+v", err, out)
	}
	if err := CheckCalendar([]*TradingDay{calDay("2026-01-06"), calDay("2026-01-05")}, loc); err == nil {
		t.Fatal("unsorted days pass the check")
	}
}

func TestExpandSessions(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	specs := []SessionSpec{{Kind: SessionRegular, Start: 540, End: 900}, {Kind: SessionNight, Start: 1260, End: 1500}}
	// 2025-12-31 Wed, 2026-01-01 Thu holiday, 2026-01-02 Fri, weekend, 2026-01-05 Mon
	dates := []string{"2025-12-31", "2026-01-02", "2026-01-05"}
	days := ExpandSessions(specs, loc, dates, "2025-12-30", false)
	out, err := NormCalendar(days, loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(out[0].Sessions) != 2 || out[0].Sessions[0].Start != ClockMS("2025-12-30", loc, 1260) {
		t.Fatalf("night of the previous trading day: %+v", out[0])
	}
	if len(out[1].Sessions) != 1 || out[1].Sessions[0].Kind != SessionRegular {
		t.Fatalf("no night session on the eve of a holiday: %+v", out[1])
	}
	if len(out[2].Sessions) != 2 || out[2].Sessions[0].Start != ClockMS("2026-01-02", loc, 1260) {
		t.Fatalf("friday night belongs to monday: %+v", out[2])
	}
	days = ExpandSessions(specs, loc, dates, "", true)
	if len(days[0].Sessions) != 1 || len(days[1].Sessions) != 2 {
		t.Fatalf("unknown prev / eve of holiday kept: %+v %+v", days[0], days[1])
	}
	span := DateSpanOf(ClockMS("2026-01-01", loc, 0), ClockMS("2026-01-02", loc, 0), loc)
	if got := span.Clip(days); len(got) != 1 || got[0].Date != "2026-01-02" {
		t.Fatalf("clip: %+v", got)
	}
	if !(CalendarSpan{}).Contains("2026-01-01") || (CalendarSpan{To: "2025-12-31"}).Contains("2026-01-01") {
		t.Fatal("span bounds")
	}
}

func TestExchangeRules(t *testing.T) {
	if CNBoardOf("XSHG", "688981") != BoardSTAR || CNBoardOf("XSHG", "600519") != BoardMain || CNBoardOf("XSHE", "300750") != BoardChiNext ||
		CNBoardOf("XSHE", "000001") != BoardMain || CNBoardOf("BJSE", "920001") != BoardBSE || CNBoardOf("XHKG", "0700") != "" {
		t.Fatal("boards")
	}
	star := ExchangeRules("XSHG", AssetStock, BoardSTAR, "")
	if n, ok := star.SellLock(); !ok || n != 1 || star.MinBuyQty != 200 || star.BuyQtyStep != 1 || star.LimitUpPct != 0.2 || star.ShortSell != TriNo {
		t.Fatalf("star: %+v", star)
	}
	if bse := ExchangeRules("BJSE", AssetStock, "", ""); bse.MinBuyQty != 100 || bse.BuyQtyStep != 1 || bse.LimitDownPct != 0.3 {
		t.Fatalf("bse: %+v", bse)
	}
	etf := ExchangeRules("XSHE", AssetETF, "", "")
	if _, ok := etf.SellLock(); ok || etf.StampDuty != TriNo || etf.TransferFee != TriNo || etf.LimitUpPct != 0 {
		t.Fatalf("etf T+N depends on the fund: %+v", etf)
	}
	if r := ExchangeRules("SHFE", AssetFuture, "", "rb"); r.CloseMode != CloseModeTodayFlag || r.Delivery != DeliveryPhysical || r.ShortSell != TriYes {
		t.Fatalf("shfe by code: %+v", r)
	}
	if r := ExchangeRules("CCFX", AssetFuture, "", "IF"); r.CloseMode != CloseModeFlag || r.Delivery != DeliveryCash {
		t.Fatalf("cffex: %+v", r)
	}
	if r := ExchangeRules("XDCE", AssetFuture, "", "l"); r.Delivery != "" {
		t.Fatalf("dce delivery is not uniform: %+v", r)
	}
	if r := ExchangeRules("XNAS", AssetStock, "", ""); *r.SettleDays != 1 || r.PriceLimit != TriNo {
		t.Fatalf("us: %+v", r)
	}
	if ExchangeRules("XLON", AssetStock, "", "") != nil || ExchangeRules("XSHG", AssetIndex, "", "") != nil {
		t.Fatal("unrecorded exchanges and classes are unknown")
	}
	m := &Market{ExgReal: "XSHG", Asset: AssetETF, Rules: &TradeRules{SellLockDays: Days(0)}}
	ApplyExchangeRules(m)
	if n, ok := m.Rules.SellLock(); !ok || n != 0 || m.Rules.StampDuty != TriNo {
		t.Fatalf("adapter knowledge wins: %+v", m.Rules)
	}
	first := ExchangeRules("XSHG", AssetStock, "", "")
	*first.SellLockDays = 9
	if n, _ := ExchangeRules("XSHG", AssetStock, "", "").SellLock(); n != 1 {
		t.Fatal("results must be independent copies")
	}
}

func TestFinishMarket(t *testing.T) {
	perp := &Market{Base: "BTC", Contract: true, Swap: true}
	finishMarket(perp)
	if n, ok := perp.Rules.SellLock(); perp.Product != "BTC" || !ok || n != 0 || perp.Rules.ShortSell != TriYes || perp.Rules.PriceLimit != TriNo {
		t.Fatalf("crypto perp: %q %+v", perp.Product, perp.Rules)
	}
	spot := &Market{Base: "BTC", Spot: true, Asset: AssetCrypto, Rules: &TradeRules{ShortSell: TriYes}}
	finishMarket(spot)
	if spot.Product != "" || spot.Rules.ShortSell != TriYes {
		t.Fatalf("crypto spot: %q %+v", spot.Product, spot.Rules)
	}
	if plain := (&Market{Base: "ETH", Spot: true}); true {
		finishMarket(plain)
		if plain.Rules.ShortSell != TriUnknown {
			t.Fatal("spot shorting is the venue's to say")
		}
	}
	stock := &Market{ExgReal: "XSHG", Asset: AssetStock, Stock: &StockSpec{Board: BoardSTAR}}
	finishMarket(stock)
	if stock.Rules == nil || stock.Rules.MinBuyQty != 200 {
		t.Fatalf("exchange rules: %+v", stock.Rules)
	}
	fx := &Market{Asset: AssetForex}
	finishMarket(fx)
	if fx.Rules != nil {
		t.Fatal("no listing exchange: nothing is known")
	}
}
