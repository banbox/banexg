package tqsdk

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

// The sample lists live contracts and one expired future (loaded because the fake exchange asks for expired ones).
func TestMarketsActiveStatus(t *testing.T) {
	exg := newFakeDiff(t).exchange(t, nil)
	markets, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	var expired, live bool
	for _, m := range markets {
		switch m.ID {
		case "SHFE.rb1601":
			expired = true
			if m.Active {
				t.Errorf("expired %s must not be Active", m.ID)
			}
		case "CZCE.SR709":
			live = true
			if !m.Active {
				t.Errorf("%s should be Active", m.ID)
			}
		}
	}
	if !expired || !live {
		t.Fatalf("sample markets missing: expired=%v live=%v", expired, live)
	}
}
