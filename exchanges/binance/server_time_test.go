package binance

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/banbox/banexg"
)

// The venue clock is read from the time endpoint of the market type's API family, and a spot order book (whose
// answer carries no timestamp) is marked as stamped by the host clock.
func TestFetchServerTimeUsesTheMarketTypesEndpoint(t *testing.T) {
	paths := map[string]string{}
	serve := func(name, body string) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths[name] = r.URL.Path
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	e, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketSpot})
	if err != nil {
		t.Fatal(err)
	}
	e.Hosts.Prod[HostPublic] = serve("spot", `{"serverTime":1798000001111}`)
	e.Hosts.Prod[HostFApiPublic] = serve("linear", `{"serverTime":1798000002222}`)
	if got, err := e.FetchServerTime(nil); err != nil || got != 1798000001111 {
		t.Fatalf("spot: %d %v", got, err)
	}
	if got, err := e.FetchServerTime(map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear}); err != nil || got != 1798000002222 {
		t.Fatalf("linear: %d %v", got, err)
	}
	if paths["spot"] == "" || paths["linear"] == "" {
		t.Fatalf("endpoints %v", paths)
	}
	e.Hosts.Prod[HostPublic] = serve("empty", `{}`)
	if _, err := e.FetchServerTime(nil); err == nil {
		t.Fatal("a time answer without serverTime must be an error")
	}
}

func TestSpotOrderBookIsMarkedLocallyStamped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"lastUpdateId":1,"bids":[["100","1"]],"asks":[["101","1"]]}`))
	}))
	t.Cleanup(server.Close)
	e, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketSpot})
	if err != nil {
		t.Fatal(err)
	}
	market := &banexg.Market{ID: "BTCUSDT", Symbol: "BTC/USDT", Base: "BTC", Quote: "USDT", BaseID: "BTC", QuoteID: "USDT", Type: banexg.MarketSpot, Spot: true, Active: true}
	e.Markets = banexg.MarketMap{market.Symbol: market}
	e.MarketsById = banexg.MarketArrMap{market.ID: []*banexg.Market{market}}
	e.Hosts.Prod[HostPublic] = server.URL
	book, bookErr := e.FetchOrderBook("BTC/USDT", 5, map[string]interface{}{banexg.ParamRetry: 0})
	if bookErr != nil || !book.LocalStamp || book.TimeStamp <= 0 {
		t.Fatalf("book %+v %v", book, bookErr)
	}
}
