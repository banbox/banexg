package binance

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
)

// The caller's retry count is a control of the request, not an API argument: the venue rejects a depth request that
// carries a parameter it does not read.
func TestFetchOrderBookDoesNotSendTheRetryControl(t *testing.T) {
	var query url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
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
	if bookErr != nil || book == nil {
		t.Fatalf("book=%v err=%v", book, bookErr)
	}
	if _, leaked := query["retry"]; leaked || query.Get("symbol") != "BTCUSDT" {
		t.Fatalf("query %v", query)
	}
	if len(query) != 2 {
		t.Fatalf("the depth request carries %v, want symbol and limit only", query)
	}
}
