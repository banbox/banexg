package databento

import (
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests run only with BANEXG_LIVE=1. Every Databento endpoint needs a key (the unauthenticated
// metadata calls answer 401), so without DATABENTO_API_KEY only the rejected-key mapping runs. The key tests
// read metadata and a handful of bars; time series requests are billed, so they stay tiny (a few 1m bars).
func liveExchange(t *testing.T, key string) *Databento {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(map[string]interface{}{banexg.OptApiKey: key, banexg.OptProducts: []string{"ES"}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return exg
}

func TestLive_BadKey(t *testing.T) {
	exg := liveExchange(t, "db-00000000000000000000000000000")
	_, err := exg.FetchDatasetRange(nil)
	if err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("a rejected key must map to AccKeyError, got %v", err)
	}
	t.Logf("rejected key: %v", err.Short())
}

func TestLive_Data(t *testing.T) {
	key := os.Getenv("DATABENTO_API_KEY")
	exg := liveExchange(t, key)
	if key == "" {
		t.Skip("set DATABENTO_API_KEY for the data tests")
	}
	rng, err := exg.FetchDatasetRange(nil)
	if err != nil {
		t.Fatalf("range: %v", err)
	}
	t.Logf("%s: %s .. %s", rng.Dataset, time.UnixMilli(rng.Start).UTC(), time.UnixMilli(rng.End).UTC())
	end := rng.End
	cost, err := exg.EstimateCost("ES.c.0", "1m", end-3*3600*1000, end, nil)
	if err != nil {
		t.Fatalf("cost: %v", err)
	}
	t.Logf("cost of 3h of ES.c.0 1m bars: %v USD", cost)
	klines, err := exg.FetchOHLCV("ES.c.0", "1m", 0, 5, nil)
	if err != nil || len(klines) == 0 {
		t.Fatalf("ohlcv: %v %v", klines, err)
	}
	t.Logf("last bar: %+v", klines[len(klines)-1])
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil || len(mars) == 0 {
		t.Fatalf("markets: %v %v", len(mars), err)
	}
	if main, err := exg.FetchMainContract("ES", nil); err != nil {
		t.Fatalf("main: %v", err)
	} else {
		t.Logf("main contract: %s (%s)", main.Symbol, main.ID)
	}
	sets, err := exg.FetchSettlements("ES.c.0", 0, 3, nil)
	if err != nil || len(sets) == 0 {
		t.Fatalf("settlements: %v %v", sets, err)
	}
}
