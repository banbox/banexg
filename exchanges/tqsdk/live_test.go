package tqsdk

import (
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
)

// Live smoke test, public market data only: BANEXG_LIVE=1 TQ_USER=<信易账户> TQ_PASS=<密码> go test ./tqsdk -run Live -v
func TestLive(t *testing.T) {
	banexgtest.LiveOnly(t)
	user, pass := os.Getenv("TQ_USER"), os.Getenv("TQ_PASS")
	opts := map[string]interface{}{}
	if user != "" {
		opts[banexg.OptApiKey], opts[banexg.OptApiSecret] = user, pass
	}
	e, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	// contract list and holiday calendar are public
	mks, err := e.LoadMarkets(false, nil)
	if err != nil || len(mks) == 0 {
		t.Fatalf("markets %d %v", len(mks), err)
	}
	t.Logf("%d markets", len(mks))
	days, err := e.FetchCalendar("SHFE", time.Now().UnixMilli(), time.Now().AddDate(0, 0, 10).UnixMilli(), nil)
	if err != nil || len(days) == 0 {
		t.Fatalf("calendar %v %v", days, err)
	}
	if user == "" {
		t.Skip("TQ_USER / TQ_PASS (Shinny account) are required for quotes and klines: market data needs a token")
	}
	tk, err := e.FetchTicker("rb2701", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ticker %+v", tk)
	ks, err := e.FetchOHLCV("rb2701", "1m", 0, 5, nil)
	if err != nil || len(ks) == 0 {
		t.Fatalf("klines %v %v", ks, err)
	}
	t.Logf("klines %+v", ks)
}
