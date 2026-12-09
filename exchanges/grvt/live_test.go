package grvt

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit GRVT public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Grvt {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(map[string]interface{}{banexg.OptEnv: "test"}) // testnet only
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

const btc = "BTC/USDT:USDT"

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	m, err := exg.GetMarket(btc)
	if err != nil {
		t.Fatal(err)
	}
	hash, dec := instrumentOf(m)
	t.Logf("%s id=%s hash=%s decimals=%d prec=%+v amt=%+v cost=%+v active=%v", m.Symbol, m.ID, hash, dec, *m.Precision, m.Limits.Amount, m.Limits.Cost, m.Active)
	if m.ID != "BTC_USDT_Perp" || !m.Linear || !m.Swap || m.Settle != "USDT" || !m.Active || hash == "" || dec != 9 || m.Precision.Price <= 0 || m.Precision.Amount <= 0 {
		t.Fatalf("bad market %+v", m)
	}
	var equity int
	for _, mk := range exg.Markets {
		if mk.Asset == banexg.AssetStock {
			equity++
		}
	}
	t.Logf("markets=%d equity=%d", len(exg.Markets), equity)
	if len(exg.Markets) < 20 {
		t.Fatalf("too few markets: %d", len(exg.Markets))
	}
}

func TestLive_Tickers(t *testing.T) {
	exg := liveExchange(t)
	tk, err := exg.FetchTicker(btc, nil)
	if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid || tk.MarkPrice <= 0 || tk.High < tk.Low {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	t.Logf("ticker last=%v bid=%v ask=%v baseVol=%v quoteVol=%v pct=%v mark=%v oi=%v", tk.Last, tk.Bid, tk.Ask, tk.BaseVolume, tk.QuoteVolume, tk.Percentage, tk.MarkPrice, tk.OpenInterest)
	if time.Now().UnixMilli()-tk.TimeStamp > 60000 {
		t.Fatalf("stale ticker timestamp %d", tk.TimeStamp)
	}
	list, err := exg.FetchTickers([]string{btc, "ETH/USDT:USDT"}, nil)
	if err != nil || len(list) != 2 {
		t.Fatalf("tickers: %v %v", err, list)
	}
	prices, err := banexgtest.PriceMap(exg, btc, nil)
	if err != nil || prices[btc] <= 0 {
		t.Fatalf("price: %v %v", err, prices)
	}
}

func TestLive_OHLCV(t *testing.T) {
	exg := liveExchange(t)
	ks, err := exg.FetchOHLCV(btc, "1h", 0, 5, nil)
	if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].High < ks[4].Low {
		t.Fatalf("latest: %v %v", err, ks)
	}
	t.Logf("latest 1h first=%+v last=%+v", *ks[0], *ks[4])
	since := time.Now().Add(-30*time.Hour).UnixMilli() / 3600000 * 3600000
	ks, err = exg.FetchOHLCV(btc, "1h", since, 10, nil)
	if err != nil || len(ks) != 10 || ks[0].Time != since || ks[9].Time != since+9*3600000 {
		t.Fatalf("since window: %v len=%d %v", err, len(ks), ks)
	}
	// more than one page of 1m candles walks the cursor-less backward paging
	ks, err = exg.FetchOHLCV(btc, "1m", 0, 1200, nil)
	if err != nil || len(ks) != 1200 {
		t.Fatalf("1m x1200: %v len=%d", err, len(ks))
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].Time != ks[i-1].Time+60000 && ks[i].Time <= ks[i-1].Time {
			t.Fatalf("not ascending at %d: %d %d", i, ks[i-1].Time, ks[i].Time)
		}
	}
}

func TestLive_BookAndFunding(t *testing.T) {
	exg := liveExchange(t)
	ob, err := exg.FetchOrderBook(btc, 10, nil)
	if err != nil || ob.Asks.Depth == 0 || len(ob.Bids.Price) == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
		t.Fatalf("book: %v %+v", err, ob)
	}
	t.Logf("book bid=%v/%v ask=%v/%v levels=%d/%d", ob.Bids.Price[0], ob.Bids.Size[0], ob.Asks.Price[0], ob.Asks.Size[0], len(ob.Bids.Price), len(ob.Asks.Price))
	fr, err := exg.FetchFundingRate(btc, nil)
	if err != nil || fr.MarkPrice <= 0 || fr.NextFundingTimestamp <= time.Now().UnixMilli() || fr.FundingRate > 0.01 || fr.FundingRate < -0.01 {
		t.Fatalf("funding: %v %+v", err, fr)
	}
	t.Logf("funding rate=%v interval=%s next=%d", fr.FundingRate, fr.Interval, fr.NextFundingTimestamp)
	hist, err := exg.FetchFundingRateHistory(btc, 0, 5, nil)
	if err != nil || len(hist) == 0 || len(hist) > 5 {
		t.Fatalf("history: %v %v", err, hist)
	}
	for i := 1; i < len(hist); i++ {
		if hist[i].Timestamp <= hist[i-1].Timestamp {
			t.Fatalf("history not ascending: %v", hist)
		}
	}
	t.Logf("funding history n=%d last=%+v", len(hist), *hist[len(hist)-1])
}

func TestLive_WsBookAndCandle(t *testing.T) {
	exg := liveExchange(t)
	books, err := exg.WatchOrderBooks([]string{btc}, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{btc, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.WatchTrades([]string{btc}, nil); err != nil { // trades are not awaited: they may not happen in the window
		t.Fatal(err)
	}
	var gotBook, gotCandle bool
	deadline := time.After(20 * time.Second)
	for !gotBook || !gotCandle {
		select {
		case ob := <-books:
			if ob.Symbol != btc || len(ob.Bids.Price) == 0 || len(ob.Asks.Price) == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] || len(ob.Bids.Price) > 10 {
				t.Fatalf("bad ws book %+v", ob)
			}
			if !gotBook {
				t.Logf("ws book bid=%v ask=%v levels=%d ts=%d", ob.Bids.Price[0], ob.Asks.Price[0], len(ob.Bids.Price), ob.TimeStamp)
			}
			gotBook = true
		case k := <-candles:
			if k.Symbol != btc || k.TimeFrame != "1m" || k.High < k.Low || k.Time <= 0 {
				t.Fatalf("bad ws candle %+v", k)
			}
			if !gotCandle {
				t.Logf("ws candle %+v", k)
			}
			gotCandle = true
		case <-deadline:
			t.Fatalf("timeout: book=%v candle=%v", gotBook, gotCandle)
		}
	}
	if err = exg.UnWatchOrderBooks([]string{btc}, nil); err != nil {
		t.Fatal(err)
	}
	if err = exg.UnWatchTrades([]string{btc}, nil); err != nil {
		t.Fatal(err)
	}
	if err = exg.UnWatchOHLCVs([][2]string{{btc, "1m"}}, nil); err != nil {
		t.Fatal(err)
	}
}
