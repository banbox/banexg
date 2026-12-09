package saxo

import (
	"testing"

	"github.com/banbox/banexg"
)

// An instance served from the shared markets cache rounds prices by the tick scheme like the one that fetched them.
func TestTickSchemeFromSharedCatalog(t *testing.T) {
	first, st := newStub(t, nil, nil, nil)
	if _, err := first.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	fetched := st.count("GET", "/openapi/ref/v1/exchanges")
	second, err := New(map[string]interface{}{banexg.OptToken: "tok", banexg.OptHosts: map[string]string{
		HostRest: st.srv.URL + "/openapi", HostStream: st.srv.URL + "/stream", HostAuth: st.srv.URL + "/auth"}})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err = second.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	if n := st.count("GET", "/openapi/ref/v1/exchanges"); n != fetched {
		t.Fatalf("the second instance fetched the catalog again (%d requests)", n)
	}
	hk, _ := second.GetMarket("0700.HK")
	if got, err := second.PrecPrice(hk, 80.07); err != nil || got < 80.05-1e-9 || got > 80.05+1e-9 {
		t.Fatalf("round 80.07 = %v (%v), want 80.05", got, err)
	}
}
