package zerodha

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Live tests reach the real Kite hosts without valid credentials. Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T, opts map[string]interface{}) *Zerodha {
	t.Helper()
	banexgtest.LiveOnly(t)
	options := map[string]interface{}{banexg.OptApiKey: "bogus-key", banexg.OptApiSecret: "bogus-secret", banexg.OptToken: "bogus-token"}
	for k, v := range opts {
		options[k] = v
	}
	exg, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	return exg
}

// The instruments dump is public: markets load without credentials.
func TestLive_InstrumentsArePublic(t *testing.T) {
	exg := liveExchange(t, map[string]interface{}{banexg.OptApiKey: "", banexg.OptApiSecret: "", banexg.OptToken: "",
		banexg.OptCareMarkets: []string{banexg.MarketSpot, banexg.MarketLinear, banexg.MarketOption}})
	mk, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	rel, bo := mk["RELIANCE.NS"], mk["RELIANCE.BO"]
	if rel == nil || bo == nil || rel.ID != "NSE:RELIANCE" || bo.ExgReal != "XBOM" || rel.Precision.Price <= 0 || token(rel) == 0 {
		t.Fatalf("RELIANCE: %+v %+v", rel, bo)
	}
	var futs, opts int
	for _, m := range mk {
		switch m.Type {
		case banexg.MarketLinear:
			futs++
		case banexg.MarketOption:
			opts++
		}
	}
	t.Logf("%d markets, %d futures, %d options", len(mk), futs, opts)
	if futs == 0 || opts == 0 {
		t.Fatalf("derivatives missing: %d futures, %d options", futs, opts)
	}
}

func TestLive_BogusKeyIsRefused(t *testing.T) {
	exg := liveExchange(t, map[string]interface{}{banexg.OptCareMarkets: []string{banexg.MarketSpot}})
	if _, err := exg.LoadMarkets(true, nil); err != nil {
		t.Fatal(err)
	}
	_, err := exg.FetchTicker("RELIANCE.NS", nil)
	if err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("want CodeAccKeyError, got %v", err)
	}
	t.Log(err)
	// the session exchange with a bogus request token is refused with a TokenException (Unauthorized)
	_, err = exg.GenerateSession("bogus-request-token-0123456789", nil)
	if err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("a bogus request token must be refused as unauthorized, got %v", err)
	}
	t.Log(err)
}
