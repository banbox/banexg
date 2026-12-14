package binance

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	files := map[string]string{
		"/spot/exchangeInfo": "publicGetExchangeInfo.json",
		"/fapi/exchangeInfo": "fapiPublicGetExchangeInfo.json",
		"/dapi/exchangeInfo": "dapiPublicGetExchangeInfo.json",
		"/eapi/exchangeInfo": "option_exchange_info.json",
	}
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		if f, ok := files[r.Path]; ok {
			body, err := os.ReadFile("testdata/" + f)
			if err != nil {
				t.Error(err)
			}
			return banexgtest.OK(string(body))
		}
		return banexgtest.Reply{Status: http.StatusNotFound, Body: "{}"}
	})
	e, err := New(map[string]interface{}{
		banexg.OptProxy:       "no",
		banexg.OptCareMarkets: []string{banexg.MarketSpot, banexg.MarketLinear, banexg.MarketInverse, banexg.MarketOption},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.Hosts.Prod[HostPublic] = srv.URL + "/spot"
	e.Hosts.Prod[HostFApiPublic] = srv.URL + "/fapi"
	e.Hosts.Prod[HostDApiPublic] = srv.URL + "/dapi"
	e.Hosts.Prod[HostEApiPublic] = srv.URL + "/eapi"
	mars, err2 := e.LoadMarkets(true, nil)
	if err2 != nil {
		t.Fatal(err2)
	}
	banexgtest.AssertMarketActive(t, mars)
	find := func(id, typ string) *banexg.Market {
		for _, m := range mars {
			if m.ID == id && (m.Type == typ) {
				return m
			}
		}
		t.Fatalf("market %s (%s) not loaded", id, typ)
		return nil
	}
	for _, c := range []struct {
		id, typ string
		active  bool
	}{
		{"BTCUSDT", banexg.MarketSpot, true},
		{"WLDRUB", banexg.MarketSpot, false}, // status BREAK
		{"BTCUSDT", banexg.MarketLinear, true},
		{"SRMUSDT", banexg.MarketLinear, false}, // SETTLING
		{"BTCUSD_PERP", banexg.MarketInverse, true},
		{"GALAUSD_PERP", banexg.MarketInverse, false}, // contractStatus DELIVERING
	} {
		if m := find(c.id, c.typ); m.Active != c.active {
			t.Errorf("%s %s: Active=%v, want %v", c.typ, c.id, m.Active, c.active)
		}
	}
	for _, m := range mars {
		if m.Option && !strings.Contains(m.Symbol, "-") {
			t.Errorf("unexpected option symbol %s", m.Symbol)
		}
	}
}
