package bingx

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	srv := banexgtest.NewStub(t, banexgtest.Table("", banexgtest.Reply{Status: 404, Body: `{"code":404,"msg":"no stub"}`}, banexgtest.Routes{
		"GET /openApi/spot/v1/common/symbols":  banexgtest.OK(banexgtest.Fixture(t, "spot_symbols.json")),
		"GET /openApi/swap/v2/quote/contracts": banexgtest.OK(banexgtest.Fixture(t, "contracts.json")),
	}))
	e, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptProxy: "no",
		banexg.OptCareMarkets: []string{banexg.MarketSpot, banexg.MarketLinear}})
	if err != nil {
		t.Fatal(err)
	}
	e.Hosts.Prod[HostRest] = srv.URL
	mars, err2 := e.LoadMarkets(true, nil)
	if err2 != nil {
		t.Fatal(err2)
	}
	banexgtest.AssertMarketActive(t, mars)
	// the fixtures hold one trading (status 1) spot symbol and one trading perpetual
	for _, sym := range []string{"BTC/USDT", "BTC/USDT:USDT"} {
		if m := mars[sym]; m == nil || !m.Active {
			t.Errorf("%s should be active: %+v", sym, m)
		}
	}
}
