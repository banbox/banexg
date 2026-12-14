package china

import (
	"fmt"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	defer exg.Close()
	// a delivery month well in the future (the contract table is local, there is no Status field)
	fut := time.Now().AddDate(0, 6, 0)
	live := fmt.Sprintf("IF%02d%02d", fut.Year()%100, int(fut.Month()))
	mars, err2 := exg.LoadMarkets(true, map[string]interface{}{banexg.ParamSymbols: []string{"IF2409", live}})
	if err2 != nil {
		t.Fatal(err2)
	}
	banexgtest.AssertMarketActive(t, mars)
	if m := mars["IF2409"]; m == nil || m.Active {
		t.Errorf("IF2409 is long delivered and must not be Active: %+v", m)
	}
	if m := mars[live]; m == nil || !m.Active {
		t.Errorf("%s has not reached delivery and must be Active: %+v", live, m)
	}
}
