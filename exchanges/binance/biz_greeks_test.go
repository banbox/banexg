package binance

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
)

func optionMarket(id, symbol, optType string) *banexg.Market {
	return &banexg.Market{ID: id, Symbol: symbol, Type: banexg.MarketOption, Option: true, OptionType: optType,
		Info: banexg.InfoOf(map[string]interface{}{"underlying": "BTCUSDT"})}
}

func greeksExchange(t *testing.T, handler http.HandlerFunc) *Binance {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	e, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketOption})
	if err != nil {
		t.Fatal(err)
	}
	e.HttpClient = server.Client()
	e.EnableRateLimit = banexg.BoolFalse
	e.Hosts.Prod[HostEApiPublic] = server.URL
	call, put := optionMarket("BTC-261225-85000-C", "BTC/USDT:USDT-261225-85000-C", "call"), optionMarket("BTC-261225-85000-P", "BTC/USDT:USDT-261225-85000-P", "put")
	e.Markets = banexg.MarketMap{call.Symbol: call, put.Symbol: put}
	e.MarketsById = banexg.MarketArrMap{call.ID: {call}, put.ID: {put}}
	return e
}

func TestFetchGreeks(t *testing.T) {
	marks, index := banexgtest.Fixture(t, "option_mark.json"), banexgtest.Fixture(t, "option_index.json")
	var queries []string
	e := greeksExchange(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Path+"?"+r.URL.RawQuery)
		if r.URL.Path == "/mark" {
			_, _ = w.Write([]byte(marks))
		} else {
			_, _ = w.Write([]byte(index))
		}
	})
	gs, err := e.FetchGreeks(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 2 || len(queries) != 2 || queries[1] != "/index?underlying=BTCUSDT" {
		t.Fatalf("want 2 greeks from 1 mark + 1 index request, got %d greeks, requests %v", len(gs), queries)
	}
	g := gs[0]
	near := func(name string, got, want float64) {
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
	if g.Symbol != "BTC/USDT:USDT-261225-85000-C" || g.TimeStamp != 1796745475999 || g.Info.Get("symbol") == nil {
		t.Errorf("bad identity: %+v", g)
	}
	near("delta", g.Delta, 0.00264807)
	near("gamma", g.Gamma, 0.00000077)
	near("vega", g.Vega, 0.81215441)
	near("theta", g.Theta, -2.59093289)
	near("markIV", g.MarkIV, 0.974)
	near("bidIV", g.BidIV, 0) // -1 means no bid
	near("askIV", g.AskIV, 1.07698739)
	near("mark", g.MarkPrice, 7.23)
	near("underlying", g.Underlying, 46497.40847826)
	near("put delta", gs[1].Delta, -0.99735193)

	// a single symbol (also given as exchange id) is requested by id and filtered
	queries = nil
	gs, err = e.FetchGreeks([]string{"BTC-261225-85000-P"}, nil)
	if err != nil || len(gs) != 1 || gs[0].Symbol != "BTC/USDT:USDT-261225-85000-P" || queries[0] != "/mark?symbol=BTC-261225-85000-P" {
		t.Fatalf("symbol scoped: %v %v %v", gs, err, queries)
	}
}

func TestFetchGreeksRejectsNonOption(t *testing.T) {
	e := greeksExchange(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected request") })
	e.Markets["BTC/USDT"] = &banexg.Market{ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true}
	if _, err := e.FetchGreeks([]string{"BTC/USDT"}, nil); err == nil {
		t.Fatal("expected error for a non-option symbol")
	}
}

func TestLive_Greeks(t *testing.T) {
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	e, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketOption, banexg.OptCareMarkets: []string{banexg.MarketOption}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = banexgtest.RetryOnce(t, func() (banexg.MarketMap, *errs.Error) { return e.LoadMarkets(false, nil) }); err != nil {
		t.Fatal(err)
	}
	gs, gerr := banexgtest.RetryOnce(t, func() ([]*banexg.OptionGreeks, *errs.Error) { return e.FetchGreeks(nil, nil) })
	if gerr != nil || len(gs) == 0 {
		t.Fatalf("greeks: %d %v", len(gs), gerr)
	}
	var ok int
	for _, g := range gs {
		if g.Delta < -1 || g.Delta > 1 || g.MarkIV < 0 || g.MarkIV > 10 {
			t.Fatalf("out of range: %+v", g)
		}
		if g.Delta != 0 && g.MarkIV > 0 && g.Underlying > 0 && g.TimeStamp > 0 {
			ok++
		}
	}
	if ok == 0 {
		t.Fatalf("no complete greeks among %d", len(gs))
	}
	one, gerr := e.FetchGreeks([]string{gs[0].Symbol}, nil)
	if gerr != nil || len(one) != 1 {
		t.Fatalf("symbol scoped %s: %v %v", gs[0].Symbol, one, gerr)
	}
	if id := gs[0].Info.Get("symbol").(string); e.SymbolByID(id, banexg.MarketOption) != gs[0].Symbol || e.MarketByID(id, "").ID != id {
		t.Fatalf("SymbolOf/MarketOf mismatch for %s: %s", id, gs[0].Symbol)
	}
	t.Logf("%d options, %d complete, e.g. %+v", len(gs), ok, *gs[0])
}

func TestFetchOptionMarkets(t *testing.T) {
	info := banexgtest.Fixture(t, "option_exchange_info.json")
	e := greeksExchange(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(info)) })
	mars, err := e.FetchMarkets([]string{banexg.MarketOption}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// integer strikes drop the ".000" padding, fractional ones keep their digits (same as deribit)
	for symbol, strike := range map[string]float64{
		"BTC/USDT:USDT-261225-85000-C": 85000, "ETH/USDT:USDT-261225-2400-P": 2400,
	} {
		m := mars[symbol]
		if m == nil || m.Strike != strike || !m.Option || !m.Active || m.Type != banexg.MarketOption || m.Base == "" || m.Settle != "USDT" {
			t.Errorf("%s: bad market %+v (have %v)", symbol, m, len(mars))
		}
	}
	var frac int
	for symbol, m := range mars {
		if m.Strike < 1 {
			frac++
			if !strings.HasSuffix(symbol, "-"+utils.FmtFloat(m.Strike)+"-"+strings.ToUpper(m.OptionType[:1])) || strings.Contains(symbol, "00-") {
				t.Errorf("fractional strike symbol %s", symbol)
			}
		}
	}
	if frac == 0 {
		t.Error("fixture lacks a fractional strike")
	}
}

func TestMapOptionMarketWithoutBaseAsset(t *testing.T) {
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	m := e.mapMarket(&BnbMarket{Symbol: "BTC-261225-85000-C", Underlying: "BTCUSDT", QuoteAsset: "USDT", Side: "CALL", StrikePrice: "85000.000", ExpiryDate: 1798185600000, Status: "TRADING"}, nil)
	if m.Type != banexg.MarketOption || m.Base != "BTC" || m.Quote != "USDT" || m.Settle != "USDT" || !m.Option || !m.Active || m.Symbol != "BTC/USDT:USDT-261225-85000-C" || m.Underlying != "BTCUSDT" || m.OptionType != "call" {
		t.Errorf("bad option market: %+v", m)
	}
	if m.Exercise != banexg.ExerciseEuropean || m.Rules == nil || m.Rules.Delivery != banexg.DeliveryCash {
		t.Errorf("exercise style and delivery are data: %+v %+v", m.Exercise, m.Rules)
	}
	if spot := e.mapMarket(&BnbMarket{Symbol: "BTCUSDT", BaseAsset: "BTC", QuoteAsset: "USDT", Status: "TRADING"}, nil); spot.Exercise != "" || spot.Rules != nil {
		t.Errorf("only options carry an exercise style: %+v", spot)
	}
}
