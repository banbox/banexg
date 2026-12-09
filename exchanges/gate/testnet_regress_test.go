package gate

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Regressions found while verifying against the Gate testnet; fixtures are sanitized testnet responses.

func TestTestnetHostsMatchDocs(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptEnv: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]string{
		HostRest:      "https://api-testnet.gateapi.io/api/v4",
		HostWsSpot:    "wss://ws-testnet.gate.com/v4/ws/spot",
		HostWsLinear:  "wss://ws-testnet.gate.com/v4/ws/futures/usdt",
		HostWsInverse: "wss://fx-ws-testnet.gateio.ws/v4/ws/btc",
	} {
		if got := exg.GetHost(host); got != want {
			t.Errorf("%s: %s want %s", host, got, want)
		}
	}
}

// The testnet answers 404 for /futures/btc: the inverse market is skipped instead of failing every load.
func TestTestnetSkipsInverse(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/spot/currency_pairs"):
			_, _ = w.Write([]byte(pairsJSON))
		case strings.HasSuffix(r.URL.Path, "/futures/usdt/contracts"):
			_, _ = w.Write([]byte(linJSON))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"label":"NOT_FOUND","message":"Resource not found"}`))
		}
	}))
	defer srv.Close()
	exg, err := New(map[string]interface{}{banexg.OptEnv: "test"})
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Test[HostRest] = srv.URL + "/api/v4"
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	if err = exg.LoadLeverageBrackets(false, nil); err != nil && !strings.Contains(err.Error(), "Resource not found") {
		t.Fatal(err)
	}
	for _, p := range paths {
		if strings.Contains(p, "/futures/btc") {
			t.Fatalf("testnet requested %s", p)
		}
	}
	if _, ok := exg.Markets["BTC/USD:BTC"]; ok || exg.Markets["BTC/USDT:USDT"] == nil {
		t.Fatalf("markets: %v", exg.Markets)
	}
}

func TestTestnetErrorLabels(t *testing.T) {
	for label, code := range map[string]int{
		"ORDER_FOK":                   errs.CodeOrderRejected,
		"MARKET_ORDER_SIZE_TOO_LARGE": errs.CodeOrderRejected,
		"LEVERAGE_EXCEEDED":           errs.CodeLeverageInvalid,
		"INCREASE_POSITION":           errs.CodeReduceOnlyRejected,
		"INSUFFICIENT_AVAILABLE":      errs.CodeInsufficientMargin,
		"ORDER_POC_IMMEDIATE":         errs.CodeOrderWouldTrigger,
	} {
		if e := newGateError(label, "m"); e.Code != code {
			t.Errorf("%s: code %d want %d", label, e.Code, code)
		}
	}
}

// Trigger order responses report initial.is_reduce_only (requests send reduce_only).
func TestFutTrigOrderReduceOnly(t *testing.T) {
	resp := `{"id":2130293470743494656,"id_string":"2130293470743494656","create_time":1796736517,"status":"open",
	"initial":{"contract":"BTC_USDT","size":-1,"price":"0","tif":"ioc","is_reduce_only":true,"is_close":false},
	"trigger":{"price":"37946","rule":2,"strategy_type":0,"price_type":0,"expiration":2592000}}`
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /futures/usdt/price_orders/2130293470743494656": {200, resp},
	})
	od, err := exg.FetchOrder("BTC/USDT:USDT", "algo:2130293470743494656", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !od.ReduceOnly || od.Side != banexg.OdSideSell || od.StopLossPrice != 37946 || od.Amount != 0.0001 || od.Type != banexg.OdTypeStopMarket {
		t.Fatalf("trigger order: %+v", od)
	}
}

// Gate requires put.time_in_force on spot price orders.
func TestSpotTriggerSendsTimeInForce(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /spot/price_orders": {200, `{"id":215499}`},
		"GET /account/detail":     {200, `{"user_id":1,"key":{"mode":1}}`},
	})
	for _, c := range []struct {
		odType string
		price  float64
		tif    string
	}{{banexg.OdTypeMarket, 0, "ioc"}, {banexg.OdTypeLimit, 30000, "gtc"}} {
		if _, err := exg.CreateOrder("BTC/USDT", c.odType, banexg.OdSideSell, 0.0001, c.price,
			map[string]interface{}{banexg.ParamStopLossPrice: 31000.0}); err != nil {
			t.Fatal(err)
		}
		var body struct {
			Put map[string]interface{} `json:"put"`
		}
		_ = json.Unmarshal([]byte(lastReq(reqs, "POST", "/spot/price_orders").Body), &body)
		if body.Put["time_in_force"] != c.tif {
			t.Errorf("%s put: %v", c.odType, body.Put)
		}
	}
}

// privateArgs must keep the market type so the initial REST snapshot of WatchBalance/WatchPositions
// reads the watched market instead of falling back to spot.
func TestPrivateArgsKeepMarket(t *testing.T) {
	exg, _ := stubServer(t, nil)
	args, mt, _, err := exg.PrivateArgs(map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || mt != banexg.MarketLinear || args[banexg.ParamMarket] != banexg.MarketLinear {
		t.Fatalf("args=%v mt=%s err=%v", args, mt, err)
	}
}

func TestPositionMaintMargin(t *testing.T) {
	exg, _ := stubServer(t, nil)
	p := &FutPosition{}
	if json.Unmarshal([]byte(`{"contract":"BTC_USDT","size":1,"leverage":"5","margin":"0.95","entry_price":"47432.9","maintenance_margin":"0.0225282525","maintenance_rate":"0.17","mode":"single","time_ms":1796736516000}`), p) != nil {
		t.Fatal("decode")
	}
	pos := parsePosition(exg, p, nil, exg.Markets["BTC/USDT:USDT"])
	if pos.MaintMargin != 0.0225282525 || pos.Contracts != pos.ContractSize || !pos.Isolated {
		t.Fatalf("position: %+v", pos)
	}
}

func TestAscLimit(t *testing.T) {
	rows := []int64{5, 4, 3, 2, 1} // newest first, as served by Gate
	ts := func(v int64) int64 { return v }
	if got := ascLimit(append([]int64(nil), rows...), ts, 2, 0); got[0] != 4 || got[1] != 5 {
		t.Fatalf("newest: %v", got)
	}
	if got := ascLimit(append([]int64(nil), rows...), ts, 2, 1); got[0] != 1 || got[1] != 2 {
		t.Fatalf("oldest: %v", got)
	}
}
