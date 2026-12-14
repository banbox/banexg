package kis

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	s := stubServer(t, nil, nil)
	markets, err := s.exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	if m := markets["005930.KS"]; m == nil || !m.Active || m.Status != "" {
		t.Fatalf("005930.KS must be Active with empty status: %+v", m)
	}
	if m := markets["000020.KS"]; m == nil || m.Active || m.Status != banexg.StatusSuspended {
		t.Fatalf("halted 000020.KS must be suspended and not Active: %+v", m)
	}
}
