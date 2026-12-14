package ustreasury

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// A security is Active once it is issued: Active must match the issue date of every recorded auction.
func TestMarketsActiveStatus(t *testing.T) {
	body := readFile(t, "auctions_sample.json")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	exg, err := New(map[string]interface{}{banexg.OptHosts: map[string]string{HostFiscal: srv.URL}, banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	defer exg.Close()
	markets, err2 := exg.LoadMarkets(false, nil)
	if err2 != nil {
		t.Fatal(err2)
	}
	if len(markets) != 4 {
		t.Fatalf("want 4 unique cusips, got %d", len(markets))
	}
	banexgtest.AssertMarketActive(t, markets)
	now := exg.MilliSeconds()
	for sym, m := range markets {
		if want := m.Created <= now; m.Active != want {
			t.Errorf("%s: Active=%v, issued at %d (now %d)", sym, m.Active, m.Created, now)
		}
	}
}
