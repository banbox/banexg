package kis

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Live tests reach the real KIS hosts without credentials: a bogus key pair must be refused with the key error.
// Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *Kis {
	t.Helper()
	banexgtest.LiveOnly(t)
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "bogus-key", banexg.OptApiSecret: "bogus-secret",
		banexg.OptUID: "12345678-01", banexg.OptSymbols: []string{"005930.KS"}})
	if err != nil {
		t.Fatal(err)
	}
	return exg
}

func TestLive_BogusKeyIsRefused(t *testing.T) {
	exg := liveExchange(t)
	_, err := exg.FetchTicker("005930.KS", nil)
	if err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("want CodeAccKeyError, got %v", err)
	}
	t.Log(err)
}

func TestLive_MasterDownload(t *testing.T) {
	banexgtest.LiveOnly(t)
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	mk, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Skipf("master host unreachable: %v", err)
	}
	if m := mk["005930.KS"]; m == nil || m.Info.Map()["name"] == "" {
		t.Fatalf("005930.KS missing among %d markets", len(mk))
	}
}
