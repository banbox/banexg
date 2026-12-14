package htx

import (
	"testing"

	"github.com/banbox/banexg/banexgtest"
)

func TestMarketsActiveStatus(t *testing.T) {
	exg, _ := stubServer(t, nil)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, markets)
	if m := markets["BTC/USDT"]; m == nil || !m.Active {
		t.Fatalf("online BTC/USDT must be Active: %+v", m)
	}
	if m := markets["OLD/USDT"]; m == nil || m.Active {
		t.Fatalf("offline OLD/USDT must not be Active: %+v", m)
	}
	if m := markets["BTC/USDT:USDT"]; m == nil || !m.Active {
		t.Fatalf("contract_status=1 BTC/USDT:USDT must be Active: %+v", m)
	}

	inv, _ := invExchange(t, nil)
	invMarkets, err := inv.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	banexgtest.AssertMarketActive(t, invMarkets)
	if m := invMarkets[invSym]; m == nil || !m.Active {
		t.Fatalf("inverse %s must be Active: %+v", invSym, m)
	}
}
