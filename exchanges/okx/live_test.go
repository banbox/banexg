package okx

import (
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

// Live tests run only against OKX Demo Trading (Env=test, header x-simulated-trading: 1, wspap.okx.com).
// Public checks need OKX_LIVE=1. Private checks also need OKX_DEMO_KEY, OKX_DEMO_SECRET and OKX_DEMO_PASSPHRASE
// (demo-trading API key, never a production key). Nothing here is ever sent with production routing.
func liveDemo(t *testing.T, private bool) *OKX {
	t.Helper()
	if os.Getenv("OKX_LIVE") != "1" {
		t.Skip("set OKX_LIVE=1 to run OKX demo-trading live tests")
	}
	opts := map[string]interface{}{banexg.OptEnv: "test"}
	if private {
		key, secret, pass := os.Getenv("OKX_DEMO_KEY"), os.Getenv("OKX_DEMO_SECRET"), os.Getenv("OKX_DEMO_PASSPHRASE")
		if key == "" || secret == "" || pass == "" {
			t.Skip("set OKX_DEMO_KEY, OKX_DEMO_SECRET and OKX_DEMO_PASSPHRASE for private demo tests")
		}
		opts[banexg.OptApiKey], opts[banexg.OptApiSecret], opts[banexg.OptPassword] = key, secret, pass
	}
	// OKX_DEBUG=1 prints ws frames; only use it on public tests (the root logger does not redact the passphrase)
	opts[banexg.OptDebugWs] = !private && os.Getenv("OKX_DEBUG") == "1"
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !exg.Hosts.TestNet {
		t.Fatal("demo exchange must be in test mode")
	}
	return exg
}

func TestLiveDemoPublic(t *testing.T) {
	exg := liveDemo(t, false)
	markets, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, m := range markets {
		counts[m.Type]++
	}
	t.Logf("markets by type: %v", counts)
	// BTC-USDT-SWAP is ctVal 0.01 BTC with lotSz/minSz 0.01 contracts: step and minimum are 0.0001 BTC
	if m := markets["BTC/USDT:USDT"]; m == nil || m.ContractSize != 0.01 || m.Precision.Amount != 0.0001 || m.Limits.Amount.Min != 0.0001 {
		t.Fatalf("linear swap amount step/min must be in base units: %+v", m)
	}
	// BTC-USD-SWAP is inverse (ctVal 100 USD, lotSz/minSz 0.1 contracts): the step stays in contracts
	if m := markets["BTC/USD:BTC"]; m == nil || m.ContractSize != 100 || m.Precision.Amount != 0.1 || m.Limits.Amount.Min != 0.1 {
		t.Fatalf("inverse swap must keep contract steps: %+v", m)
	}
	tk, err := exg.FetchTicker("BTC/USDT", nil)
	if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask < tk.Bid {
		t.Fatalf("ticker %+v err %v", tk, err)
	}
	ob, err := exg.FetchOrderBook("BTC/USDT:USDT", 5, nil)
	if err != nil || ob == nil {
		t.Fatalf("orderbook err %v", err)
	}
	ks, err := exg.FetchOHLCV("BTC/USDT:USDT", "1m", 0, 20, nil)
	if err != nil || len(ks) == 0 {
		t.Fatalf("ohlcv %d err %v", len(ks), err)
	}
	if fr, err := exg.FetchFundingRate("BTC/USDT:USDT", nil); err != nil || fr.Symbol == "" {
		t.Fatalf("funding %+v err %v", fr, err)
	}
}

func TestLiveDemoWsBooks(t *testing.T) {
	exg := liveDemo(t, false)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	ch, err := exg.WatchOrderBooks([]string{"BTC/USDT:USDT"}, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer exg.Close()
	for i := 0; i < 5; i++ {
		select {
		case ob := <-ch:
			if ob == nil || ob.Symbol == "" {
				t.Fatalf("bad book %+v", ob)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("no order book push from wspap.okx.com")
		}
	}
}

func TestLiveDemoGreeks(t *testing.T) {
	exg := liveDemo(t, false)
	exg.CareMarkets = []string{banexg.MarketOption}
	if _, err := exg.LoadMarkets(true, nil); err != nil {
		t.Fatal(err)
	}
	gs, err := exg.FetchGreeks(nil, map[string]interface{}{FldInstFamily: "BTC-USD"})
	if err != nil || len(gs) == 0 {
		t.Fatalf("greeks %d err %v", len(gs), err)
	}
	t.Logf("%d greeks, first %+v", len(gs), gs[0])
}

func TestLiveDemoPrivateReadOnly(t *testing.T) {
	exg := liveDemo(t, true)
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatalf("balance: %v", err)
	}
	if _, err := exg.FetchAccountAccess(nil); err != nil {
		t.Fatalf("account access: %v", err)
	}
}
