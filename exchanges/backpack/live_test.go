package backpack

import (
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg/log"
)

// Live smoke tests hit Backpack's public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Backpack {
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
	symSpot = "SOL/USDC"
	symPerp = "SOL/USDC:USDC"
)

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symPerp, "BTC/USDC:USDC"} {
		m, err := exg.GetMarket(sym)
		if err != nil {
			t.Fatalf("%s: %v", sym, err)
		}
		t.Logf("%s id=%s type=%s prec=%+v amt=%+v lev=%+v active=%v fee=%v/%v", sym, m.ID, m.Type, *m.Precision, m.Limits.Amount, m.Limits.Leverage, m.Active, m.Maker, m.Taker)
		if m.ID == "" || !m.Active || m.Precision.Price <= 0 || m.Precision.Amount <= 0 {
			t.Fatalf("bad market %+v", m)
		}
	}
	perp, _ := exg.GetMarket(symPerp)
	if !perp.Linear || perp.Settle != "USDC" || perp.ID != "SOL_USDC_PERP" || perp.Limits.Leverage.Max < 10 {
		t.Fatalf("perp: %+v", perp)
	}
	t.Logf("total markets: %d", len(exg.Markets))
}

func TestLive_TickersOHLCVBook(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symPerp} {
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 || tk.High < tk.Low || tk.BaseVolume <= 0 {
			t.Fatalf("ticker %s: %v %+v", sym, err, tk)
		}
		t.Logf("ticker %s last=%v pct=%v baseVol=%v mark=%v index=%v", sym, tk.Last, tk.Percentage, tk.BaseVolume, tk.MarkPrice, tk.IndexPrice)
		ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].High < ks[4].Low {
			t.Fatalf("ohlcv %s: %v %v", sym, err, ks)
		}
		since := time.Now().Add(-48*time.Hour).UnixMilli() / 3600000 * 3600000
		ks, err = exg.FetchOHLCV(sym, "1h", since, 0, nil)
		if err != nil || len(ks) < 47 || ks[0].Time != since {
			t.Fatalf("ohlcv since %s: %v len=%d", sym, err, len(ks))
		}
		ob, err := exg.FetchOrderBook(sym, 5, nil)
		if err != nil || len(ob.Asks.Price) != 5 || ob.Bids.Price[0] >= ob.Asks.Price[0] || ob.Nonce <= 0 {
			t.Fatalf("book %s: %v %+v", sym, err, ob)
		}
		t.Logf("book %s bid=%v/%v ask=%v/%v nonce=%d", sym, ob.Bids.Price[0], ob.Bids.Size[0], ob.Asks.Price[0], ob.Asks.Size[0], ob.Nonce)
	}
	if ks, err := exg.FetchOHLCV(symPerp, "1m", 0, 2000, nil); err != nil || len(ks) < 1900 {
		t.Fatalf("2000 candles: %v len=%d", err, len(ks))
	}
	if ks, err := exg.FetchOHLCV(symPerp, "1h", 0, 3, map[string]interface{}{banexg.ParamPriceType: "mark"}); err != nil || len(ks) != 3 {
		t.Fatalf("mark klines: %v %v", err, ks)
	}
	all, err := exg.FetchTickers(nil, map[string]interface{}{"market": "linear"})
	if err != nil || len(all) < 50 {
		t.Fatalf("all perp tickers: %v len=%d", err, len(all))
	}
	px, err := banexgtest.PriceMap(exg, symSpot, nil)
	if err != nil || px[symSpot] <= 0 {
		t.Fatalf("ticker price: %v %v", err, px)
	}
}

func TestLive_Funding(t *testing.T) {
	exg := liveExchange(t)
	fr, err := exg.FetchFundingRate(symPerp, nil)
	if err != nil || fr.MarkPrice <= 0 || fr.NextFundingTimestamp <= time.Now().UnixMilli()-1000 {
		t.Fatalf("funding rate: %v %+v", err, fr)
	}
	t.Logf("funding %+v", *fr)
	all, err := exg.FetchFundingRates([]string{symPerp, "BTC/USDC:USDC"}, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("funding rates: %v %v", err, all)
	}
	since := time.Now().Add(-48 * time.Hour).UnixMilli()
	his, err := exg.FetchFundingRateHistory(symPerp, since, 0, nil)
	if err != nil || len(his) < 40 || his[0].Timestamp > his[len(his)-1].Timestamp {
		t.Fatalf("funding history: %v len=%d", err, len(his))
	}
	t.Logf("funding history n=%d first=%+v", len(his), *his[0])
	last, err := exg.FetchFundingRateHistory(symPerp, 0, 3, nil)
	if err != nil || len(last) != 3 || last[0].Timestamp > last[2].Timestamp {
		t.Fatalf("latest 3 funding: %v %v", err, last)
	}
}

func TestLive_Ws(t *testing.T) {
	exg := liveExchange(t)
	defer exg.Close()
	bookS, err := exg.WatchOrderBooks([]string{symSpot}, 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	bookP, err := exg.WatchOrderBooks([]string{symPerp}, 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{symPerp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{symPerp, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{symPerp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(25 * time.Second)
	var gotS, gotP, gotT, gotC, gotM bool
	updP := 0
	for !(gotS && gotP && gotT && gotC && gotM && updP >= 20) {
		select {
		case b := <-bookS:
			gotS = b.Symbol == symSpot && b.Bids.Price[0] < b.Asks.Price[0]
		case b := <-bookP:
			if b.Bids.Price[0] >= b.Asks.Price[0] {
				t.Fatalf("crossed perp book bid=%v ask=%v", b.Bids.Price[0], b.Asks.Price[0])
			}
			gotP = b.Symbol == symPerp
			updP++
		case tr := <-trades:
			gotT = tr.Symbol == symPerp && tr.Price > 0 && tr.Amount > 0 && (tr.Side == "buy" || tr.Side == "sell")
			t.Logf("ws trade %+v", *tr)
		case c := <-candles:
			gotC = c.Symbol == symPerp && c.TimeFrame == "1m" && c.Close > 0
			t.Logf("ws candle %+v", *c)
		case m := <-marks:
			gotM = m[symPerp] > 0
		case <-timeout:
			t.Fatalf("ws timeout: spot=%v perp=%v(%d upd) trades=%v candles=%v mark=%v", gotS, gotP, updP, gotT, gotC, gotM)
		}
	}
	// the streamed book must agree with a fresh snapshot around the touch
	st := exg.bookOf("SOL_USDC_PERP")
	st.lock.Lock()
	bid, ask := st.book.Bids.Price[0], st.book.Asks.Price[0]
	st.lock.Unlock()
	snap, err := exg.FetchOrderBook(symPerp, 5, nil)
	if err != nil || abs(snap.Bids.Price[0]-bid) > 0.5 || abs(snap.Asks.Price[0]-ask) > 0.5 {
		t.Fatalf("streamed book diverges from snapshot: %v ws=%v/%v rest=%v/%v", err, bid, ask, snap.Bids.Price[0], snap.Asks.Price[0])
	}
	if err := exg.UnWatchTrades([]string{symPerp}, nil); err != nil {
		t.Fatal(err)
	}
	if err := exg.UnWatchOrderBooks([]string{symSpot, symPerp}, nil); err != nil {
		t.Fatal(err)
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
