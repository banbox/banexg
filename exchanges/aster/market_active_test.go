package aster

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/exchanges/binance"
)

func TestMarketsActiveStatus(t *testing.T) {
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		if strings.HasSuffix(r.Path, "/exchangeInfo") {
			return banexgtest.OK(banexgtest.Fixture(t, "exchange_info.json"))
		}
		return banexgtest.Reply{Status: 404, Body: "404 page not found\n"}
	})
	hosts := map[string]string{binance.HostFApiPublic: srv.URL + "/fapi/v3", binance.HostFApiPrivate: srv.URL + "/fapi/v3"}
	exg := newTestExg(t, map[string]interface{}{banexg.OptHosts: hosts, banexg.OptMarketType: banexg.MarketLinear,
		banexg.OptCareMarkets: []string{banexg.MarketLinear}})
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, mars)
	// the fixture holds a single TRADING perpetual
	if m := mars["BTC/USDT:USDT"]; m == nil || !m.Active {
		t.Fatalf("BTC/USDT:USDT should be active: %+v", m)
	}
}
