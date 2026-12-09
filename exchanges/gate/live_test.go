package gate

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit Gate's public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Gate {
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
	symSpot = "BTC/USDT"
	symLin  = "BTC/USDT:USDT"
	symInv  = "BTC/USD:BTC"
)

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symLin, symInv} {
		m, err := exg.GetMarket(sym)
		if err != nil {
			t.Fatalf("%s: %v", sym, err)
		}
		t.Logf("%s id=%s type=%s cs=%v prec=%+v amt=%+v active=%v taker=%v", sym, m.ID, m.Type, m.ContractSize, *m.Precision, m.Limits.Amount, m.Active, m.Taker)
		if m.ID == "" || !m.Active || m.Precision.Price <= 0 {
			t.Fatalf("bad market %+v", m)
		}
	}
	lin, _ := exg.GetMarket(symLin)
	if lin.ContractSize != 0.0001 || !lin.Linear || lin.Settle != "USDT" {
		t.Fatalf("linear contract size/settle: %+v", lin)
	}
	inv, _ := exg.GetMarket(symInv)
	if inv.ContractSize != 1 || !inv.Inverse || inv.Settle != "BTC" {
		t.Fatalf("inverse: %+v", inv)
	}
	t.Logf("total markets: %d", len(exg.Markets))
}

func TestLive_TickersOHLCVBook(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symLin, symInv} {
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid {
			t.Fatalf("ticker %s: %v %+v", sym, err, tk)
		}
		t.Logf("ticker %s last=%v bid=%v ask=%v baseVol=%v quoteVol=%v pct=%v mark=%v", sym, tk.Last, tk.Bid, tk.Ask, tk.BaseVolume, tk.QuoteVolume, tk.Percentage, tk.MarkPrice)
		ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].High < ks[4].Low {
			t.Fatalf("ohlcv %s: %v %v", sym, err, ks)
		}
		t.Logf("ohlcv %s first=%+v", sym, *ks[0])
		since := time.Now().Add(-48*time.Hour).UnixMilli() / 3600000 * 3600000
		ks, err = exg.FetchOHLCV(sym, "1h", since, 0, nil)
		if err != nil || len(ks) < 40 || ks[0].Time != since {
			t.Fatalf("ohlcv since %s: %v len=%d", sym, err, len(ks))
		}
		ob, err := exg.FetchOrderBook(sym, 5, nil)
		if err != nil || ob.Asks.Depth == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
			t.Fatalf("book %s: %v %+v", sym, err, ob)
		}
		t.Logf("book %s bid=%v/%v ask=%v/%v", sym, ob.Bids.Price[0], ob.Bids.Size[0], ob.Asks.Price[0], ob.Asks.Size[0])
	}
	mk, err := exg.FetchOHLCV(symLin, "1h", 0, 3, map[string]interface{}{banexg.ParamPriceType: "mark"})
	if err != nil || len(mk) != 3 {
		t.Fatalf("mark klines: %v", err)
	}
	all, err := exg.FetchTickers(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || len(all) < 100 {
		t.Fatalf("all linear tickers: %v len=%d", err, len(all))
	}
	px, err := banexgtest.PriceMap(exg, symSpot, nil)
	if err != nil || px[symSpot] <= 0 {
		t.Fatalf("ticker price: %v %v", err, px)
	}
	lp, err := banexg.LastPrices(exg, []string{symLin, symInv}, nil)
	if err != nil || len(lp) != 2 {
		t.Fatalf("last prices: %v %v", err, lp)
	}
}

func TestLive_Funding(t *testing.T) {
	exg := liveExchange(t)
	fr, err := exg.FetchFundingRate(symLin, nil)
	if err != nil || fr.MarkPrice <= 0 || fr.FundingTimestamp <= time.Now().UnixMilli()-1000 {
		t.Fatalf("funding rate: %v %+v", err, fr)
	}
	t.Logf("funding %+v", *fr)
	all, err := exg.FetchFundingRates([]string{symLin, symInv}, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("funding rates: %v %v", err, all)
	}
	since := time.Now().Add(-5 * 24 * time.Hour).UnixMilli()
	his, err := exg.FetchFundingRateHistory(symLin, since, 0, nil)
	if err != nil || len(his) < 10 || his[0].Timestamp > his[len(his)-1].Timestamp {
		t.Fatalf("funding history: %v len=%d", err, len(his))
	}
	t.Logf("funding history n=%d first=%+v", len(his), *his[0])
}

func TestLive_Brackets(t *testing.T) {
	exg := liveExchange(t)
	if err := exg.LoadLeverageBrackets(false, nil); err != nil {
		t.Fatal(err)
	}
	cur, maxLev := exg.GetLeverage(symLin, 100000, "")
	mm, err := exg.CalcMaintMargin(symLin, 100000)
	if err != nil || mm <= 0 || maxLev <= 0 {
		t.Fatalf("brackets: %v mm=%v max=%v cur=%v", err, mm, maxLev, cur)
	}
	t.Logf("BTC/USDT:USDT 100k notional: maxLev=%v maintMargin=%v", maxLev, mm)
}

func TestLive_Ws(t *testing.T) { runPublicWs(t, liveExchange(t)) }

func runPublicWs(t *testing.T, exg *Gate) {
	defer exg.Close()
	bookS, err := exg.WatchOrderBooks([]string{symSpot}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	bookL, err := exg.WatchOrderBooks([]string{symLin}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{symLin}, nil)
	if err != nil {
		t.Fatal(err)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{symLin, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{symLin}, nil)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(20 * time.Second)
	var gotS, gotL, gotT, gotC, gotM bool
	for !(gotS && gotL && gotT && gotC && gotM) {
		select {
		case b := <-bookS:
			gotS = b.Symbol == symSpot && b.Bids.Price[0] < b.Asks.Price[0]
		case b := <-bookL:
			gotL = b.Symbol == symLin && b.Bids.Price[0] < b.Asks.Price[0] && b.Bids.Size[0] > 0
			if gotL {
				t.Logf("ws linear book bid=%v/%v", b.Bids.Price[0], b.Bids.Size[0])
			}
		case tr := <-trades:
			gotT = tr.Symbol == symLin && tr.Price > 0 && tr.Amount > 0 && (tr.Side == "buy" || tr.Side == "sell")
			t.Logf("ws trade %+v", *tr)
		case c := <-candles:
			gotC = c.Symbol == symLin && c.TimeFrame == "1m" && c.Close > 0
			t.Logf("ws candle %+v", *c)
		case m := <-marks:
			gotM = m[symLin] > 0
		case <-timeout:
			t.Fatalf("ws timeout: spot=%v lin=%v trades=%v candles=%v mark=%v", gotS, gotL, gotT, gotC, gotM)
		}
	}
	if err := exg.UnWatchTrades([]string{symLin}, nil); err != nil {
		t.Fatal(err)
	}
	if err := exg.UnWatchOrderBooks([]string{symSpot, symLin}, nil); err == nil {
		t.Log("mixed-market unwatch unexpectedly accepted")
	}
}
