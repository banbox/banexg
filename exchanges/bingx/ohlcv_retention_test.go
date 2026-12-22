package bingx

import (
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"
)

// Spot 1m candles older than the venue retention are rejected; FetchOHLCV returns what is served instead.
func TestFetchOHLCVSpotMinuteRetention(t *testing.T) {
	stub := banexgtest.NewStub(t, banexgtest.Table("", banexgtest.Reply{404, `{}`},
		banexgtest.Routes{"GET /openApi/spot/v2/market/kline": banexgtest.OK(`{"code":100204,"msg":"No K-line data found"}`)}))
	e, _, _ := loadMarkets(t)
	e.Hosts.Prod[HostRest] = stub.URL
	log := stub.Log()
	now := time.Now().UnixMilli()
	res, err := e.FetchOHLCV("BTC/USDT", "1m", now-30*86400_000, 100, nil)
	if err != nil || len(res) != 0 {
		t.Fatalf("no data is an empty result: %v %v", err, res)
	}
	q, _ := url.ParseQuery((*log)[len(*log)-1].Query)
	start, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
	if start < now-spotMinuteRetentionMS-5000 {
		t.Fatalf("startTime %d is older than the retention", start)
	}
}
