package tiger

import (
	"os"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live tests need BANEXG_LIVE=1. TestLive_Gateway needs no account: it signs a request with a throw-away key and
// a tiger id that does not exist, so it checks the transport, the envelope and the error mapping against the real
// gateway. The others need TIGER_ID and TIGER_PRIVATE_KEY (PEM text or file path), optionally TIGER_ACCOUNT,
// TIGER_SITE=us and TIGER_SYMBOL; every Tiger method is authenticated. They are read-only; no order is placed.
func liveGuard(t *testing.T) {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
}

func liveExchange(t *testing.T) *Tiger {
	t.Helper()
	liveGuard(t)
	id, key := os.Getenv("TIGER_ID"), os.Getenv("TIGER_PRIVATE_KEY")
	if id == "" || key == "" {
		t.Skip("tiger live tests need TIGER_ID and TIGER_PRIVATE_KEY")
	}
	exg, err := New(map[string]interface{}{banexg.OptApiKey: id, banexg.OptApiSecret: key, banexg.OptUID: os.Getenv("TIGER_ACCOUNT"),
		banexg.OptSite: os.Getenv("TIGER_SITE"), banexg.OptSymbols: []string{liveSymbol()}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	return exg
}

func liveSymbol() string {
	if s := os.Getenv("TIGER_SYMBOL"); s != "" {
		return s
	}
	return "AAPL.US"
}

func TestLive_Gateway(t *testing.T) {
	liveGuard(t)
	pemText := string(mustKeyPEM(t))
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "20150001", banexg.OptApiSecret: pemText, banexg.OptExchanges: []string{"XNYS"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = exg.FetchTicker("AAPL.US", nil)
	if err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("an unknown tiger id must map to AccKeyError, got %v", err)
	}
	t.Logf("gateway answered: %v", err.Error())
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
	if _, err = exg.FetchOrderBook(sym, 5, nil); err != nil {
		t.Logf("book (needs depth permission): %v", err)
	}
	days, err := exg.FetchCalendar(sym, 0, 0, nil)
	if err != nil || len(days) == 0 {
		t.Fatalf("calendar: %v %d", err, len(days))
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
