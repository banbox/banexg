package bex

import (
	"slices"
	"testing"

	"github.com/banbox/banexg"
)

func TestRegistryCapabilities(t *testing.T) {
	names := func(es []*Entry) (res []string) {
		for _, e := range es {
			res = append(res, e.Name)
		}
		return
	}
	if all := Find[banexg.Venue](); len(all) != len(newExgs) || !slices.IsSorted(names(all)) {
		t.Fatalf("all venues: %v", names(all))
	}
	if !Supports[banexg.SpotExchange]("binance") || !Supports[banexg.OHLCVFetcher]("tushare") ||
		Supports[banexg.OrderTrader]("tushare") || Supports[banexg.Venue]("nope") {
		t.Fatal("capability checks are wrong")
	}
	brokers, sources := names(Find[banexg.OrderTrader](banexg.AssetStock)), names(Find[banexg.OHLCVFetcher](banexg.AssetStock))
	if !slices.Contains(brokers, "alpaca") || slices.Contains(brokers, "massive") || !slices.Contains(sources, "massive") ||
		slices.Contains(sources, "binance") {
		t.Fatalf("brokers %v sources %v", brokers, sources)
	}
	if got := names(Find[banexg.YieldCurveFetcher](banexg.AssetBond)); !slices.Equal(got, []string{"ustreasury"}) {
		t.Fatalf("bond curves: %v", got)
	}
	for _, e := range newExgs {
		if len(e.Assets) == 0 || e.Name == "" {
			t.Errorf("%q: incomplete entry", e.Name)
		}
	}
}

// HasApi is derived from the implemented methods: every constructor must set Self, and the answer must agree with
// the compile-time capabilities.
func TestHasApiDerived(t *testing.T) {
	for _, e := range Find[banexg.Venue]() {
		v, err := New(e.Name, map[string]interface{}{})
		if err != nil {
			t.Fatalf("%s: %v", e.Name, err)
		}
		if v.(interface{ GetExg() *banexg.Exchange }).GetExg().Self == nil {
			t.Fatalf("%s: constructor does not set Self", e.Name)
		}
		if v.HasApi(banexg.ApiFetchOHLCV, "") != Supports[banexg.OHLCVFetcher](e.Name) ||
			v.HasApi(banexg.ApiCreateOrder, "") != Supports[banexg.OrderTrader](e.Name) {
			t.Fatalf("%s: HasApi disagrees with its capabilities", e.Name)
		}
	}
}

func TestDescribe(t *testing.T) {
	d, err := Describe("gate")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(d.Assets, banexg.AssetCrypto) || !slices.Contains(d.Capabilities, "OrderTrader") ||
		!slices.Equal(d.Creds, []string{"ApiKey", "Secret"}) || len(d.Params[banexg.ApiCreateOrder]) == 0 || len(d.TimeFrames) == 0 {
		t.Fatalf("%+v", d)
	}
}

func TestDescribeAllVenues(t *testing.T) {
	for name := range newExgs {
		d, err := Describe(name)
		if err != nil {
			t.Errorf("describe %s: %v", name, err)
		} else if slices.Contains(d.Capabilities, "OrderTrader") && len(d.Creds) == 0 {
			t.Errorf("%s trades but declares no credential", name)
		}
	}
}
