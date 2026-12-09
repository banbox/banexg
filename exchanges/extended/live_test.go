package extended

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit the public endpoints of Extended (no keys, no orders). Run with BANEXG_LIVE=1.

func liveExchange(t *testing.T) *Extended {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = banexgtest.RetryOnce(t, func() (banexg.MarketMap, *errs.Error) { return exg.LoadMarkets(false, nil) }); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

const btc = "BTC/USD:USD"

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	m, err := exg.GetMarket(btc)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s id=%s prec=%+v amt=%+v lev=%+v active=%v", m.Symbol, m.ID, *m.Precision, m.Limits.Amount, m.Limits.Leverage, m.Active)
	if m.ID != "BTC-USD" || !m.Linear || !m.Swap || !m.Active || m.Precision.Price <= 0 || m.Precision.Amount <= 0 || m.Limits.Leverage.Max < 2 {
		t.Fatalf("bad market %+v", m)
	}
	if l2, rfq, err := l2Of(m); err != nil || rfq || l2.SyntheticResolution <= 0 || l2.CollateralID == "" {
		t.Fatalf("l2: %v %+v rfq=%v", err, l2, rfq)
	}
	t.Logf("markets=%d", len(exg.Markets))
	if len(exg.Markets) < 20 {
		t.Fatalf("too few markets: %d", len(exg.Markets))
	}
}

func TestLive_TickersFundingDomain(t *testing.T) {
	exg := liveExchange(t)
	tk, err := banexgtest.RetryOnce(t, func() (*banexg.Ticker, *errs.Error) { return exg.FetchTicker(btc, nil) })
	if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid || tk.MarkPrice <= 0 {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	all, err := exg.FetchTickers(nil, nil)
	if err != nil || len(all) < 20 {
		t.Fatalf("tickers: %v %d", err, len(all))
	}
	fr, err := exg.FetchFundingRate(btc, nil)
	if err != nil || fr.MarkPrice <= 0 || fr.NextFundingTimestamp <= fr.Timestamp-3600000 {
		t.Fatalf("funding: %v %+v", err, fr)
	}
	d, err := exg.signingDomain()
	if err != nil || d.Name != "Perpetuals" || d.ChainID != "SN_MAIN" || d.Revision != 1 {
		t.Fatalf("domain: %v %+v", err, d)
	}
	t.Logf("last=%v mark=%v rate=%v next=%d domain=%+v", tk.Last, tk.MarkPrice, fr.FundingRate, fr.NextFundingTimestamp, *d)
}

func TestLive_OHLCVBookFunding(t *testing.T) {
	exg := liveExchange(t)
	ks, err := exg.FetchOHLCV(btc, "1h", 0, 30, nil)
	if err != nil || len(ks) != 30 {
		t.Fatalf("ohlcv: %v %d", err, len(ks))
	}
	for i, k := range ks {
		if k.High < k.Low || k.Open > k.High || k.Close < k.Low || k.Volume < 0 || i > 0 && k.Time-ks[i-1].Time != 3600000 {
			t.Fatalf("bad kline %d %+v", i, k)
		}
	}
	// a window longer than the per request cap of the API (2800 bars)
	long, err := exg.FetchOHLCV(btc, "1m", time.Now().Add(-72*time.Hour).UnixMilli(), 4000, nil)
	if err != nil || len(long) != 4000 {
		t.Fatalf("long ohlcv: %v %d", err, len(long))
	}
	for i := 1; i < len(long); i++ {
		if long[i].Time-long[i-1].Time != 60000 {
			t.Fatalf("klines must be contiguous and ascending: %d", i)
		}
	}
	mk, err := exg.FetchOHLCV(btc, "1h", 0, 5, map[string]interface{}{banexg.ParamPriceType: "mark"})
	if err != nil || len(mk) != 5 {
		t.Fatalf("mark ohlcv: %v %d", err, len(mk))
	}
	ob, err := exg.FetchOrderBook(btc, 10, nil)
	bid, _ := ob.Bids.Level(0)
	ask, _ := ob.Asks.Level(0)
	if err != nil || len(ob.Bids.Price) != 10 || bid <= 0 || bid >= ask {
		t.Fatalf("book: %v %+v", err, ob)
	}
	hist, err := exg.FetchFundingRateHistory(btc, 0, 5, nil)
	if err != nil || len(hist) != 5 || hist[0].Timestamp >= hist[4].Timestamp {
		t.Fatalf("funding history: %v %d", err, len(hist))
	}
}

func TestLive_WatchPublic(t *testing.T) {
	exg := liveExchange(t)
	books, err := banexgtest.RetryOnce(t, func() (chan *banexg.OrderBook, *errs.Error) { return exg.WatchOrderBooks([]string{btc}, 5, nil) })
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{btc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{btc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var first *banexg.OrderBook
	// the first push is the snapshot, later ones are deltas on the same object
	for i := 0; i < 5; i++ {
		select {
		case ob := <-books:
			if first == nil {
				first = ob
			} else if ob != first {
				t.Fatal("book pushes must be the same object")
			}
			bid, _ := ob.Bids.Level(0)
			ask, _ := ob.Asks.Level(0)
			t.Logf("book bid=%v ask=%v nonce=%d", bid, ask, ob.Nonce)
			if ob.Symbol != btc || bid <= 0 || bid >= ask {
				t.Fatalf("bad book %+v", ob)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("no book push")
		}
	}
	select {
	case mp := <-marks:
		t.Logf("mark %v", mp)
		if mp[btc] <= 0 {
			t.Fatalf("bad mark %v", mp)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no mark price push")
	}
	select {
	case tr := <-trades:
		t.Logf("trade %+v", *tr)
		if tr.Symbol != btc || tr.Price <= 0 || tr.Amount <= 0 || tr.ID == "" {
			t.Fatalf("bad trade %+v", tr)
		}
	case <-time.After(45 * time.Second):
		t.Log("no trade within 45s (quiet market); book and mark streams prove the connections")
	}
	if err = exg.UnWatchTrades([]string{btc}, nil); err != nil {
		t.Fatal(err)
	}
	if err = exg.UnWatchOrderBooks([]string{btc}, nil); err != nil {
		t.Fatal(err)
	}
}
