package pacifica

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
)

// Live smoke tests hit the public mainnet API (no keys, read-only). Run with BANEXG_LIVE=1.
func liveExg(t *testing.T) *Pacifica {
	t.Helper()
	banexgtest.LiveOnly(t)
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptMarketType: banexg.MarketLinear, banexg.OptContractType: banexg.MarketSwap})
	if err != nil {
		t.Fatal(err)
	}
	return exg
}

const btc = "BTC/USDC:USDC"

func TestLivePublicRest(t *testing.T) {
	exg := liveExg(t)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := markets[btc]
	if !ok || !m.Swap || m.Limits.Leverage.Max <= 0 || m.Precision.Price <= 0 {
		t.Fatalf("BTC perp missing: %+v", m)
	}
	t.Logf("%d markets", len(markets))
	tk, err := exg.FetchTicker(btc, nil)
	if err != nil || tk.Last <= 0 || tk.MarkPrice <= 0 {
		t.Fatalf("ticker %+v %v", tk, err)
	}
	prices, err := banexgtest.PriceMap(exg, btc, nil)
	if err != nil || prices[btc] <= 0 {
		t.Fatalf("price %v %v", prices, err)
	}
	book, err := exg.FetchOrderBook(btc, 5, nil)
	if err != nil || len(book.Bids.Price) != 5 || book.Bids.Price[0] >= book.Asks.Price[0] {
		t.Fatalf("book %+v %v", book, err)
	}
	ks, err := exg.FetchOHLCV(btc, "1h", 0, 24, nil)
	if err != nil || len(ks) < 20 || ks[0].Time >= ks[len(ks)-1].Time || ks[0].High < ks[0].Low {
		t.Fatalf("klines %d %v", len(ks), err)
	}
	rates, err := exg.FetchFundingRates([]string{btc}, nil)
	if err != nil || len(rates) != 1 || rates[0].NextFundingTimestamp <= rates[0].FundingTimestamp {
		t.Fatalf("funding %+v %v", rates, err)
	}
	hist, err := exg.FetchFundingRateHistory(btc, 0, 5, nil)
	if err != nil || len(hist) != 5 || hist[0].Timestamp >= hist[4].Timestamp {
		t.Fatalf("funding history %+v %v", hist, err)
	}
	lev, maxLev := exg.GetLeverage(btc, 0, "")
	mm, err := exg.CalcMaintMargin(btc, 1000)
	if err != nil || lev <= 0 || mm <= 0 || maxLev <= 0 {
		t.Fatalf("leverage %v %v mm %v %v", lev, maxLev, mm, err)
	}
	spot, err := exg.FetchTicker("SOL/USDC", map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || spot.Last <= 0 {
		t.Fatalf("spot ticker %+v %v", spot, err)
	}
}

func TestLivePublicWs(t *testing.T) {
	exg := liveExg(t)
	defer exg.Close()
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	books, err := exg.WatchOrderBooks([]string{btc}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	klines, err := exg.WatchOHLCVs([][2]string{{btc, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{btc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(30 * time.Second)
	var gotBook, gotKline, gotMark bool
	for !(gotBook && gotKline && gotMark) {
		select {
		case b := <-books:
			if len(b.Bids.Price) == 0 || b.Bids.Price[0] >= b.Asks.Price[0] {
				t.Fatalf("bad book %+v", b)
			}
			gotBook = true
		case k := <-klines:
			if k.Symbol != btc || k.TimeFrame != "1m" || k.High < k.Low || k.Open <= 0 {
				t.Fatalf("bad kline %+v", k)
			}
			gotKline = true
		case m := <-marks:
			if m[btc] <= 0 {
				t.Fatalf("bad mark %v", m)
			}
			gotMark = true
		case <-timeout:
			t.Fatalf("ws timeout book=%v kline=%v mark=%v", gotBook, gotKline, gotMark)
		}
	}
}

// Trade frames only appear when somebody trades: this test is informative, it never fails on silence.
func TestLivePublicWsTrades(t *testing.T) {
	exg := liveExg(t)
	defer exg.Close()
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{btc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case tr := <-trades:
		if tr.Price <= 0 || tr.Amount <= 0 || tr.Symbol != btc {
			t.Fatalf("bad trade %+v", tr)
		}
	case <-time.After(60 * time.Second):
		t.Log("no BTC trade within 60s")
	}
}
