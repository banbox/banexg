package banexg

import (
	"fmt"
	"sync"
	"testing"

	"github.com/banbox/banexg/errs"
)

// Readers use snapshots (GetMarkets/GetMarket/GetMarketById) while LoadMarkets(reload) and AddMarkets swap the
// tables; run with -race.
func TestMarketsReloadAndAddRace(t *testing.T) {
	resetMarketsCache()
	v := newFakeVenue(t, "reloadrace", map[string]interface{}{OptCareMarkets: []string{"spot", "linear"}}, false, "k")
	if _, err := v.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	spot := "spot-reloadrace-k"
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				for range v.GetMarkets() {
				}
				if _, err := v.GetMarket(spot); err != nil {
					t.Error(err)
					return
				}
				v.MarketByID(spot, MarketSpot)
				v.GetCurMarkets()
				v.CheckSymbols(spot, "none")
				if _, err := v.LoadMarkets(false, nil); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for i := 0; i < 30; i++ {
		if _, err := v.LoadMarkets(true, nil); err != nil {
			t.Fatal(err)
		}
		sym := fmt.Sprintf("X%d/Q", i)
		v.AddMarkets(&Market{ID: sym, Symbol: sym, Type: MarketSpot, Active: true, Precision: &Precision{}})
	}
	close(stop)
	wg.Wait()
	if _, err := v.GetMarket("X29/Q"); err != nil {
		t.Fatal("market added after the last reload is lost:", err)
	}
}

// A snapshot taken before a reload or AddMarkets is never written afterwards.
func TestMarketsSnapshotImmutable(t *testing.T) {
	resetMarketsCache()
	v := newFakeVenue(t, "snap", map[string]interface{}{OptCareMarkets: []string{"spot"}}, false, "k")
	old, err := v.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := len(old)
	v.AddMarkets(&Market{ID: "A/Q", Symbol: "A/Q", Type: MarketSpot, Precision: &Precision{}})
	if len(old) != n || len(v.GetMarkets()) != n+1 {
		t.Fatalf("AddMarkets must not write the old snapshot: old=%d new=%d", len(old), len(v.GetMarkets()))
	}
}

func TestDefaultTif(t *testing.T) {
	e := &Exchange{Options: map[string]interface{}{}, ExgInfo: &ExgInfo{TimeInForce: TimeInForceGTC}}
	for asset, want := range map[string]string{"": TimeInForceGTC, AssetCrypto: TimeInForceGTC, AssetForex: TimeInForceGTC,
		AssetStock: TimeInForceDay, AssetETF: TimeInForceDay, AssetFuture: TimeInForceDay} {
		if got := e.DefaultTif(&Market{Asset: asset}); got != want {
			t.Errorf("asset %q: %s, want %s", asset, got, want)
		}
	}
	args := map[string]interface{}{ParamTimeInForce: "ioc"}
	if got := e.PopTif(args, &Market{Asset: AssetStock}); got != "IOC" || len(args) != 0 {
		t.Errorf("explicit tif: %s %v", got, args)
	}
	e.Options[OptTimeInForce] = TimeInForceGTC // an explicit option wins over the asset default
	if got := e.PopTif(map[string]interface{}{}, &Market{Asset: AssetStock}); got != TimeInForceGTC {
		t.Errorf("option: %s", got)
	}
}

// A venue whose currency listing needs credentials still loads its markets without them, but a failure that is
// not about credentials is reported.
func TestLoadMarketsSkipsCurrenciesWithoutCreds(t *testing.T) {
	resetMarketsCache()
	v := newFakeVenue(t, "currcreds", map[string]interface{}{OptCareMarkets: []string{"spot"}}, false, "k")
	v.Has = map[string]map[string]int{"": {ApiFetchCurrencies: HasOk}}
	v.FetchCurrencies = func(map[string]interface{}) (CurrencyMap, *errs.Error) {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "Account key invalid: :first")
	}
	if _, err := v.LoadMarkets(false, nil); err != nil {
		t.Fatal("credential errors of the currency listing must not fail LoadMarkets:", err)
	}
	resetMarketsCache()
	v.FetchCurrencies = func(map[string]interface{}) (CurrencyMap, *errs.Error) {
		return nil, errs.NewMsg(errs.CodeNetFail, "down")
	}
	if _, err := v.LoadMarkets(true, nil); err == nil || err.Code != errs.CodeNetFail {
		t.Fatalf("other currency errors must surface: %v", err)
	}
}

func TestCatalogueAccessors(t *testing.T) {
	exg := &Exchange{ExgInfo: &ExgInfo{ID: "x"}, MarketStore: MarketStore{CurrenciesByCode: CurrencyMap{"USDT": {Code: "USDT"}}}}
	var v Venue = exg
	if v.CurrencyByCode("USDT") == nil || v.CurrencyByCode("BTC") != nil || len(v.AllMarkets()) != 0 {
		t.Fatal("catalogue accessors disagree with the store")
	}
	m := &Market{ID: "BTCUSDT", Symbol: "BTC/USDT", Spot: true}
	ms, ok := v.(MarketSetter)
	if !ok {
		t.Fatal("Exchange must be a MarketSetter")
	}
	ms.SetMarkets(MarketMap{m.Symbol: m})
	if v.AllMarkets()[m.Symbol] != m || len(exg.MarketsById["BTCUSDT"]) != 1 || len(exg.Symbols) != 1 {
		t.Fatal("SetMarkets did not install and index the table")
	}
}
