package oanda

import (
	"os"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/log"
)

// Live smoke tests use a fxTrade Practice account: OANDA serves no data without a token (even instruments
// and prices). Run with BANEXG_LIVE=1, OANDA_TOKEN and optionally OANDA_ACCOUNT (practice only, read only).
func liveExchange(t *testing.T) *Oanda {
	t.Helper()
	banexgtest.LiveOnly(t, "OANDA_TOKEN")
	log.Setup("info", "")
	opts := map[string]interface{}{banexg.OptApiKey: os.Getenv("OANDA_TOKEN"), banexg.OptEnv: "test",
		banexg.OptNoTrade: true}
	if id := os.Getenv("OANDA_ACCOUNT"); id != "" {
		opts[banexg.OptUID] = id
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

func TestLive_MarketData(t *testing.T) {
	exg := liveExchange(t)
	m, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	eur := m["EUR/USD"]
	if eur == nil || eur.ID != "EUR_USD" || eur.Precision.Price <= 0 {
		t.Fatalf("EUR/USD market %+v", eur)
	}
	tk, err := exg.FetchTicker("EUR/USD", nil)
	if err != nil || tk.Bid <= 0 || tk.Ask < tk.Bid {
		t.Fatalf("ticker %v %+v", err, tk)
	}
	ks, err := exg.FetchOHLCV("EUR/USD", "1h", 0, 5, nil)
	if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time {
		t.Fatalf("ohlcv %v %v", err, ks)
	}
	ob, err := exg.FetchOrderBook("EUR/USD", 0, nil)
	if err != nil || ob.Bids.Depth == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
		t.Fatalf("book %v %+v", err, ob)
	}
	rates, err := exg.FetchSwapRates([]string{"EUR/USD"}, nil)
	if err != nil || len(rates) != 1 {
		t.Fatalf("swap %v %v", err, rates)
	}
	t.Logf("EUR/USD bid=%v ask=%v swap=%+v", tk.Bid, tk.Ask, rates[0])
}

func TestLive_Account(t *testing.T) {
	exg := liveExchange(t)
	bal, err := exg.FetchBalance(nil)
	if err != nil || len(bal.Total) != 1 {
		t.Fatalf("balance %v %+v", err, bal)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchPositions(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchOpenOrders("", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchIncomeHistory("", "", 0, 20, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchMyTrades("", 0, 20, nil); err != nil {
		t.Fatal(err)
	}
}
