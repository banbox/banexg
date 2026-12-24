package kraken

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// newFutExchange builds an exchange whose futures REST host is answered by h (instruments from the fixture) and
// whose futures websocket host is wsURL (may be empty).
func newFutExchange(t *testing.T, h banexgtest.Handler, wsURL string) *Kraken {
	t.Helper()
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		if r.Path == "/0/public/AssetPairs" {
			return banexgtest.OK(banexgtest.Fixture(t, "asset_pairs.json"))
		}
		if r.Path == "/derivatives/api/v3/instruments" {
			return banexgtest.OK(banexgtest.Fixture(t, "instruments.json"))
		}
		if h != nil {
			return h(r)
		}
		return banexgtest.Reply{404, "not found"}
	})
	hosts := map[string]interface{}{HostFutures: srv.URL, HostSpot: srv.URL}
	if wsURL != "" {
		hosts[HostWsFutures] = wsURL
	}
	exg, err := New(map[string]interface{}{
		banexg.OptProxy: "no", OptFuturesApiKey: "fut-key", OptFuturesSecret: testSecret, banexg.OptHosts: hosts,
		banexg.OptMarketType: banexg.MarketLinear,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.LoadMarkets(true, nil); err != nil {
		t.Fatal(err)
	}
	return exg
}

func TestSignChallenge(t *testing.T) {
	// independent hashlib/hmac computation of base64(HMAC-SHA512(SHA256(challenge), base64decode(secret)))
	got, err := signChallenge(testSecret, "226aee50-88fc-4618-a42a-34f7709570b2")
	want := "yeAKM+sZ4dwgG1zxhmzaA8PqkDlRacwAFruKS7v9Qf4QcB2/piqybtk6A/sIeLiIsiZXm08WJYWdPd5p/tUI2g=="
	if err != nil || got != want {
		t.Fatalf("challenge sign %v %s", err, got)
	}
}

func TestFetchMyTradesPaging(t *testing.T) {
	var mu sync.Mutex
	var lastTimes []string
	exg := newFutExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		if r.Path != "/derivatives/api/v3/fills" {
			return banexgtest.Reply{404, "not found"}
		}
		mu.Lock()
		defer mu.Unlock()
		last := formOf(t, r.Query).Get("lastFillTime")
		lastTimes = append(lastTimes, last)
		if last == "" { // newest page: 100 fills, the oldest at 2020-07-21T12:00:00.001Z
			return banexgtest.OK(fillsPage(100, 1595332800001, "p1"))
		}
		return banexgtest.OK(banexgtest.Fixture(t, "fut_fills.json"))
	}, "")
	// the second page (fixture) holds fills of 2020-07-22 and 2020-07-21T12:41 which are newer than page one's
	// oldest, so only the unseen one older than `until` matters: paging must follow the oldest time of a page
	res, err := exg.FetchMyTrades("BTC/USD:USD", 1595332800000, 0, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	if len(lastTimes) < 2 || lastTimes[0] != "" || lastTimes[1] != "2020-07-21T12:00:00.001Z" {
		t.Fatalf("paging params %v", lastTimes)
	}
	for i := 1; i < len(res); i++ {
		if res[i].Timestamp < res[i-1].Timestamp {
			t.Fatalf("not ascending at %d", i)
		}
	}
	last := res[len(res)-1]
	if last.ID != "3d57ed09-fbd6-44f1-8e8b-b10e551c5e73" || last.Symbol != "BTC/USD:USD" || last.Side != "buy" || last.Amount != 5490 ||
		last.Price != 9400 || last.Cost != 5490*9400 || !last.Maker || last.Timestamp != 1595425047077 || last.PosSide != banexg.PosSideBoth || last.Fee != nil {
		t.Fatalf("fill %+v", last)
	}
	// without since the newest `limit` are returned, with since the oldest `limit`
	exg2 := newFutExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(banexgtest.Fixture(t, "fut_fills.json"))
	}, "")
	got, err := exg2.FetchMyTrades("", 0, 1, nil)
	if err != nil || len(got) != 1 || got[0].ID != "3d57ed09-fbd6-44f1-8e8b-b10e551c5e73" {
		t.Fatalf("newest limit: %v %+v", err, got)
	}
	got, err = exg2.FetchMyTrades("", 1, 1, nil)
	if err != nil || len(got) != 1 || got[0].ID != "56b86ada-73b0-454d-a95a-e29e3e85b349" || got[0].Maker || got[0].Filled != 5000 {
		t.Fatalf("oldest limit: %v %+v", err, got)
	}
	if _, err = exg2.FetchMyTrades("", 0, 1, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}); err == nil {
		t.Fatal("spot must be rejected")
	}
}

// fillsPage builds a page of n fills of PF_XBTUSD going back one millisecond each from oldestMs+n-1 to oldestMs.
func fillsPage(n int, oldestMs int64, prefix string) string {
	type fill struct {
		FillID   string  `json:"fill_id"`
		Symbol   string  `json:"symbol"`
		Side     string  `json:"side"`
		OrderID  string  `json:"order_id"`
		Size     float64 `json:"size"`
		Price    float64 `json:"price"`
		FillTime string  `json:"fillTime"`
		FillType string  `json:"fillType"`
	}
	fills := make([]fill, n)
	for i := range fills {
		fills[i] = fill{prefix + string(rune('a'+i%26)) + strings.Repeat("x", i/26), "PF_XBTUSD", "sell", prefix, 1, 100,
			isoOf(oldestMs + int64(n-1-i)), "taker"}
	}
	b, _ := json.Marshal(map[string]interface{}{"result": "success", "fills": fills})
	return string(b)
}

func TestSetLeverageAndPreferences(t *testing.T) {
	var puts []banexgtest.Req
	var mu sync.Mutex
	exg := newFutExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.Path {
		case "GET /derivatives/api/v3/leveragepreferences":
			return banexgtest.OK(banexgtest.Fixture(t, "fut_leverage_prefs.json"))
		case "PUT /derivatives/api/v3/leveragepreferences":
			puts = append(puts, *r)
			return banexgtest.OK(`{"result":"success","serverTime":"2022-06-28T15:01:12.762Z"}`)
		case "GET /derivatives/api/v3/openpositions":
			return banexgtest.OK(banexgtest.Fixture(t, "fut_open_positions.json"))
		}
		return banexgtest.Reply{404, "not found"}
	}, "")
	res, err := exg.SetLeverage(5, "BTC/USD:USD", nil) // keeps the isolated mode already configured
	if err != nil || res["result"] != "success" {
		t.Fatalf("set leverage: %v %v", err, res)
	}
	q := formOf(t, puts[0].Query)
	if q.Get("symbol") != "PF_XBTUSD" || q.Get("maxLeverage") != "5" || q.Get("marginMode") != "isolated" || puts[0].Body != "" {
		t.Fatalf("put %+v", puts[0])
	}
	nonce := puts[0].Header.Get("Nonce")
	sign, _ := signFutures(testSecret, "/derivatives/api/v3/leveragepreferences", nonce, puts[0].Query)
	if puts[0].Header.Get("Authent") != sign || puts[0].Header.Get("APIKey") != "fut-key" {
		t.Fatalf("PUT signature: %v", puts[0].Header)
	}
	if cur, _ := exg.GetLeverage("BTC/USD:USD", 0, ""); cur != 5 {
		t.Fatalf("cached leverage %v", cur)
	}
	if _, err = exg.SetLeverage(3, "BTC/USD:USD", map[string]interface{}{banexg.ParamMarginMode: "cross"}); err != nil {
		t.Fatal(err)
	}
	if q = formOf(t, puts[1].Query); q.Get("marginMode") != "cross" || q.Get("maxLeverage") != "3" {
		t.Fatalf("explicit mode: %v", puts[1].Query)
	}
	if _, err = exg.SetLeverage(0, "BTC/USD:USD", nil); err == nil {
		t.Fatal("zero leverage must fail")
	}
	// positions report the configured isolated leverage and the unrealized pnl
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 1 {
		t.Fatalf("positions: %v %v", err, pos)
	}
	p := pos[0]
	if p.Side != "short" || p.Contracts != 1.5 || !p.Isolated || p.MarginMode != banexg.MarginIsolated || p.Leverage != 10 || p.UnrealizedPnl != -12.5 {
		t.Fatalf("position %+v", p)
	}
	if cur, _ := exg.GetLeverage("BTC/USD:USD", 0, ""); cur != 10 {
		t.Fatalf("leverage from position %v", cur)
	}
	if _, err = exg.SetLeverage(5, "BTC/USD", map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}); err == nil {
		t.Fatal("spot has no leverage")
	}
}

func TestLeverageBrackets(t *testing.T) {
	exg := newFutExchange(t, banexgtest.Table("", banexgtest.Reply{404, "not found"}, banexgtest.Routes{
		"GET /derivatives/api/v3/trading/instruments": banexgtest.OK(banexgtest.Fixture(t, "fut_trading_instruments.json")),
	}), "")
	cur, max := exg.GetLeverage("BTC/USD:USD", 100000, "")
	if cur != 0 || max != 50 {
		t.Fatalf("leverage %v %v", cur, max)
	}
	if _, max = exg.GetLeverage("BTC/USD:USD", 600000, ""); max != 25 {
		t.Fatalf("tier 2 max %v", max)
	}
	if _, max = exg.GetLeverage("BTC/USD:USD", 9e9, ""); max != 10 {
		t.Fatalf("above all tiers %v", max)
	}
	// tiered: 1% of the first 500k + 2% of the next 100k
	got, err := exg.CalcMaintMargin("BTC/USD:USD", 600000)
	if err != nil || got < 7000-1e-6 || got > 7000+1e-6 {
		t.Fatalf("maint margin %v %v", got, err)
	}
	if _, err = exg.CalcMaintMargin("ETH/USD:USD", 1); err == nil {
		t.Fatal("unknown symbol must fail")
	}
}
