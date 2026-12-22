package gate

import (
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"
)

// Gate refuses candles older than 10000 points; a request reaching further back returns what is served.
func TestFetchOHLCVClampsToHistoryHorizon(t *testing.T) {
	exg, log := stubServer(t, banexgtest.Routes{"GET /spot/candlesticks": banexgtest.OK(`[]`)})
	now := time.Now().UnixMilli()
	res, err := exg.FetchOHLCV("BTC/USDT", "1m", now-30*86400_000, 1000, nil)
	if err != nil || len(res) != 0 {
		t.Fatalf("a window wholly before the horizon is empty: %v %v", err, res)
	}
	if n := len(*log); n == 0 {
		t.Fatal("no request")
	}
	before := len(*log)
	since := now - 10000*60_000 - 500*60_000
	if _, err = exg.FetchOHLCV("BTC/USDT", "1m", since, 1000, nil); err != nil {
		t.Fatal(err)
	}
	q, _ := url.ParseQuery((*log)[before].Query)
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	if oldest := now/1000 - (maxHistoryPoints-1)*60; from < oldest-5 {
		t.Fatalf("from %d is older than the horizon %d", from, oldest)
	}
}
