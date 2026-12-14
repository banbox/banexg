package databento

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	r := ranges(t)
	r["/v0/timeseries.get_range"] = testdata(t, "definition.jsonl")
	exg, _ := stubExg(t, r, map[string]interface{}{banexg.OptProducts: []string{"es"}})
	mars, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, mars)
	// ES9812/ES9903 expire far in the future; ES2412 (ESZ4) is already expired
	for sym, want := range map[string]bool{"ES9812": true, "ES9903": true, "ES2412": false} {
		if m := mars[sym]; m == nil || m.Active != want {
			t.Errorf("%s: Active want %v, got %+v", sym, want, m)
		}
	}
}
