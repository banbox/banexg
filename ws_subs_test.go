package banexg

import (
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestAdapterSizeMulAccParams(t *testing.T) {
	if SizeMul(nil) != 1 || SizeMul(&Market{Contract: true, ContractSize: 0.01}) != 0.01 || SizeMul(&Market{ContractSize: 5}) != 1 ||
		SizeMul(&Market{Asset: AssetCFD, ContractSize: 5}) != 5 || SizeMul(&Market{Contract: true, Inverse: true, ContractSize: 100}) != 1 {
		t.Fatal("SizeMul")
	}
	got := AccParams(map[string]interface{}{ParamAccount: "a"}, "k", 1)
	if len(got) != 2 || got[ParamAccount] != "a" || got["k"] != 1 {
		t.Fatalf("AccParams: %v", got)
	}
	if len(AccParams(nil)) != 0 {
		t.Fatal("AccParams without account")
	}
}

func TestWsKeyRoundTrip(t *testing.T) {
	ch, payload := ParseWsKey(WsKey("book", "BTC/USDT", "10"))
	if ch != "book" || len(payload) != 2 || payload[1] != "10" {
		t.Fatalf("key: %s %v", ch, payload)
	}
	if ch, payload = ParseWsKey("balances|"); ch != "balances" || len(payload) != 0 {
		t.Fatalf("empty payload: %s %v", ch, payload)
	}
}

func TestHashedClientOrderID(t *testing.T) {
	id := BuildHashedClientOrderID("t-", "bot", 42, true)
	if len(id) != 24 || ParseHashedClientOrderID("bot", id[2:]) != 42 || ParseHashedClientOrderID("other", id[2:]) != 0 {
		t.Fatalf("id: %s", id)
	}
	if ParseHashedClientOrderID("", id) != 0 || ParseHashedClientOrderID("bot", "short") != 0 {
		t.Fatal("malformed ids must give 0")
	}
}

func TestFillTracker(t *testing.T) {
	var tr FillTracker
	mk := func(filled, cost float64, status string) *Order {
		return &Order{ID: "7", Status: status, Filled: filled, Cost: cost, Amount: 10, Price: 100, Average: 100}
	}
	if tr.MyTrade(nil, mk(2, 200, OdStatusOpen), true) != nil {
		t.Fatal("seed must not produce a trade")
	}
	if tr.MyTrade(nil, mk(2, 200, OdStatusOpen), false) != nil {
		t.Fatal("seeded fill must not be reported again")
	}
	got := tr.MyTrade(nil, mk(5, 500, OdStatusOpen), false)
	if got == nil || got.Amount != 3 || got.Price != 100 || got.Order != "7" {
		t.Fatalf("delta: %+v", got)
	}
	got = tr.MyTrade(nil, mk(10, 1000, OdStatusFilled), false)
	if got == nil || got.Amount != 5 {
		t.Fatalf("final delta: %+v", got)
	}
	if got = tr.MyTrade(nil, mk(10, 1000, OdStatusFilled), false); got == nil || got.Amount != 10 {
		t.Fatalf("terminal order without new fill reports the order amount: %+v", got)
	}
}

func TestFillProgress(t *testing.T) {
	var p FillProgress
	if cum, st := p.AddFill("1", 0.1); cum != 0.1 || st != OdStatusPartFilled {
		t.Fatalf("unknown total: %v %v", cum, st)
	}
	p.SetTotal("1", 0.3)
	if cum, st := p.AddFill("1", 0.1); cum != 0.2 || st != OdStatusPartFilled {
		t.Fatalf("part: %v %v", cum, st)
	}
	if cum, st := p.AddFill("1", 0.1); cum != 0.3 || st != OdStatusFilled {
		t.Fatalf("last fill: %v %v", cum, st)
	}
	if cum, _ := p.AddFill("1", 0.1); cum != 0.1 {
		t.Fatalf("a finished order is forgotten: %v", cum)
	}
	p.SetTotal("2", 1)
	p.Drop("2")
	if cum, st := p.AddFill("2", 1); cum != 1 || st != OdStatusPartFilled {
		t.Fatalf("dropped order: %v %v", cum, st)
	}
}

func TestMergePositionsClipOrders(t *testing.T) {
	acc := &Account{LockPos: &sync.Mutex{}, MarPositions: map[string][]*Position{MarketLinear: {
		{Symbol: "A", Side: "long", Contracts: 1}, {Symbol: "A", Side: "short", Contracts: 2}, {Symbol: "B", Contracts: 3}}}}
	acc.MergePositions(MarketLinear, func(p *Position) string { return p.Symbol + "|" + p.Side }, []*Position{
		{Symbol: "A", Side: "long", Contracts: 0}, {Symbol: "C", Contracts: 4}, {Symbol: "A", Side: "short", Contracts: 5}})
	got := acc.MarPositions[MarketLinear]
	if len(got) != 3 || got[0].Symbol != "B" || got[1].Symbol != "C" || got[2].Contracts != 5 {
		t.Fatalf("hedge keys: %+v", got)
	}
	acc.MergePositions(MarketLinear, nil, []*Position{{Symbol: "C", Contracts: 0}})
	if got = acc.MarPositions[MarketLinear]; len(got) != 2 {
		t.Fatalf("closed by symbol: %+v", got)
	}
	orders := []*Order{{Timestamp: 1}, {Timestamp: 5}, {Timestamp: 6}, {Timestamp: 7}}
	if got := ClipOrdersSince(orders, 5, 2); len(got) != 2 || got[0].Timestamp != 5 {
		t.Fatalf("clip orders: %+v", got)
	}
	if NamespaceHash32("bot1") == NamespaceHash32("bot2") || NamespaceHash32("") != 2166136261 {
		t.Fatal("NamespaceHash32")
	}
}

// A spot symbol must stay spot under an explicit market=spot even when the default market type is a contract,
// and the default type is restored afterwards.
func TestArgsMarketTypesExplicitMarket(t *testing.T) {
	resetMarketsCache()
	v := newFakeVenue(t, "argsmt", map[string]interface{}{OptCareMarkets: []string{"spot", "linear"}}, false, "k")
	v.FetchMarkets = func([]string, map[string]interface{}) (MarketMap, *errs.Error) {
		return MarketMap{
			"BTC/USDT":      {ID: "BTCUSDT", Symbol: "BTC/USDT", Type: MarketSpot, Spot: true, Base: "BTC", Quote: "USDT", Precision: &Precision{}},
			"BTC/USDT:USDT": {ID: "BTCUSDT-P", Symbol: "BTC/USDT:USDT", Type: MarketLinear, Contract: true, Linear: true, Base: "BTC", Quote: "USDT", Settle: "USDT", Precision: &Precision{}},
		}, nil
	}
	if _, err := v.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	v.MarketType = MarketLinear
	got := func(args map[string]interface{}) string {
		types, err := v.ArgsMarketTypes(args, []string{"BTC/USDT"})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(types, ",")
	}
	if g := got(map[string]interface{}{ParamMarket: MarketSpot}); g != MarketSpot {
		t.Fatalf("explicit market=spot: %s", g)
	}
	if g := got(map[string]interface{}{}); g != MarketLinear {
		t.Fatalf("default contract type: %s", g)
	}
	if v.MarketType != MarketLinear {
		t.Fatal("default market type must be restored")
	}
}

// Cached API responses are keyed by host: a stub server, the testnet or a mirror must not be served
// (or poison) the production response of the same endpoint.
func TestCacheKeyIncludesHost(t *testing.T) {
	resetMarketsCache()
	prod := newFakeVenue(t, "ckey", map[string]interface{}{}, false, "k")
	test := newFakeVenue(t, "ckey", map[string]interface{}{}, true, "k")
	for _, v := range []*fakeVenue{prod, test} {
		v.Apis = map[string]*Entry{"info": {Path: "info", Host: "rest", Method: "GET"}}
	}
	if prod.GetCacheKey("info", nil) == test.GetCacheKey("info", nil) {
		t.Fatal("prod and test hosts share a cache key")
	}
	if prod.GetCacheKey("info", nil) != prod.GetCacheKey("info", nil) {
		t.Fatal("cache key must be stable")
	}
}
