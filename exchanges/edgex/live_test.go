package edgex

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit the public edgeX endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T, opts map[string]interface{}) *Edgex {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(opts)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

// retryOnce repeats a call once after a transient connection failure.
const btc = "BTC/USDC:USDC"

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t, nil)
	if _, err := banexgtest.RetryOnce(t, func() (banexg.MarketMap, *errs.Error) { return exg.LoadMarkets(false, nil) }); err != nil {
		t.Fatal(err)
	}
	m, err := exg.GetMarket(btc)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s id=%s prec=%+v amt=%+v lev=%+v fee=%v/%v", m.Symbol, m.ID, *m.Precision, m.Limits.Amount, m.Limits.Leverage, m.Maker, m.Taker)
	if m.ID != "30000001" || !m.Linear || !m.Swap || m.Settle != "USDC" || !m.Active || m.Precision.Price <= 0 || m.Precision.Amount <= 0 {
		t.Fatalf("bad market %+v", m)
	}
	var stock, fx int
	for _, mk := range exg.Markets {
		switch mk.Asset {
		case banexg.AssetStock:
			stock++
		case banexg.AssetForex:
			fx++
		}
	}
	t.Logf("markets=%d stock=%d fx=%d", len(exg.Markets), stock, fx)
	if len(exg.Markets) < 50 {
		t.Fatalf("too few markets: %d", len(exg.Markets))
	}
}

func TestLive_TickerBookKlineFunding(t *testing.T) {
	exg := liveExchange(t, nil)
	tk, err := banexgtest.RetryOnce(t, func() (*banexg.Ticker, *errs.Error) { return exg.FetchTicker(btc, nil) })
	if err != nil || tk.Last <= 0 || tk.High < tk.Low || tk.MarkPrice <= 0 {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	t.Logf("ticker last=%v mark=%v baseVol=%v quoteVol=%v pct=%v oi=%v ts=%d", tk.Last, tk.MarkPrice, tk.BaseVolume, tk.QuoteVolume, tk.Percentage, tk.OpenInterest, tk.TimeStamp)
	for _, lim := range []int{10, 100} {
		ob, err := exg.FetchOrderBook(btc, lim, nil)
		if err != nil || len(ob.Bids.Price) == 0 || len(ob.Asks.Price) == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] || len(ob.Bids.Price) > lim {
			t.Fatalf("book limit %d: %v %+v", lim, err, ob)
		}
		t.Logf("book limit=%d bid=%v ask=%v levels=%d/%d nonce=%d", lim, ob.Bids.Price[0], ob.Asks.Price[0], len(ob.Bids.Price), len(ob.Asks.Price), ob.Nonce)
	}
	ks, err := exg.FetchOHLCV(btc, "1h", 0, 5, nil)
	if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].High < ks[4].Low {
		t.Fatalf("latest klines: %v %v", err, ks)
	}
	since := time.Now().Add(-30*time.Hour).UnixMilli() / 3600000 * 3600000
	if ks, err = exg.FetchOHLCV(btc, "1h", since, 10, nil); err != nil || len(ks) != 10 || ks[0].Time != since || ks[9].Time != since+9*3600000 {
		t.Fatalf("since window: %v len=%d %v", err, len(ks), ks)
	}
	if ks, err = exg.FetchOHLCV(btc, "1m", 0, 1200, nil); err != nil || len(ks) != 1200 {
		t.Fatalf("1m x1200: %v len=%d", err, len(ks))
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].Time <= ks[i-1].Time {
			t.Fatalf("not ascending at %d", i)
		}
	}
	fr, err := exg.FetchFundingRate(btc, nil)
	if err != nil || fr.MarkPrice <= 0 || fr.FundingRate > 0.01 || fr.FundingRate < -0.01 || fr.Interval == "" {
		t.Fatalf("funding: %v %+v", err, fr)
	}
	t.Logf("funding rate=%v interval=%s ts=%d", fr.FundingRate, fr.Interval, fr.Timestamp)
	hist, err := exg.FetchFundingRateHistory(btc, 0, 5, nil)
	if err != nil || len(hist) != 5 {
		t.Fatalf("funding history: %v %v", err, hist)
	}
	for i := 1; i < len(hist); i++ {
		if hist[i].Timestamp <= hist[i-1].Timestamp {
			t.Fatalf("history not ascending: %v", hist)
		}
	}
	list, err := exg.FetchTickers([]string{btc, "ETH/USDC:USDC"}, nil)
	if err != nil || len(list) != 2 {
		t.Fatalf("tickers: %v %v", err, list)
	}
}

// TestLive_PrivateAuthError sends invented credentials: the server must answer with an auth error that maps
// to a Go error (never a panic or a silent success).
func TestLive_PrivateAuthError(t *testing.T) {
	exg := liveExchange(t, map[string]interface{}{banexg.OptApiKey: "invalid", banexg.OptApiSecret: "invalid", banexg.OptPassword: "invalid", banexg.OptUID: "1"})
	_, err := exg.FetchBalance(nil)
	if err == nil {
		t.Fatal("expected an error for invented credentials")
	}
	t.Logf("auth error: code=%d %s", err.Code, err.Short())
}

func TestLive_WsBookAndStreams(t *testing.T) {
	exg := liveExchange(t, nil)
	books, err := banexgtest.RetryOnce(t, func() (chan *banexg.OrderBook, *errs.Error) { return exg.WatchOrderBooks([]string{btc}, 20, nil) })
	if err != nil {
		t.Fatal(err)
	}
	klines, err := exg.WatchOHLCVs([][2]string{{btc, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{btc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got, nonce int64
	var lastBid, lastAsk float64
	deadline := time.After(20 * time.Second)
	var nk, nt int
	for got < 6 {
		select {
		case ob := <-books:
			got++
			if len(ob.Bids.Price) == 0 || len(ob.Asks.Price) == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] || len(ob.Bids.Price) > 20 || ob.Nonce < nonce {
				t.Fatalf("bad ws book %+v", ob)
			}
			nonce, lastBid, lastAsk = ob.Nonce, ob.Bids.Price[0], ob.Asks.Price[0]
		case k := <-klines:
			nk++
			if k.Symbol != btc || k.TimeFrame != "1m" || k.Close <= 0 {
				t.Fatalf("bad ws kline %+v", k)
			}
		case tr := <-trades:
			nt++
			if tr.Symbol != btc || tr.Price <= 0 || tr.Amount <= 0 {
				t.Fatalf("bad ws trade %+v", tr)
			}
		case <-deadline:
			t.Fatalf("only %d book updates in 20s", got)
		}
	}
	// trades and klines depend on the market being active: report, do not require
	t.Logf("ws book updates=%d nonce=%d bid=%v ask=%v klines=%d trades=%d", got, nonce, lastBid, lastAsk, nk, nt)
	if err = exg.UnWatchOrderBooks([]string{btc}, nil); err != nil {
		t.Fatal(err)
	}
}
