package binance

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

// A history paged by ParamLoopIntv from since without ParamUntil walks forward up to now.
func TestFetchOrdersLoopsFromSinceToNow(t *testing.T) {
	var windows [][2]int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.ParseInt(r.URL.Query().Get("startTime"), 10, 64)
		end, _ := strconv.ParseInt(r.URL.Query().Get("endTime"), 10, 64)
		windows = append(windows, [2]int64{start, end})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "k", banexg.OptApiSecret: "s", banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	exg.HttpClient = srv.Client()
	exg.EnableRateLimit = banexg.BoolFalse
	exg.Hosts.Prod[HostFApiPrivate] = srv.URL + "/fapi/v1"
	exg.Markets = banexg.MarketMap{"BTC/USDT:USDT": {ID: "BTCUSDT", Symbol: "BTC/USDT:USDT", Type: banexg.MarketLinear, Linear: true, Swap: true, Settle: "USDT"}}
	day := int64(24 * time.Hour / time.Millisecond)
	since := time.Now().UnixMilli() - 9*day
	if _, err := exg.FetchOrders("BTC/USDT:USDT", since, 100, map[string]interface{}{banexg.ParamLoopIntv: 7 * day}); err != nil {
		t.Fatal(err)
	}
	if len(windows) != 2 || windows[0][0] != since || windows[0][1] != since+7*day || windows[1][0] != since+7*day || windows[1][1] <= windows[1][0] {
		t.Fatalf("windows %v from %d", windows, since)
	}
}
