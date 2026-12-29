package binance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

type spotCall struct {
	method, path string
	form         url.Values
}

// spotExchange serves a spot Binance whose private host answers with handler(call); a default linear market
// type is set on purpose: the spot paths must not depend on it.
func spotExchange(t *testing.T, handler func(c spotCall) string) (*Binance, *[]spotCall) {
	t.Helper()
	var calls []spotCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		c := spotCall{r.Method, r.URL.Path, r.Form}
		calls = append(calls, c)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(handler(c)))
	}))
	t.Cleanup(srv.Close)
	e, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "unit-key", banexg.OptApiSecret: "unit-secret", banexg.OptMarketType: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	e.HttpClient = srv.Client()
	e.EnableRateLimit = banexg.BoolFalse
	e.Hosts.Prod[HostPrivate] = srv.URL
	e.Markets = banexg.MarketMap{"BTC/USDT": {ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true, Base: "BTC", Quote: "USDT",
		Precision: &banexg.Precision{Amount: 0.0001, Price: 0.01, ModeAmount: banexg.PrecModeTickSize, ModePrice: banexg.PrecModeTickSize}}}
	return e, &calls
}

func spotTradeRow(id, orderID int64, ts int64, buyer bool) map[string]interface{} {
	return map[string]interface{}{"symbol": "BTCUSDT", "id": id, "orderId": orderID, "price": "100.5", "qty": "0.2", "quoteQty": "20.1",
		"commission": "0.0001", "commissionAsset": "BTC", "time": ts, "isBuyer": buyer, "isMaker": !buyer}
}

func TestSpotFetchMyTradesPagesByFromId(t *testing.T) {
	e, calls := spotExchange(t, func(c spotCall) string {
		var rows []map[string]interface{}
		if c.form.Get("fromId") == "" { // first page: a full page of 1000 fills from startTime
			for i := int64(1); i <= 1000; i++ {
				rows = append(rows, spotTradeRow(i, 7, 1000+i, true))
			}
		} else { // second page: the last fill is past until and must be dropped
			rows = []map[string]interface{}{spotTradeRow(1001, 7, 3000, false), spotTradeRow(1002, 8, 3001, false), spotTradeRow(1003, 8, 9000, false)}
		}
		b, _ := json.Marshal(rows)
		return string(b)
	})
	trades, err := e.FetchMyTrades("BTC/USDT", 1000, 0, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot, banexg.ParamUntil: int64(5000)})
	if err != nil || len(trades) != 1002 {
		t.Fatalf("%v len=%d", err, len(trades))
	}
	c0, c1 := (*calls)[0], (*calls)[1]
	if c0.method != "GET" || !strings.HasSuffix(c0.path, "/myTrades") || c0.form.Get("startTime") != "1000" || c0.form.Get("endTime") != "" ||
		c0.form.Get("limit") != "1000" || c0.form.Get("symbol") != "BTCUSDT" {
		t.Fatalf("first request: %v", c0.form)
	}
	if c1.form.Get("fromId") != "1001" || c1.form.Get("startTime") != "" {
		t.Fatalf("second request: %v", c1.form)
	}
	last, first := trades[1001], trades[0]
	if last.ID != "1002" || last.Side != banexg.OdSideSell || !last.Maker || last.Order != "8" || last.Filled != 0.2 || last.Symbol != "BTC/USDT" {
		t.Fatalf("last: %+v", last)
	}
	if first.Side != banexg.OdSideBuy || first.Amount != 0.2 || first.Price != 100.5 || first.Cost != 20.1 || first.Timestamp != 1001 ||
		first.Fee == nil || first.Fee.Currency != "BTC" || first.Fee.Cost != 0.0001 || first.Fee.QuoteCost != 0.0001*100.5 || first.Info == nil {
		t.Fatalf("first: %+v fee=%+v", first, first.Fee)
	}
}

func TestSpotFetchMyTradesLimitAndRecent(t *testing.T) {
	e, calls := spotExchange(t, func(c spotCall) string {
		return fmt.Sprintf(`[%s,%s]`, mustJSON(spotTradeRow(5, 1, 50, true)), mustJSON(spotTradeRow(6, 1, 60, true)))
	})
	trades, err := e.FetchMyTrades("BTC/USDT", 0, 2, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot, banexg.ParamUntil: int64(100)})
	if err != nil || len(trades) != 2 || trades[0].ID != "5" {
		t.Fatalf("%v %+v", err, trades)
	}
	if f := (*calls)[0].form; f.Get("limit") != "2" || f.Get("endTime") != "100" || f.Get("startTime") != "" || len(*calls) != 1 {
		t.Fatalf("recent request: %v calls=%d", f, len(*calls))
	}
	if _, err = e.FetchMyTrades("BTC/USDT", 0, 0, map[string]interface{}{banexg.ParamMarket: banexg.MarketMargin}); err == nil {
		t.Fatal("margin must be rejected")
	}
}

var spotParams = map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}

func mustJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSpotEditOrderCancelReplace(t *testing.T) {
	open, _ := os.ReadFile("testdata/spot_order_open.json")
	for _, tc := range []struct {
		name, patch, wantType, wantTif string
	}{
		{"gtc", ``, "LIMIT", "GTC"},
		{"ioc", `"timeInForce":"IOC",`, "LIMIT", "IOC"},
		{"post-only", `"type":"LIMIT_MAKER",`, "LIMIT_MAKER", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := string(open)
			if tc.patch != "" {
				key := strings.SplitN(tc.patch, `"`, 3)[1]
				old = strings.Replace(old, `"`+key+`":"`+map[string]string{"timeInForce": "GTC", "type": "LIMIT"}[key]+`",`, tc.patch, 1)
			}
			e, calls := spotExchange(t, func(c spotCall) string {
				if strings.HasSuffix(c.path, "/order/cancelReplace") {
					return `{"cancelResult":"SUCCESS","newOrderResult":"SUCCESS","cancelResponse":{"symbol":"BTCUSDT","orderId":2187751,"status":"CANCELED","type":"LIMIT","side":"BUY"},` +
						`"newOrderResponse":{"symbol":"BTCUSDT","orderId":2187999,"clientOrderId":"new1","transactTime":1796736070000,"price":"37900.00000000","origQty":"0.00500000","executedQty":"0.00000000","cummulativeQuoteQty":"0","status":"NEW","timeInForce":"GTC","type":"LIMIT","side":"BUY"}}`
				}
				return old
			})
			od, err := e.EditOrder("BTC/USDT", "2187751", "buy", 0.005, 37900.004, spotParams)
			if err != nil {
				t.Fatal(err)
			}
			if len(*calls) != 2 || (*calls)[0].method != "GET" || (*calls)[1].method != "POST" {
				t.Fatalf("calls: %+v", *calls)
			}
			f := (*calls)[1].form
			if f.Get("cancelReplaceMode") != "STOP_ON_FAILURE" || f.Get("cancelOrderId") != "2187751" || f.Get("cancelOrigClientOrderId") != "" ||
				f.Get("type") != tc.wantType || f.Get("timeInForce") != tc.wantTif || f.Get("side") != "BUY" || f.Get("symbol") != "BTCUSDT" ||
				f.Get("quantity") != "0.005" || f.Get("price") != "37900" || f.Get("newOrderRespType") != "FULL" {
				t.Fatalf("request: %v", f)
			}
			if od.ID != "2187999" || od.Status != banexg.OdStatusOpen || od.Price != 37900 || od.Amount != 0.005 || od.Symbol != "BTC/USDT" {
				t.Fatalf("order: %+v", od)
			}
		})
	}
	// only limit orders can be replaced
	e, calls := spotExchange(t, func(spotCall) string {
		return strings.Replace(string(open), `"type":"LIMIT"`, `"type":"STOP_LOSS_LIMIT"`, 1)
	})
	if _, err := e.EditOrder("BTC/USDT", "2187751", "buy", 0.005, 37900, spotParams); err == nil || len(*calls) != 1 {
		t.Fatalf("stop order edit: %v calls=%d", err, len(*calls))
	}
}

func TestSpotFillsFeeByAsset(t *testing.T) {
	fill := func(commission, asset string) *SpotFill {
		return &SpotFill{Price: "10", Qty: "1", Commission: commission, CommissionAsset: asset}
	}
	_, _, fee := calcFills([]*SpotFill{fill("0.01", "BNB"), fill("0.02", "BNB")}, "DOGE/USDT")
	if fee.Currency != "BNB" || fee.Cost != 0.03 || fee.QuoteCost != 0 {
		t.Fatalf("bnb: %+v", fee)
	}
	_, _, fee = calcFills([]*SpotFill{fill("0.001", "DOGE"), fill("0.002", "DOGE")}, "DOGE/USDT")
	if fee.Currency != "DOGE" || fee.Cost != 0.003 || fee.QuoteCost != 0.03 {
		t.Fatalf("base: %+v", fee)
	}
	_, _, fee = calcFills([]*SpotFill{fill("0.01", "BNB"), fill("0.001", "DOGE")}, "DOGE/USDT")
	if fee.Currency != "" || fee.Cost != 0 {
		t.Fatalf("mixed: %+v", fee)
	}
}
