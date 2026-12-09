package oanda

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/banbox/banexg"
)

// Instances of different accounts on the same hosts get the instruments of their own account.
func TestMarketsPerAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := map[string]string{"/v3/accounts/A1/instruments": "EUR_USD", "/v3/accounts/A2/instruments": "USD_JPY"}[r.URL.Path]
		if name == "" {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte(`{"instruments":[{"name":"` + name + `","type":"CURRENCY","displayPrecision":5,"minimumTradeSize":"1","marginRate":"0.02"}]}`))
	}))
	defer srv.Close()
	hosts := map[string]string{HostRest: srv.URL, HostStream: srv.URL}
	want := map[string]string{"A1": "EUR/USD", "A2": "USD/JPY"}
	var wg sync.WaitGroup
	for _, uid := range []string{"A1", "A2", "A1", "A2"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			exg, err := New(map[string]interface{}{banexg.OptApiKey: "tok", banexg.OptUID: uid, banexg.OptHosts: hosts})
			if err != nil {
				t.Error(err)
				return
			}
			defer exg.Close()
			mars, err := exg.LoadMarkets(false, nil)
			if err != nil {
				t.Error(err)
				return
			}
			if _, ok := mars[want[uid]]; !ok || len(mars) != 1 {
				t.Errorf("account %s got %d markets, want only %s", uid, len(mars), want[uid])
			}
		}()
	}
	wg.Wait()
}
