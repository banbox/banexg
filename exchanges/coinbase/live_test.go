package coinbase

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg/log"
)

// Live smoke tests hit Coinbase's public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Coinbase {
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

const symBTC = "BTC/USD"

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	m, err := exg.GetMarket(symBTC)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s id=%s prec=%+v amt=%+v cost=%+v active=%v", symBTC, m.ID, *m.Precision, m.Limits.Amount, m.Limits.Cost, m.Active)
	if m.ID != "BTC-USD" || !m.Active || m.Precision.Price <= 0 || m.Precision.Amount <= 0 {
		t.Fatalf("bad market %+v", m)
	}
	t.Logf("total markets: %d", len(exg.Markets))
	if len(exg.Markets) < 100 {
		t.Fatal("too few markets")
	}
}

func TestLive_TickersOHLCVBook(t *testing.T) {
	exg := liveExchange(t)
	tk, err := exg.FetchTicker(symBTC, nil)
	if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid || tk.BaseVolume <= 0 {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	t.Logf("ticker last=%v bid=%v ask=%v baseVol=%v pct=%v", tk.Last, tk.Bid, tk.Ask, tk.BaseVolume, tk.Percentage)
	all, err := exg.FetchTickers([]string{symBTC, "ETH/USD"}, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("tickers: %v %d", err, len(all))
	}
	px, err := banexgtest.PriceMap(exg, symBTC, nil)
	if err != nil || px[symBTC] <= 0 {
		t.Fatalf("price: %v %v", err, px)
	}
	ks, err := exg.FetchOHLCV(symBTC, "1h", 0, 5, nil)
	if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].High < ks[4].Low {
		t.Fatalf("ohlcv: %v %v", err, ks)
	}
	t.Logf("ohlcv last=%+v", *ks[4])
	since := time.Now().Add(-6*24*time.Hour).UnixMilli() / 3600000 * 3600000
	ks, err = exg.FetchOHLCV(symBTC, "1h", since, 0, nil) // 144 candles, one window
	if err != nil || len(ks) < 140 || ks[0].Time != since {
		t.Fatalf("ohlcv since: %v len=%d", err, len(ks))
	}
	ks, err = exg.FetchOHLCV(symBTC, "1m", 0, 800, nil) // three windows
	if err != nil || len(ks) != 800 {
		t.Fatalf("ohlcv 800: %v len=%d", err, len(ks))
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].Time-ks[i-1].Time != 60000 {
			t.Logf("1m gap at %d: %d -> %d", i, ks[i-1].Time, ks[i].Time) // quiet minutes may be missing
			break
		}
	}
	ob, err := exg.FetchOrderBook(symBTC, 5, nil)
	if err != nil || len(ob.Asks.Price) != 5 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
		t.Fatalf("book: %v %+v", err, ob)
	}
	t.Logf("book bid=%v/%v ask=%v/%v", ob.Bids.Price[0], ob.Bids.Size[0], ob.Asks.Price[0], ob.Asks.Size[0])
}

func TestLive_Ws(t *testing.T) {
	exg := liveExchange(t)
	defer exg.Close()
	books, err := exg.WatchOrderBooks([]string{symBTC, "ETH/USD"}, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{symBTC}, nil)
	if err != nil {
		t.Fatal(err)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{symBTC, "5m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.WatchOHLCVs([][2]string{{symBTC, "1m"}}, nil); err == nil {
		t.Fatal("1m ws candles must be rejected")
	}
	timeout := time.After(25 * time.Second)
	seen := map[string]int{}
	var gotT, gotC bool
	for !(gotT && gotC && seen[symBTC] >= 20 && seen["ETH/USD"] >= 20) {
		select {
		case b := <-books:
			bid, bidSize := b.Bids.Level(0)
			ask, _ := b.Asks.Level(0)
			if bid >= ask || bidSize <= 0 {
				t.Fatalf("bad book %s: bid=%v ask=%v", b.Symbol, bid, ask)
			}
			seen[b.Symbol]++
		case tr := <-trades:
			gotT = tr.Symbol == symBTC && tr.Price > 0 && tr.Amount > 0 && (tr.Side == "buy" || tr.Side == "sell")
		case c := <-candles:
			gotC = c.Symbol == symBTC && c.TimeFrame == "5m" && c.Close > 0
		case <-timeout:
			t.Fatalf("ws timeout: books=%v trades=%v candles=%v", seen, gotT, gotC)
		}
	}
	exg.OdBookLock.Lock()
	book := exg.OrderBooks[symBTC]
	exg.OdBookLock.Unlock()
	bid, _ := book.Bids.Level(0)
	ask, _ := book.Asks.Level(0)
	t.Logf("ws book top=%v/%v", bid, ask)
	book.Bids.Lock.Lock() // the ws goroutine keeps updating the pushed book
	bidLevels := len(book.Bids.Price)
	book.Bids.Lock.Unlock()
	if bidLevels < 50 {
		t.Fatalf("expected full-depth book, got %d bids", bidLevels)
	}
	// REST and websocket books must agree on the touch within a few ticks
	rest, err := exg.FetchOrderBook(symBTC, 1, nil)
	if err != nil || rest.Bids.Price[0] <= 0 {
		t.Fatalf("rest book: %v", err)
	}
	wsBid, _ := book.Bids.Level(0)
	if d := wsBid - rest.Bids.Price[0]; d > 50 || d < -50 {
		t.Fatalf("ws/rest bid differ: %v vs %v", wsBid, rest.Bids.Price[0])
	}
	if err := exg.UnWatchTrades([]string{symBTC}, nil); err != nil {
		t.Fatal(err)
	}
	if err := exg.UnWatchOrderBooks([]string{symBTC, "ETH/USD"}, nil); err != nil {
		t.Fatal(err)
	}
}
