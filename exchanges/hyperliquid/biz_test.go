package hyperliquid

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

func TestParseMarkets(t *testing.T) {
	exg := newTestExg(t, newFake(t), nil)
	btc := exg.Markets["BTC/USDC:USDC"]
	if btc == nil || btc.ID != "BTC" || !btc.Swap || !btc.Linear || !btc.Contract || btc.Type != banexg.MarketLinear ||
		btc.Settle != "USDC" || marketAsset(btc) != 0 || marketSzDecimals(btc) != 5 || btc.Limits.Leverage.Max != 40 {
		t.Fatalf("btc: %+v", btc)
	}
	if btc.Precision.Amount != 5 || btc.Precision.Price != 1 || btc.Taker != 0.00045 || btc.Maker != 0.00015 {
		t.Fatalf("btc precision/fees: %+v %v %v", btc.Precision, btc.Taker, btc.Maker)
	}
	if m := exg.Markets["MATIC/USDC:USDC"]; m == nil || m.Active {
		t.Fatalf("delisted perp must be inactive: %+v", m)
	}
	if m := exg.Markets["kPEPE/USDC:USDC"]; m == nil || marketAsset(m) != 3 {
		t.Fatalf("kPEPE: %+v", m)
	}
	if m := exg.Markets["HPOS/USDC:USDC"]; m == nil || !extOf(m).onlyIsolated {
		t.Fatalf("HPOS must be isolated only: %+v", m)
	}
	purr := exg.Markets["PURR/USDC"]
	if purr == nil || purr.ID != "PURR/USDC" || !purr.Spot || purr.Type != banexg.MarketSpot || marketAsset(purr) != 10000 ||
		purr.Precision.Amount != 0 || purr.Precision.Price != 8 || purr.Taker != 0.0007 {
		t.Fatalf("purr: %+v", purr)
	}
	if m := exg.Markets["HYPE/USDC"]; m == nil || m.ID != "@107" || marketSzDecimals(m) != 2 {
		t.Fatalf("HYPE: %+v", m)
	}
	at107 := exg.MarketsById["@107"][0]
	if marketAsset(at107) != 10107 || !at107.Spot {
		t.Fatalf("@107: %+v", at107)
	}
	if m, err := exg.GetMarket("BTC/USDC:USDC"); err != nil || m != btc {
		t.Fatalf("GetMarket %v %v", m, err)
	}
	if m, err := exg.MapMarket("BTC", 0); err != nil || m != btc {
		t.Fatalf("MapMarket %v %v", m, err)
	}
}

func TestFetchMarketsFromServer(t *testing.T) {
	f := newFake(t)
	f.info["meta"], f.info["spotMeta"] = fixture(t, "meta.json"), fixture(t, "spotMeta.json")
	exg := newTestExg(t, f, nil)
	res, err := exg.FetchMarkets([]string{banexg.MarketSpot, banexg.MarketLinear, banexg.MarketInverse}, nil)
	if err != nil || len(res) != 8 {
		t.Fatalf("markets %d %v", len(res), err)
	}
	if res["PURR/USDC"] == nil || res["ETH/USDC:USDC"] == nil {
		t.Fatalf("missing symbols: %v", res)
	}
	res, err = exg.FetchMarkets([]string{banexg.MarketSpot}, nil)
	if err != nil || len(res) != 3 {
		t.Fatalf("spot only %d %v", len(res), err)
	}
}

func TestPriceAndAmountRules(t *testing.T) {
	cases := []struct {
		price float64
		spot  bool
		sz    int
		want  float64
	}{
		{1234.56789, false, 5, 1234.6},   // max 5 sig figs
		{12345.67, false, 5, 12346},      // 1 decimal allowed, but 6 sig figs: rounded to 5
		{123456.78, false, 5, 123457},    // whole prices are always valid
		{0.0123456, false, 0, 0.012346},  // 6 decimals (perp, szDecimals 0)
		{0.00123456, false, 0, 0.001235}, // 5 sig figs not exceeded by decimals
		{0.123456789, false, 2, 0.1235},  // decimals cap = 6-2 = 4
		{4.123456, true, 2, 4.1235},      // spot: 5 sig figs
		{0.00000123456, true, 0, 0.00000123},
		{100, false, 3, 100},
	}
	for _, c := range cases {
		if got := roundPrice(c.price, c.spot, c.sz); math.Abs(got-c.want) > 1e-12 {
			t.Errorf("roundPrice(%v,spot=%v,sz=%d)=%v want %v", c.price, c.spot, c.sz, got, c.want)
		}
	}
	exg := newTestExg(t, newFake(t), nil)
	btc := exg.Markets["BTC/USDC:USDC"]
	if amt, _ := exg.PrecAmount(btc, 0.123456789); amt != 0.12345 {
		t.Fatalf("amount %v", amt)
	}
	if px, _ := exg.PrecPrice(btc, 60123.456); px != 60124 {
		t.Fatalf("price %v", px)
	}
}

func TestBracketsAndMaintMargin(t *testing.T) {
	exg := newTestExg(t, newFake(t), nil)
	btc := exg.Markets["BTC/USDC:USDC"]
	b := brackets(btc).Brackets
	if len(b) != 2 || b[0].MaintMarginRatio != 0.0125 || b[1].MaintMarginRatio != 0.025 || b[1].Floor != 150e6 ||
		math.Abs(b[1].Cum-1875000) > 1e-6 || b[0].Capacity != 150e6 || b[1].InitialLeverage != 20 {
		t.Fatalf("brackets %+v %+v", b[0], b[1])
	}
	for notional, want := range map[float64]float64{1e6: 12500, 150e6: 1875000, 200e6: 3125000} {
		if got := maintMargin(btc, notional); math.Abs(got-want) > 1e-6 {
			t.Errorf("maint margin %v = %v want %v", notional, got, want)
		}
	}
	if mm, err := exg.CalcMaintMargin("BTC/USDC:USDC", 1e6); err != nil || mm != 12500 {
		t.Fatalf("CalcMaintMargin %v %v", mm, err)
	}
	if _, err := exg.CalcMaintMargin("PURR/USDC", 100); err == nil {
		t.Fatal("spot must not support maintenance margin")
	}
	// implicit single-tier table (ids below 50 are absent from marginTables)
	if mm := maintMargin(exg.Markets["MATIC/USDC:USDC"], 1000); mm != 25 {
		t.Fatalf("single tier %v", mm)
	}
	_, maxLev := exg.GetLeverage("BTC/USDC:USDC", 200e6, "")
	if maxLev != 20 {
		t.Fatalf("max leverage %v", maxLev)
	}
}

func TestTickersOrderBookFunding(t *testing.T) {
	f := newFake(t)
	f.info["metaAndAssetCtxs"] = fixture(t, "metaAndAssetCtxs.json")
	f.info["spotMetaAndAssetCtxs"] = fixture(t, "spotMetaAndAssetCtxs.json")
	f.info["l2Book"] = fixture(t, "l2Book.json")
	f.info["allMids"] = `{"BTC":"60000.5","ETH":"3000.25","PURR/USDC":"0.06","@107":"1.5","@999":"1"}`
	exg := newTestExg(t, f, nil)
	tk, err := exg.FetchTicker("BTC/USDC:USDC", nil)
	if err != nil || tk.Symbol != "BTC/USDC:USDC" || tk.Last != 46612.5 || tk.MarkPrice != 46604 || tk.IndexPrice != 46609 ||
		tk.BaseVolume != 116430.39975 || tk.Open != 41702 || math.Abs(tk.Percentage-11.7752) > 1e-3 {
		t.Fatalf("ticker %+v %v", tk, err)
	}
	all, err := exg.FetchTickers(nil, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("tickers %d %v", len(all), err)
	}
	sp, err := exg.FetchTickers([]string{"PURR/USDC"}, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || len(sp) != 1 || sp[0].MarkPrice != 0.063091 {
		t.Fatalf("spot tickers %+v %v", sp, err)
	}
	prices, err := banexgtest.PriceMap(exg, "", nil)
	if err != nil || len(prices) != 2 || prices["ETH/USDC:USDC"] != 3000.25 {
		t.Fatalf("prices %v %v", prices, err)
	}
	lp, err := exg.FetchLastPrices([]string{"BTC/USDC:USDC"}, nil)
	if err != nil || len(lp) != 1 || lp[0].Price != 60000.5 {
		t.Fatalf("last prices %v %v", lp, err)
	}
	book, err := exg.FetchOrderBook("BTC/USDC:USDC", 2, nil)
	if err != nil || book.Symbol != "BTC/USDC:USDC" || len(book.Bids.Price) != 2 || book.Bids.Price[0] != 46612 ||
		book.Asks.Price[0] <= book.Bids.Price[0] || book.TimeStamp == 0 {
		t.Fatalf("book %+v %v", book, err)
	}
	fr, err := exg.FetchFundingRate("ETH/USDC:USDC", nil)
	if err != nil || fr.FundingRate != 0.0000125 || fr.MarkPrice != 1431.37 || fr.NextFundingTimestamp-fr.FundingTimestamp != hourMS {
		t.Fatalf("funding %+v %v", fr, err)
	}
	frs, err := exg.FetchFundingRates(nil, nil)
	if err != nil || len(frs) != 2 {
		t.Fatalf("fundings %v %v", frs, err)
	}
}

func TestFetchOHLCVRetentionClamp(t *testing.T) {
	// the server answers each request with the minute grid inside [startTime, endTime], at most 5000 rows
	var reqs int
	tf := int64(60000)
	since := time.Now().UnixMilli()/tf*tf - 7000*tf
	handler := func(start, end int64) string {
		var rows []map[string]interface{}
		for ts := (start + tf - 1) / tf * tf; ts <= end && len(rows) < candleCap; ts += tf {
			rows = append(rows, map[string]interface{}{"t": ts, "T": ts + tf - 1, "s": "BTC", "i": "1m", "o": "1", "c": "2", "h": "3", "l": "0.5", "v": "10", "n": 7})
		}
		data, _ := json.Marshal(rows)
		return string(data)
	}
	srv := newPageServer(t, handler, &reqs)
	exg := newTestExg(t, &fakeServer{srv: srv, info: map[string]string{}}, nil)
	// only the latest 5000 candles exist: an older since is clamped, one request is enough
	kl, err := exg.FetchOHLCV("BTC/USDC:USDC", "1m", since, 6500, nil)
	if err != nil || len(kl) != candleCap {
		t.Fatalf("klines %d %v", len(kl), err)
	}
	for i := 1; i < len(kl); i++ {
		if kl[i].Time-kl[i-1].Time != tf {
			t.Fatalf("gap/dup at %d: %d", i, kl[i].Time-kl[i-1].Time)
		}
	}
	if reqs != 1 || kl[0].Close != 2 || kl[0].TradeNum != 7 || kl[0].Volume != 10 {
		t.Fatalf("reqs %d first %+v", reqs, kl[0])
	}
	for _, tf := range []string{"7x", "6h"} { // 6h is not an interval of Hyperliquid
		if _, err := exg.FetchOHLCV("BTC/USDC:USDC", tf, 0, 10, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
			t.Fatalf("invalid tf %s: %v", tf, err)
		}
	}
}

// A small limit must not crawl through history without trades one candle window at a time.
func TestOHLCVSmallLimitSkipsEmptyHistory(t *testing.T) {
	const day = 24 * 3600 * 1000
	reqs := 0
	listed := (time.Now().UnixMilli()/day - 100) * day
	srv := newPageServer(t, func(start, end int64) string {
		if end <= listed {
			return "[]"
		}
		return fmt.Sprintf(`[{"t":%d,"o":"1","h":"1","l":"1","c":"1","v":"1","n":1}]`, max(start, listed))
	}, &reqs)
	exg := newTestExg(t, &fakeServer{srv: srv, info: map[string]string{}}, nil)
	kl, err := exg.FetchOHLCV("BTC/USDC:USDC", "1d", 1, 1, nil)
	if err != nil || len(kl) != 1 || kl[0].Time < listed || reqs > 2 {
		t.Fatalf("klines %d requests %d %v", len(kl), reqs, err)
	}
}

func TestFundingHistoryPaging(t *testing.T) {
	page := 0
	srv := newPageServer(t, func(start, end int64) string {
		page++
		n := fundingPageCap
		if page == 2 {
			n = 10
		}
		rows := make([]string, n)
		for i := range rows {
			rows[i] = fmt.Sprintf(`{"coin":"BTC","fundingRate":"0.0000125","premium":"0.0001","time":%d}`, start+int64(i)*hourMS)
		}
		return "[" + strings.Join(rows, ",") + "]"
	}, new(int))
	exg := newTestExg(t, &fakeServer{srv: srv, info: map[string]string{}}, nil)
	rows, err := exg.FetchFundingRateHistory("BTC/USDC:USDC", 1000, 600, nil)
	if err != nil || len(rows) != 510 || page != 2 || rows[500].Timestamp != rows[499].Timestamp+1 {
		t.Fatalf("rows %d pages %d %v", len(rows), page, err)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := map[string]int{
		"Insufficient margin to place order. asset=0":                            errs.CodeInsufficientMargin,
		"Insufficient spot balance asset=1":                                      errs.CodeInsufficientFunds,
		"Reduce only order would increase position. asset=0":                     errs.CodeReduceOnlyRejected,
		"Order was never placed, already canceled, or filled. asset=0":           errs.CodeOrderNotFound,
		"Price must be divisible by tick size. asset=0":                          errs.CodePrecisionViolation,
		"Order must have minimum value of $10. asset=0":                          errs.CodePrecisionViolation,
		"Too many cumulative requests sent (1000 > 100) for cumulative volume 1": errs.CodeRateLimit,
		"User or API Wallet 0xabc does not exist.":                               errs.CodeAccKeyError,
		"Post only order would have immediately matched, bbo was 1@2.":           errs.CodeOrderRejected,
		"Order could not immediately match against any resting orders. asset=0":  errs.CodeOrderRejected,
		"Cannot switch leverage type with open position.":                        errs.CodePositionModeConflict,
		"Invalid leverage value":                                                 errs.CodeLeverageInvalid,
		"something new":                                                          errs.CodeExchangeError,
	}
	for msg, want := range cases {
		if got := newError(msg); got.Code != want || !strings.Contains(got.Short(), msg) {
			t.Errorf("%q -> %d (%s), want %d", msg, got.Code, got.Short(), want)
		}
	}
	if e := mapHTTPError(nil, 422, "Failed to deserialize the JSON body"); e == nil || e.Code != errs.CodeInvalidRequest {
		t.Fatalf("422: %v", e)
	}
	if e := mapHTTPError(nil, 400, `{"status":"err","response":"Insufficient margin to place order."}`); e == nil || e.Code != errs.CodeInsufficientMargin {
		t.Fatalf("4xx err body: %v", e)
	}
}

func TestClientOrderID(t *testing.T) {
	exg := newTestExg(t, newFake(t), nil)
	id := exg.BuildClientOrderID("bot1", 12345, "", true)
	if !validCloid(id) || exg.ParseClientOrderID("bot1", id) != 12345 || exg.ParseClientOrderID("other", id) != 0 {
		t.Fatalf("cloid %s", id)
	}
	if a, b := exg.BuildClientOrderID("bot1", 1, "", false), exg.BuildClientOrderID("bot1", 1, "", false); a != b {
		t.Fatal("non random id must be stable")
	}
	for _, bad := range []string{"", "0x12", "abc", "0xzz000000000000000000000000000001"} {
		if validCloid(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

// The venue answers with the candle containing startTime; the first bar returned opens at or after since.
func TestFetchOHLCVUnalignedSince(t *testing.T) {
	var reqs int
	const tf = int64(3600000)
	since := time.Now().UnixMilli()/tf*tf - 10*tf + 1234
	srv := newPageServer(t, func(start, end int64) string {
		var rows []string
		for ts := start / tf * tf; ts <= end; ts += tf {
			rows = append(rows, fmt.Sprintf(`{"t":%d,"o":"1","c":"2","h":"3","l":"0.5","v":"10","n":7}`, ts))
		}
		return "[" + strings.Join(rows, ",") + "]"
	}, &reqs)
	exg := newTestExg(t, &fakeServer{srv: srv, info: map[string]string{}}, nil)
	kl, err := exg.FetchOHLCV("BTC/USDC:USDC", "1h", since, 3, nil)
	if err != nil || len(kl) != 3 || kl[0].Time != since-1234+tf || kl[2].Time != kl[0].Time+2*tf {
		t.Fatalf("%v %v", kl, err)
	}
}
