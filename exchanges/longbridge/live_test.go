package longbridge

import (
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/log"
)

// Live smoke tests need real credentials: BANEXG_LIVE=1 plus LB_APP_KEY, LB_APP_SECRET, LB_TOKEN
// (legacy) or LB_APP_KEY (client_id) + LB_TOKEN + LB_REFRESH_TOKEN (OAuth). Read-only calls only.
// They were NOT run during development (no credentials available).
func liveExchange(t *testing.T) *Longbridge {
	t.Helper()
	banexgtest.LiveOnly(t, "LB_TOKEN")
	log.Setup("info", "")
	exg, err := New(map[string]interface{}{
		"ApiKey": os.Getenv("LB_APP_KEY"), "ApiSecret": os.Getenv("LB_APP_SECRET"), "Token": os.Getenv("LB_TOKEN"),
		banexg.OptRefreshToken: os.Getenv("LB_REFRESH_TOKEN"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return exg
}

func TestLive_QuoteAndCandles(t *testing.T) {
	exg := liveExchange(t)
	tk, err := exg.FetchTicker("0700.HK", nil)
	if err != nil || tk.Last <= 0 {
		t.Fatalf("ticker %+v %v", tk, err)
	}
	mk, _ := exg.GetMarket("0700.HK")
	if mk.Precision.Amount <= 0 {
		t.Fatalf("lot %+v", mk.Precision)
	}
	ks, err := exg.FetchOHLCV("0700.HK", "1d", time.Now().AddDate(0, 0, -30).UnixMilli(), 10, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre})
	if err != nil || len(ks) == 0 {
		t.Fatalf("ohlcv %v %v", ks, err)
	}
	if _, err = exg.FetchOrderBook("0700.HK", 5, nil); err != nil {
		t.Fatal(err)
	}
	days, err := exg.FetchCalendar("XHKG", time.Now().UnixMilli(), time.Now().AddDate(0, 0, 14).UnixMilli(), nil)
	if err != nil || len(days) == 0 {
		t.Fatalf("calendar %v %v", days, err)
	}
}

func TestLive_Account(t *testing.T) {
	exg := liveExchange(t)
	if _, err := exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := exg.FetchPositions(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := exg.FetchOpenOrders("", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
}
