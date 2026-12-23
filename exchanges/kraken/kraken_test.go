package kraken

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// testSecret is a synthetic base64 secret (same as the python-kraken-sdk unit tests).
var testSecret = base64.StdEncoding.EncodeToString([]byte("python-kraken-sdk unit-test secret value"))

func TestSignSpotOfficialVector(t *testing.T) {
	// https://docs.kraken.com/api/docs/guides/spot-rest-auth
	secret := "kQH5HW/8p1uGOVjbgWA7FunAmGO8lsSUXNsu3eow76sz84Q18fWxnyRzBHCd3pd5nE9qa99HAZtuZuj6F1huXg=="
	payload := "nonce=1616492376594&ordertype=limit&pair=XBTUSD&price=37500&type=buy&volume=1.25"
	got, err := signSpot(secret, "/0/private/AddOrder", "1616492376594", payload)
	if err != nil {
		t.Fatal(err)
	}
	want := "4/dpxb3iT4tp/ZCVEwSnEsLxx0bqyhLpdfOpc6fn7OR8+UClSV5n9E6aSS8MPtnRfp32bAb0nmbRn6H8ndwLUQ=="
	if got != want {
		t.Fatalf("spot sign\n got %s\nwant %s", got, want)
	}
}

// The futures docs publish no vector; this one is the python-kraken-sdk golden value, which matches an
// independent hashlib/hmac computation of base64(HMAC-SHA512(SHA256(postData+nonce+endpoint))).
func TestSignFuturesVector(t *testing.T) {
	want := "Txi+gJVXe3EN1brXYQ46FuV6UVtEVSKhc6dYMhPb7a/HXZLGvO6m9UUg+KVKqhLxrbllOPI7qRkHYmPfJZZSGA=="
	for _, ep := range []string{"/api/v3/sendorder", "/derivatives/api/v3/sendorder"} {
		got, err := signFutures(testSecret, ep, "1616492376594", "orderType=lmt&symbol=PI_XBTUSD")
		if err != nil || got != want {
			t.Fatalf("futures sign %s: %v %s", ep, err, got)
		}
	}
}

func TestCodeOf(t *testing.T) {
	cases := map[string]string{"XXBT": "BTC", "XBT": "BTC", "ZUSD": "USD", "XETH": "ETH", "XXDG": "DOGE", "XBT.M": "BTC", "ETH2.S": "ETH2", "SOL": "SOL", "usdt": "USDT"}
	for in, want := range cases {
		if got := codeOf(in); got != want {
			t.Errorf("codeOf(%s)=%s want %s", in, got, want)
		}
	}
}

func TestChecksumNum(t *testing.T) {
	cases := []struct {
		v    float64
		dec  int
		want string
	}{{45285.2, 1, "452852"}, {0.001, 8, "100000"}, {0.00006, 8, "6000"}, {0.5, 8, "50000000"}}
	for _, c := range cases {
		if got := checksumNum(c.v, c.dec); got != c.want {
			t.Errorf("checksumNum(%v,%d)=%s want %s", c.v, c.dec, got, c.want)
		}
	}
}

type capture struct {
	mu      sync.Mutex
	path    string
	method  string
	header  http.Header
	body    string
	query   string
	replies map[string]string
}

func newMockExchange(t *testing.T, replies map[string]string) (*Kraken, *capture) {
	t.Helper()
	cp := &capture{replies: replies}
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		reply, ok := cp.replies[r.Path]
		if !ok {
			return banexgtest.Reply{404, "404 page not found\n"}
		}
		if name, isFile := strings.CutPrefix(reply, "file:"); isFile {
			return banexgtest.OK(banexgtest.Fixture(t, name))
		}
		// private calls: remember the request
		cp.mu.Lock()
		cp.path, cp.method, cp.header, cp.body, cp.query = r.Path, r.Method, r.Header, r.Body, r.Query
		cp.mu.Unlock()
		return banexgtest.OK(reply)
	})
	exg, err := New(map[string]interface{}{
		banexg.OptProxy: "no", banexg.OptApiKey: "spot-key", banexg.OptApiSecret: testSecret,
		OptFuturesApiKey: "fut-key", OptFuturesSecret: testSecret,
		banexg.OptHosts: map[string]interface{}{HostSpot: srv.URL, HostFutures: srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.LoadMarkets(true, nil); err != nil {
		t.Fatal(err)
	}
	return exg, cp
}

var baseReplies = map[string]string{
	"/0/public/AssetPairs":            "file:asset_pairs.json",
	"/derivatives/api/v3/instruments": "file:instruments.json",
}

func TestMarkets(t *testing.T) {
	exg, _ := newMockExchange(t, baseReplies)
	m, err := exg.GetMarket("BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "XXBTZUSD" || m.Base != "BTC" || m.Quote != "USD" || !m.Spot || !m.Active || !m.Margin {
		t.Fatalf("spot market: %+v", m)
	}
	if m.Precision.Price != 0.1 || m.Precision.Amount != 8 || m.Limits.Amount.Min != 0.00006 {
		t.Fatalf("spot precision: %+v %+v", m.Precision, m.Limits.Amount)
	}
	if byAlt := exg.marketByID("XBTUSD", banexg.MarketSpot); byAlt == nil || byAlt.Symbol != "BTC/USD" {
		t.Fatalf("altname lookup: %v", byAlt)
	}
	if doge, err := exg.GetMarket("DOGE/USD"); err != nil || doge.ID != "XDGUSD" {
		t.Fatalf("doge: %v %v", doge, err)
	}
	perp, err := exg.GetMarket("BTC/USD:USD")
	if err != nil {
		t.Fatal(err)
	}
	if perp.ID != "PF_XBTUSD" || !perp.Swap || !perp.Linear || perp.ContractSize != 1 || perp.Precision.Amount != 1e-4 || perp.Precision.Price != 1 {
		t.Fatalf("perp: %+v %+v", perp, perp.Precision)
	}
	dated, err := exg.GetMarket("BTC/USD:USD-261225")
	if err != nil || !dated.Future || dated.Swap || dated.Expiry == 0 {
		t.Fatalf("dated: %+v %v", dated, err)
	}
}

func formOf(t *testing.T, s string) url.Values {
	t.Helper()
	v, err := url.ParseQuery(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestCreateSpotLimitPostOnly(t *testing.T) {
	replies := map[string]string{"/0/private/AddOrder": `{"error":[],"result":{"descr":{"order":"buy 1.25 XBTUSD @ limit 37500"},"txid":["OAVY7T-MV5VK-KHDF5X"]}}`}
	for k, v := range baseReplies {
		replies[k] = v
	}
	exg, cp := newMockExchange(t, replies)
	od, err := exg.CreateOrder("BTC/USD", banexg.OdTypeLimit, "BUY", 1.25, 37500.04, map[string]interface{}{
		banexg.ParamPostOnly: true, banexg.ParamClientOrderId: "cid-1", banexg.ParamTimeInForce: "GTC"})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "OAVY7T-MV5VK-KHDF5X" || od.Price != 37500 || od.Amount != 1.25 || od.Type != banexg.OdTypeLimit || !od.PostOnly || od.Status != banexg.OdStatusOpen {
		t.Fatalf("order: %+v", od)
	}
	f := formOf(t, cp.body)
	want := map[string]string{"pair": "XXBTZUSD", "type": "buy", "ordertype": "limit", "volume": "1.25", "price": "37500", "oflags": "post", "cl_ord_id": "cid-1", "timeinforce": "GTC"}
	for k, v := range want {
		if f.Get(k) != v {
			t.Errorf("%s=%q want %q (body %s)", k, f.Get(k), v, cp.body)
		}
	}
	nonce := f.Get("nonce")
	if cp.header.Get("API-Key") != "spot-key" || nonce == "" {
		t.Fatalf("headers %v nonce %q", cp.header, nonce)
	}
	sign, _ := signSpot(testSecret, "/0/private/AddOrder", nonce, cp.body)
	if cp.header.Get("API-Sign") != sign {
		t.Fatalf("API-Sign mismatch")
	}
}

func TestCreateSpotStopLossLimit(t *testing.T) {
	replies := map[string]string{"/0/private/AddOrder": `{"error":[],"result":{"descr":{"order":"x"},"txid":["T1"]}}`}
	for k, v := range baseReplies {
		replies[k] = v
	}
	exg, cp := newMockExchange(t, replies)
	od, err := exg.CreateOrder("BTC/USD", banexg.OdTypeLimit, "sell", 0.1, 28900, map[string]interface{}{banexg.ParamStopLossPrice: 29000.0})
	if err != nil {
		t.Fatal(err)
	}
	f := formOf(t, cp.body)
	if f.Get("ordertype") != "stop-loss-limit" || f.Get("price") != "29000" || f.Get("price2") != "28900" {
		t.Fatalf("body %s", cp.body)
	}
	if od.TriggerPrice != 29000 || od.Price != 28900 || od.Type != banexg.OdTypeStopLimit {
		t.Fatalf("order %+v", od)
	}
	if _, err = exg.CreateOrder("BTC/USD", banexg.OdTypeLimit, "buy", 1, 1, map[string]interface{}{banexg.ParamTimeInForce: "FOK"}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("FOK should be unsupported: %v", err)
	}
}

func TestCreateFuturesOrders(t *testing.T) {
	replies := map[string]string{"/derivatives/api/v3/sendorder": `{"result":"success","sendStatus":{"order_id":"2ce038ae","status":"placed","receivedTime":"2023-04-07T15:18:04.699Z","orderEvents":[]}}`}
	for k, v := range baseReplies {
		replies[k] = v
	}
	exg, cp := newMockExchange(t, replies)
	od, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, "buy", 0.123456, 47000.4, map[string]interface{}{
		banexg.ParamPostOnly: true, banexg.ParamReduceOnly: true, banexg.ParamClientOrderId: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	f := formOf(t, cp.body)
	want := map[string]string{"orderType": "post", "symbol": "PF_XBTUSD", "side": "buy", "size": "0.1234", "limitPrice": "47000", "reduceOnly": "true", "cliOrdId": "c1"}
	for k, v := range want {
		if f.Get(k) != v {
			t.Errorf("%s=%q want %q (body %s)", k, f.Get(k), v, cp.body)
		}
	}
	if od.ID != "2ce038ae" || od.Symbol != "BTC/USD:USD" || od.Amount != 0.1234 || !od.PostOnly || od.Timestamp == 0 {
		t.Fatalf("order %+v", od)
	}
	nonce := cp.header.Get("Nonce")
	sign, _ := signFutures(testSecret, "/api/v3/sendorder", nonce, cp.body)
	if cp.header.Get("APIKey") != "fut-key" || cp.header.Get("Authent") != sign || cp.method != "POST" {
		t.Fatalf("auth headers %v", cp.header)
	}
	if _, err = exg.CreateOrder("BTC/USD:USD", banexg.OdTypeMarket, "sell", 1, 0, map[string]interface{}{banexg.ParamTakeProfitPrice: 50000.0, banexg.ParamTriggerBy: "mark"}); err != nil {
		t.Fatal(err)
	}
	f = formOf(t, cp.body)
	if f.Get("orderType") != "take_profit" || f.Get("stopPrice") != "50000" || f.Get("triggerSignal") != "mark" || f.Get("limitPrice") != "" {
		t.Fatalf("take profit body %s", cp.body)
	}
	if _, err = exg.CreateOrder("BTC/USD:USD", banexg.OdTypeMarket, "buy", 1, 0, nil); err != nil || formOf(t, cp.body).Get("orderType") != "mkt" {
		t.Fatalf("market order: %v %s", err, cp.body)
	}
}

func TestFuturesSendStatusErrors(t *testing.T) {
	cases := map[string]int{"insufficientAvailableFunds": errs.CodeInsufficientMargin, "postWouldExecute": errs.CodeOrderWouldTrigger,
		"marketSuspended": errs.CodeMarketUnavailable, "wouldNotReducePosition": errs.CodeReduceOnlyRejected, "weird": errs.CodeExchangeError}
	for status, code := range cases {
		if err := checkFutStatus(status, "placed"); err == nil || err.Code != code {
			t.Errorf("%s -> %v want code %d", status, err, code)
		}
	}
	if checkFutStatus("placed", "placed") != nil {
		t.Error("placed must pass")
	}
}

func TestSpotErrorMapping(t *testing.T) {
	cases := map[string]int{"EAPI:Invalid key": errs.CodeAccKeyError, "EOrder:Insufficient funds": errs.CodeInsufficientFunds,
		"EOrder:Unknown order": errs.CodeOrderNotFound, "EOrder:Order minimum not met": errs.CodeOrderRejected,
		"EGeneral:Invalid arguments:volume": errs.CodeParamInvalid, "EAPI:Rate limit exceeded": errs.CodeRateLimit,
		"EQuery:Unknown asset pair": errs.CodeSymbolInvalid, "EService:Market in cancel_only mode": errs.CodeMarketUnavailable, "EFoo:bar": errs.CodeExchangeError}
	for msg, code := range cases {
		if err := mapSpotError([]string{msg}); err.Code != code {
			t.Errorf("%s -> %d want %d", msg, err.Code, code)
		}
	}
}

func TestParseSpotOrders(t *testing.T) {
	exg, _ := newMockExchange(t, baseReplies)
	data, _ := os.ReadFile("testdata/spot_orders.json")
	var env spotEnvelope
	_ = json.Unmarshal(data, &env)
	var rsp struct {
		Open json.RawMessage `json:"open"`
	}
	_ = json.Unmarshal(env.Result, &rsp)
	items, infos, err := decodeMap[SpotOrder](rsp.Open)
	if err != nil {
		t.Fatal(err)
	}
	part := parseSpotOrder(exg, "OQCLML-BW3P3-BUCMWZ", items["OQCLML-BW3P3-BUCMWZ"], infos["OQCLML-BW3P3-BUCMWZ"])
	if part.Status != banexg.OdStatusPartFilled || part.Symbol != "BTC/USD" || part.Filled != 0.375 || part.Remaining != 0.875 ||
		part.Type != banexg.OdTypeLimit || !part.PostOnly || part.ClientOrderID != "my-id-1" || part.Timestamp != 1688666559897 || part.Side != "buy" {
		t.Fatalf("partial: %+v", part)
	}
	done := parseSpotOrder(exg, "OB5VMB-B4U2U-DK2WRW", items["OB5VMB-B4U2U-DK2WRW"], nil)
	if done.Status != banexg.OdStatusFilled || done.Remaining != 0 || done.TriggerPrice != 29000 || done.Price != 28900 ||
		done.Type != banexg.OdTypeStopLimit || done.Fee == nil || done.Fee.Currency != "BTC" || done.Fee.Cost != 7.51 {
		t.Fatalf("done: %+v fee %+v", done, done.Fee)
	}
}

func TestParseFutOrderStatus(t *testing.T) {
	exg, _ := newMockExchange(t, baseReplies)
	data, _ := os.ReadFile("testdata/fut_order_status.json")
	var rsp struct {
		Orders []FutOrderStatus `json:"orders"`
	}
	if err := json.Unmarshal(data, &rsp); err != nil {
		t.Fatal(err)
	}
	od := parseFutOrderStatus(exg, &rsp.Orders[0])
	if od.ID != "a111f276-95fd-47fc-b77b-709c5ab2e9e1" || od.Status != banexg.OdStatusOpen || od.Amount != 0.1 || od.Price != 40 || od.Side != "buy" || od.Timestamp != 1770984543738 {
		t.Fatalf("order %+v", od)
	}
	if od.PositionSide != banexg.PosSideBoth {
		t.Fatalf("position side %q", od.PositionSide)
	}
	rsp.Orders[0].Status, rsp.Orders[0].Order.Filled = "FULLY_EXECUTED", 0.1
	if od = parseFutOrderStatus(exg, &rsp.Orders[0]); od.Status != banexg.OdStatusFilled || od.Remaining != 0 {
		t.Fatalf("filled %+v", od)
	}
}

func TestSpotTestEnvUnsupported(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptProxy: "no", banexg.OptEnv: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exg.RequestData("t", MethodSpotAssetPairs, nil); err == nil || err.Code != errs.CodeSandboxNotSupport {
		t.Fatalf("spot on test env: %v", err)
	}
}

// EditOrder on a spot symbol under an explicit market=spot must query the order as spot even when the
// default market type is a contract type.
func TestEditSpotOrderKeepsExplicitMarket(t *testing.T) {
	data, _ := os.ReadFile("testdata/spot_orders.json")
	var env spotEnvelope
	_ = json.Unmarshal(data, &env)
	var rsp struct {
		Open json.RawMessage `json:"open"`
	}
	_ = json.Unmarshal(env.Result, &rsp)
	replies := map[string]string{
		"/0/private/AmendOrder":  `{"error":[],"result":{"amend_id":"A1"}}`,
		"/0/private/QueryOrders": `{"error":[],"result":` + string(rsp.Open) + `}`,
	}
	for k, v := range baseReplies {
		replies[k] = v
	}
	exg, _ := newMockExchange(t, replies)
	exg.MarketType = banexg.MarketLinear
	od, err := exg.EditOrder("BTC/USD", "OQCLML-BW3P3-BUCMWZ", "buy", 1.25, 37500, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || od.Symbol != "BTC/USD" {
		t.Fatalf("%v %+v", err, od)
	}
}

func TestFutTickerChangeBase(t *testing.T) {
	m := &banexg.Market{Symbol: "BTC/USD:USD"}
	tk := parseFutTicker(m, &FutTicker{Last: 47530, Open24h: 46510, Change24h: 2.19})
	if tk.PreviousClose != 46510 || tk.Change != 1020 || tk.Percentage < 2.1930 || tk.Percentage > 2.1931 {
		t.Fatalf("%+v", tk)
	}
}
