package webull

import (
	"os"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/log"
)

// Live smoke tests need BANEXG_LIVE=1 and an app key pair (WEBULL_APP_KEY / WEBULL_APP_SECRET, optional
// WEBULL_SITE=hk, WEBULL_ENV=test for the sandbox, WEBULL_TOKEN for a 2FA access token, WEBULL_SYMBOL):
// every Webull endpoint, market data included, is authenticated. They are read-only; no order is placed.
func liveExchange(t *testing.T) *Webull {
	t.Helper()
	banexgtest.LiveOnly(t)
	key, secret := os.Getenv("WEBULL_APP_KEY"), os.Getenv("WEBULL_APP_SECRET")
	if key == "" || secret == "" {
		t.Skip("webull live tests need WEBULL_APP_KEY and WEBULL_APP_SECRET")
	}
	log.Setup("info", "")
	opts := map[string]interface{}{banexg.OptApiKey: key, banexg.OptApiSecret: secret, banexg.OptToken: os.Getenv("WEBULL_TOKEN"),
		banexg.OptSite: os.Getenv("WEBULL_SITE"), banexg.OptEnv: os.Getenv("WEBULL_ENV"), banexg.OptSymbols: []string{liveSymbol()}}
	exg, err := New(opts)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	return exg
}

func liveSymbol() string {
	if s := os.Getenv("WEBULL_SYMBOL"); s != "" {
		return s
	}
	return "AAPL.US"
}

func TestLive_MarketData(t *testing.T) {
	exg := liveExchange(t)
	sym := liveSymbol()
	tk, err := exg.FetchTicker(sym, nil)
	if err != nil || tk.Last <= 0 {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	ks, err := exg.FetchOHLCV(sym, "1d", 0, 30, nil)
	if err != nil || len(ks) == 0 || ks[0].Time >= ks[len(ks)-1].Time {
		t.Fatalf("ohlcv: %v %d", err, len(ks))
	}
	if _, err = exg.FetchOrderBook(sym, 1, nil); err != nil {
		t.Fatalf("book: %v", err)
	}
}

func TestLive_Account(t *testing.T) {
	exg := liveExchange(t)
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatalf("balance: %v", err)
	}
	if _, err := exg.FetchPositions(nil, nil); err != nil {
		t.Fatalf("positions: %v", err)
	}
	if _, err := exg.FetchOpenOrders("", 0, 0, nil); err != nil {
		t.Fatalf("open orders: %v", err)
	}
}
