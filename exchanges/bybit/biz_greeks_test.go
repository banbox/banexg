package bybit

import (
	"context"
	"math"
	"os"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

func TestFetchGreeks(t *testing.T) {
	body, rerr := os.ReadFile("testdata/option_tickers.json")
	if rerr != nil {
		t.Fatal(rerr)
	}
	exg := newBybitWithMarket("BTC-10DEC26-42000-P-USDT", "BTC/USDT:USDT-10DEC26-42000-P", banexg.MarketOption)
	seedMarket(exg, "BTC-10DEC26-54000-C-USDT", "BTC/USDT:USDT-10DEC26-54000-C", banexg.MarketOption)
	setBybitTestRequest(t, func(_ context.Context, endpoint string, params map[string]interface{}, _ int, _ bool, _ bool) *banexg.HttpRes {
		if endpoint != MethodPublicGetV5MarketTickers || params["category"] != banexg.MarketOption || params["baseCoin"] != "BTC" {
			t.Fatalf("unexpected request %s %v", endpoint, params)
		}
		return &banexg.HttpRes{Status: 200, Content: string(body)}
	})
	gs, err := exg.FetchGreeks(nil, map[string]interface{}{"baseCoin": "BTC"})
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 2 {
		t.Fatalf("want 2 greeks, got %d", len(gs))
	}
	g := gs[0]
	near := func(name string, got, want float64) {
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
	near("delta", g.Delta, -0.06158222)
	near("gamma", g.Gamma, 0.00003152)
	near("vega", g.Vega, 4.02416082)
	near("theta", g.Theta, -132.04004197)
	near("markIV", g.MarkIV, 1.1656)
	near("bidIV", g.BidIV, 1.2099)
	near("askIV", g.AskIV, 1.2212)
	near("mark", g.MarkPrice, 106.07621349)
	near("underlying", g.Underlying, 47447.00404203)
	if g.Symbol == "" || g.TimeStamp == 0 || g.Info.Map()["delta"] == nil {
		t.Errorf("incomplete greeks: %+v", g)
	}
}

func TestFetchGreeksNeedsScope(t *testing.T) {
	exg := newBybitWithMarket("BTC-10DEC26-42000-P-USDT", "BTC/USDT:USDT-10DEC26-42000-P", banexg.MarketOption)
	if _, err := exg.FetchGreeks(nil, nil); err == nil {
		t.Fatal("expected error without symbols or baseCoin")
	}
}

func TestLive_Greeks(t *testing.T) {
	if os.Getenv("BANEXG_LIVE") != "1" {
		t.Skip("set BANEXG_LIVE=1 to run live public endpoint tests")
	}
	log.Setup("info", "")
	exg, err := New(map[string]interface{}{banexg.OptCareMarkets: []string{banexg.MarketOption}})
	if err != nil {
		t.Fatal(err)
	}
	exg.Has[""][banexg.ApiFetchCurrencies] = banexg.HasFail // the coin list is a private endpoint
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	gs, gerr := exg.FetchGreeks(nil, map[string]interface{}{"baseCoin": "BTC"})
	if gerr != nil {
		t.Fatal(gerr)
	}
	if len(gs) == 0 {
		t.Fatal("no option greeks")
	}
	var withDelta int
	for _, g := range gs {
		if g.Delta != 0 && g.MarkIV > 0 && g.Underlying > 0 {
			withDelta++
		}
	}
	if withDelta == 0 {
		t.Fatalf("no option with delta/iv/underlying among %d", len(gs))
	}
	one, gerr := exg.FetchGreeks([]string{gs[0].Symbol}, nil)
	if gerr != nil || len(one) != 1 || one[0].Delta == 0 {
		t.Fatalf("symbol scoped greeks %s: %v %v", gs[0].Symbol, one, gerr)
	}
	t.Logf("%d options, %d with greeks, e.g. %+v", len(gs), withDelta, *gs[0])
}

func TestFetchTickersCoversEveryOptionBaseCoin(t *testing.T) {
	exg := newBybitWithMarket("BTC-10DEC26-42000-P-USDT", "BTC/USDT:USDT-10DEC26-42000-P", banexg.MarketOption)
	m := exg.Markets["BTC/USDT:USDT-10DEC26-42000-P"]
	m.Base, m.Active, m.Option = "BTC", true, true
	var bases []interface{}
	setBybitTestRequest(t, func(_ context.Context, _ string, params map[string]interface{}, _ int, _ bool, _ bool) *banexg.HttpRes {
		bases = append(bases, params["baseCoin"])
		return &banexg.HttpRes{Status: 200, Content: `{"retCode":0,"result":{"category":"option","list":[{"symbol":"BTC-10DEC26-42000-P-USDT","lastPrice":"120"}]}}`}
	})
	rows, err := exg.FetchTickers(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketOption})
	if err != nil || len(rows) != 1 || len(bases) != 1 || bases[0] != "BTC" {
		t.Fatalf("%v %v %v", rows, err, bases)
	}
}

func TestOptionStreamsAreLimitedToSubscribedContracts(t *testing.T) {
	exg := newBybitWithMarket("BTC-10DEC26-42000-P-USDT", "BTC/USDT:USDT-10DEC26-42000-P", banexg.MarketOption)
	exg.Markets["BTC/USDT:USDT-10DEC26-42000-P"].Option = true
	_, _, err := bybitWsKlineTopics(exg, [][2]string{{"BTC/USDT:USDT-10DEC26-42000-P", "1m"}})
	if err == nil || err.Code != errs.CodeNotSupport {
		t.Errorf("option klines: %v", err)
	}
	exg.AddWsChanRefs("k", "BTC/USDT:USDT-10DEC26-42000-P")
	if !exg.HasWsChanRef("k", "BTC/USDT:USDT-10DEC26-42000-P") || exg.HasWsChanRef("k", "BTC/USDT:USDT-10DEC26-54000-C") {
		t.Error("channel reference lookup")
	}
}
