package lighter

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit Lighter's public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Lighter {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	return exg
}

const (
	symPerp = "ETH/USDC:USDC"
	symSpot = "ETH/USDC"
)

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symPerp, symSpot} {
		m, err := exg.GetMarket(sym)
		if err != nil {
			t.Fatalf("%s: %v", sym, err)
		}
		t.Logf("%s id=%s type=%s prec=%+v amt=%+v cost=%+v lev=%+v", sym, m.ID, m.Type, *m.Precision, m.Limits.Amount, m.Limits.Cost, m.Limits.Leverage)
		if m.ID == "" || !m.Active || m.Precision.Price <= 0 {
			t.Fatalf("bad market %+v", m)
		}
	}
	t.Logf("total markets: %d", len(exg.Markets))
}

func TestLive_Data(t *testing.T) {
	exg := liveExchange(t)
	tk, err := exg.FetchTicker(symPerp, nil)
	if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid || tk.Last < tk.Bid*0.9 || tk.Last > tk.Ask*1.1 {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	t.Logf("ticker last=%v bid=%v ask=%v vol=%v pct=%v mark=%v", tk.Last, tk.Bid, tk.Ask, tk.BaseVolume, tk.Percentage, tk.MarkPrice)
	tks, err := exg.FetchTickers(nil, nil)
	if err != nil || len(tks) < 10 {
		t.Fatalf("tickers: %v %d", err, len(tks))
	}
	ks, err := exg.FetchOHLCV(symPerp, "1h", 0, 5, nil)
	if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time {
		t.Fatalf("ohlcv: %v %v", err, ks)
	}
	t.Logf("ohlcv last=%+v", *ks[4])
	since := time.Now().Add(-48*time.Hour).UnixMilli() / 3600000 * 3600000
	ks, err = exg.FetchOHLCV(symPerp, "1h", since, 0, nil)
	if err != nil || len(ks) < 40 {
		t.Fatalf("ohlcv since: %v len=%d", err, len(ks))
	}
	ob, err := exg.FetchOrderBook(symPerp, 5, nil)
	if err != nil || ob.Asks.Depth == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
		t.Fatalf("book: %v %+v", err, ob)
	}
	t.Logf("book bid=%v/%v ask=%v/%v", ob.Bids.Price[0], ob.Bids.Size[0], ob.Asks.Price[0], ob.Asks.Size[0])
	fr, err := exg.FetchFundingRates([]string{symPerp}, nil)
	if err != nil || len(fr) != 1 {
		t.Fatalf("funding rates: %v %v", err, fr)
	}
	t.Logf("funding %+v", *fr[0])
	hist, err := exg.FetchFundingRateHistory(symPerp, 0, 24, nil)
	if err != nil || len(hist) == 0 {
		t.Fatalf("funding history: %v %v", err, hist)
	}
	t.Logf("funding history n=%d last=%+v", len(hist), *hist[len(hist)-1])
}

// Account reads need no key: account index 242 is a public market maker account.
func TestLive_Account(t *testing.T) {
	exg := liveExchange(t)
	exg2, err := New(map[string]interface{}{banexg.OptApiKey: "242"})
	if err != nil {
		t.Fatal(err)
	}
	_ = exg
	bal, err := exg2.FetchBalance(nil)
	if err != nil || bal.Total["USDC"] <= 0 {
		t.Fatalf("balance: %v %+v", err, bal)
	}
	t.Logf("balance %+v", *bal.Assets["USDC"])
	pos, err := exg2.FetchPositions(nil, nil)
	if err != nil {
		t.Fatalf("positions: %v", err)
	}
	for _, p := range pos {
		t.Logf("position %s %s size=%v entry=%v lev=%d upl=%v", p.Symbol, p.Side, p.Contracts, p.EntryPrice, p.Leverage, p.UnrealizedPnl)
	}
}

func TestLive_WatchPublic(t *testing.T) {
	exg := liveExchange(t)
	books, err := exg.WatchOrderBooks([]string{symPerp}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{symPerp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{symPerp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var nb, nt, nm int
	var last *banexg.OrderBook
	timeout := time.After(25 * time.Second)
	for nb < 20 || nt < 1 || nm < 1 {
		select {
		case b := <-books:
			nb++
			last = b
		case <-trades:
			nt++
		case <-marks:
			nm++
		case <-timeout:
			t.Fatalf("timeout books=%d trades=%d marks=%d", nb, nt, nm)
		}
	}
	if last.Bids.Price[0] >= last.Asks.Price[0] {
		t.Fatalf("crossed book %+v %+v", last.Bids.Price, last.Asks.Price)
	}
	t.Logf("books=%d trades=%d marks=%d best=%v/%v", nb, nt, nm, last.Bids.Price[0], last.Asks.Price[0])
}
