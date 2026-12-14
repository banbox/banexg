package deribit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	raw, err := os.ReadFile("testdata/instruments.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"jsonrpc":"2.0","result":%s}`, raw)
	}))
	defer srv.Close()
	exg, err2 := New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptHosts: map[string]interface{}{HostRest: srv.URL}})
	if err2 != nil {
		t.Fatal(err2)
	}
	mars, err3 := exg.LoadMarkets(true, nil)
	if err3 != nil {
		t.Fatal(err3)
	}
	banexgtest.AssertMarketActive(t, mars)
	// every recorded instrument has is_active=true, so every loaded market must be Active
	for sym, m := range mars {
		if !m.Active {
			t.Errorf("%s: is_active instrument but not Active", sym)
		}
	}
}
