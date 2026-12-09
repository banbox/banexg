package coinbase

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

type recorded = banexgtest.Req

var readFile = banexgtest.Fixture

func ecKeyPEM(t *testing.T) (string, *ecdsa.PublicKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalECPrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})), &key.PublicKey
}

// stubServer serves products and records every request; extra maps "METHOD path" to {status, body}.
func stubServer(t *testing.T, extra banexgtest.Routes) (*Coinbase, *[]recorded, *ecdsa.PublicKey) {
	t.Helper()
	base := banexgtest.Routes{"GET /market/products": banexgtest.OK(readFile(t, "products.json"))}
	srv := banexgtest.NewStub(t, banexgtest.Table("/api/v3/brokerage", banexgtest.Reply{404, `{"error":"NOT_FOUND","message":"no stub"}`}, extra, base))
	secret, pub := ecKeyPEM(t)
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "organizations/o/apiKeys/k", banexg.OptApiSecret: secret})
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostRest] = srv.URL + "/api/v3/brokerage"
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, srv.Log(), pub
}

// firstProduct returns the first product of products.json as a single product response.
func firstProduct(t *testing.T) string {
	t.Helper()
	var res struct {
		Products []json.RawMessage `json:"products"`
	}
	if err := json.Unmarshal([]byte(readFile(t, "products.json")), &res); err != nil {
		t.Fatal(err)
	}
	return string(res.Products[0])
}

func lastReq(reqs *[]recorded, method string) recorded {
	var res recorded
	for _, r := range *reqs {
		if r.Method == method {
			res = r
		}
	}
	return res
}

// verifyJWT checks the signature and returns header and claims.
func verifyJWT(t *testing.T, token string, verify func(input string, sig []byte) bool) (map[string]interface{}, map[string]interface{}) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt parts: %d", len(parts))
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !verify(parts[0]+"."+parts[1], sig) {
		t.Fatalf("bad signature: %v", err)
	}
	var h, c map[string]interface{}
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	cb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if json.Unmarshal(hb, &h) != nil || json.Unmarshal(cb, &c) != nil {
		t.Fatal("jwt json")
	}
	return h, c
}

func TestJWTES256(t *testing.T) {
	secret, pub := ecKeyPEM(t)
	now := time.Unix(1700000000, 0)
	uri := "GET api.coinbase.com/api/v3/brokerage/accounts"
	for _, sec := range []string{secret, strings.ReplaceAll(secret, "\n", `\n`)} { // key JSON files carry literal \n
		token, err := buildJWT("organizations/o/apiKeys/k", sec, uri, now)
		if err != nil {
			t.Fatal(err)
		}
		h, c := verifyJWT(t, token, func(input string, sig []byte) bool {
			hash := sha256.Sum256([]byte(input))
			return len(sig) == 64 && ecdsa.Verify(pub, hash[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
		})
		if h["alg"] != "ES256" || h["typ"] != "JWT" || h["kid"] != "organizations/o/apiKeys/k" || len(h["nonce"].(string)) != 32 {
			t.Fatalf("header: %v", h)
		}
		if c["sub"] != "organizations/o/apiKeys/k" || c["iss"] != "cdp" || c["uri"] != uri ||
			c["nbf"].(float64) != 1700000000 || c["exp"].(float64) != 1700000120 {
			t.Fatalf("claims: %v", c)
		}
	}
	token, _ := buildJWT("k", secret, "", now)
	if _, c := verifyJWT(t, token, func(string, []byte) bool { return true }); c["uri"] != nil {
		t.Fatalf("ws jwt must not carry uri: %v", c)
	}
}

func TestJWTEd25519(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	for _, sec := range []string{pemKey, base64.StdEncoding.EncodeToString(priv), base64.StdEncoding.EncodeToString(priv.Seed())} {
		token, err := buildJWT("k", sec, "GET x", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		h, _ := verifyJWT(t, token, func(input string, sig []byte) bool { return ed25519.Verify(pub, []byte(input), sig) })
		if h["alg"] != "EdDSA" {
			t.Fatalf("alg: %v", h["alg"])
		}
	}
	if _, err := buildJWT("k", "not a key", "", time.Now()); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("invalid key: %v", err)
	}
}

func TestMarketParsing(t *testing.T) {
	exg, _, _ := stubServer(t, nil)
	m, err := exg.GetMarket("BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "BTC-USD" || !m.Spot || !m.Active || m.Precision.Price != 0.01 || m.Precision.Amount != 1e-8 ||
		m.Limits.Amount.Min != 1e-8 || m.Limits.Cost.Min != 1 || m.Quote != "USD" {
		t.Fatalf("market: %+v %+v", m, m.Precision)
	}
	if got := exg.MarketByID("ETH-USDC", banexg.MarketSpot); got == nil || got.Symbol != "ETH/USDC" {
		t.Fatalf("by id: %+v", got)
	}
}

func TestPrivateRequestSigned(t *testing.T) {
	exg, reqs, pub := stubServer(t, banexgtest.Routes{"GET /accounts": {200, readFile(t, "accounts.json")}})
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if bal.Assets["ETH"].Free != 1 || bal.Assets["USD"].Free != 100 || bal.Assets["USDC"].Used != 0 {
		t.Fatalf("balances: %+v", bal.Assets)
	}
	r := lastReq(reqs, "GET")
	if r.Query != "limit=250" {
		t.Fatalf("query: %s", r.Query)
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	host := strings.TrimPrefix(exg.Hosts.Prod[HostRest], "http://")
	_, c := verifyJWT(t, token, func(input string, sig []byte) bool {
		hash := sha256.Sum256([]byte(input))
		return ecdsa.Verify(pub, hash[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
	})
	if c["uri"] != "GET "+host+"/accounts" { // host+path only, no scheme and no query
		t.Fatalf("uri claim: %v want %s", c["uri"], host)
	}
}

func createOrder(t *testing.T, odType, side string, amount, price float64, params map[string]interface{}) (map[string]interface{}, *banexg.Order) {
	t.Helper()
	exg, reqs, _ := stubServer(t, banexgtest.Routes{
		"POST /orders": {200, `{"success":true,"success_response":{"order_id":"abc-1","product_id":"BTC-USD","side":"BUY","client_order_id":"cid1"},"order_configuration":{}}`},
	})
	od, err := exg.CreateOrder("BTC/USD", odType, side, amount, price, params)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	if err := json.Unmarshal([]byte(lastReq(reqs, "POST").Body), &body); err != nil {
		t.Fatal(err)
	}
	return body, od
}

func cfgOf(t *testing.T, body map[string]interface{}, key string) map[string]interface{} {
	t.Helper()
	cfg, ok := body["order_configuration"].(map[string]interface{})[key].(map[string]interface{})
	if !ok {
		t.Fatalf("no %s in %v", key, body)
	}
	return cfg
}

func TestCreateLimitOrder(t *testing.T) {
	body, od := createOrder(t, banexg.OdTypeLimit, banexg.OdSideBuy, 0.0123456789, 50000.126, map[string]interface{}{banexg.ParamClientOrderId: "cid1"})
	cfg := cfgOf(t, body, cfgLimitGtc)
	if cfg["base_size"] != "0.01234567" || cfg["limit_price"] != "50000.13" || cfg["post_only"] != false {
		t.Fatalf("cfg: %v", cfg)
	}
	if body["product_id"] != "BTC-USD" || body["side"] != "BUY" || body["client_order_id"] != "cid1" {
		t.Fatalf("body: %v", body)
	}
	if od.ID != "abc-1" || od.Status != banexg.OdStatusOpen || od.Symbol != "BTC/USD" || od.Side != "buy" || od.ClientOrderID != "cid1" {
		t.Fatalf("order: %+v", od)
	}
}

func TestCreateOrderVariants(t *testing.T) {
	body, _ := createOrder(t, banexg.OdTypeLimit, banexg.OdSideSell, 1, 50000, map[string]interface{}{banexg.ParamPostOnly: true})
	if cfgOf(t, body, cfgLimitGtc)["post_only"] != true {
		t.Fatalf("post only: %v", body)
	}
	if id, _ := body["client_order_id"].(string); len(id) != 36 {
		t.Fatalf("generated client id: %v", body["client_order_id"])
	}
	body, _ = createOrder(t, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 50000, map[string]interface{}{banexg.ParamTimeInForce: "IOC"})
	cfgOf(t, body, cfgLimitIoc)
	body, _ = createOrder(t, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 50000, map[string]interface{}{banexg.ParamTimeInForce: "FOK"})
	cfgOf(t, body, cfgLimitFok)
	body, _ = createOrder(t, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 50000, map[string]interface{}{banexg.ParamTimeInForce: "GTD", banexg.ParamGoodTillDate: int64(1893456000000)})
	if cfgOf(t, body, cfgLimitGtd)["end_time"] != "2030-01-01T00:00:00Z" {
		t.Fatalf("gtd: %v", body)
	}
	body, od := createOrder(t, banexg.OdTypeMarket, banexg.OdSideBuy, 0.5, 0, nil)
	if cfgOf(t, body, cfgMarketIoc)["base_size"] != "0.5" || od.Price != 0 {
		t.Fatalf("market base: %v", body)
	}
	body, _ = createOrder(t, banexg.OdTypeMarket, banexg.OdSideBuy, 0, 0, map[string]interface{}{banexg.ParamCost: 25.5})
	if cfgOf(t, body, cfgMarketIoc)["quote_size"] != "25.5" {
		t.Fatalf("market quote: %v", body)
	}
	body, _ = createOrder(t, banexg.OdTypeLimit, banexg.OdSideSell, 1, 49000, map[string]interface{}{banexg.ParamStopLossPrice: 49500.0})
	cfg := cfgOf(t, body, cfgStopLimit)
	if cfg["stop_price"] != "49500" || cfg["limit_price"] != "49000" || cfg["stop_direction"] != stopDirDown {
		t.Fatalf("stop limit: %v", cfg)
	}
	body, _ = createOrder(t, banexg.OdTypeLimit, banexg.OdSideSell, 1, 51000, map[string]interface{}{banexg.ParamTakeProfitPrice: 51000.0})
	if cfgOf(t, body, cfgStopLimit)["stop_direction"] != stopDirUp {
		t.Fatalf("take profit direction: %v", body)
	}
}

func TestCreateOrderFailure(t *testing.T) {
	exg, _, _ := stubServer(t, banexgtest.Routes{
		"POST /orders": {200, `{"success":false,"error_response":{"error":"INSUFFICIENT_FUND","message":"Insufficient balance in source account","error_details":"","new_order_failure_reason":"INSUFFICIENT_FUND"}}`},
	})
	_, err := exg.CreateOrder("BTC/USD", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 50000, nil)
	if err == nil || err.Code != errs.CodeInsufficientFunds {
		t.Fatalf("want insufficient funds, got %v", err)
	}
}

func TestOrderParsing(t *testing.T) {
	exg, _, _ := stubServer(t, banexgtest.Routes{"GET /orders/historical/batch": {200, readFile(t, "orders.json")}})
	orders, err := exg.FetchOrders("BTC/USD", 0, 0, nil)
	if err != nil || len(orders) != 3 {
		t.Fatalf("orders: %v %d", err, len(orders))
	}
	open, cancelled, part := orders[0], orders[1], orders[2] // ascending creation time
	if cancelled.Status != banexg.OdStatusCanceled || open.Status != banexg.OdStatusOpen || part.Status != banexg.OdStatusPartFilled {
		t.Fatalf("status: %s %s %s", cancelled.Status, open.Status, part.Status)
	}
	if open.Side != banexg.OdSideSell || open.Type != banexg.OdTypeLimit || open.Amount != 1 || open.Price != 70000.44 ||
		open.TimeInForce != banexg.TimeInForceGTC || open.Symbol != "BTC/USD" || open.Timestamp == 0 || open.Remaining != 1 {
		t.Fatalf("open order: %+v", open)
	}
	if part.Filled != 0.01 || part.Remaining != part.Amount-0.01 {
		t.Fatalf("partial: %+v", part)
	}
}

func TestOrderStatusMapping(t *testing.T) {
	cases := []struct {
		in     string
		filled float64
		want   string
	}{
		{"OPEN", 0, banexg.OdStatusOpen}, {"PENDING", 0, banexg.OdStatusOpen}, {"QUEUED", 0, banexg.OdStatusOpen},
		{"OPEN", 1, banexg.OdStatusPartFilled}, {"FILLED", 1, banexg.OdStatusFilled}, {"CANCELLED", 0, banexg.OdStatusCanceled},
		{"CANCEL_QUEUED", 0, banexg.OdStatusCanceling}, {"EXPIRED", 0, banexg.OdStatusExpired}, {"FAILED", 0, banexg.OdStatusRejected},
	}
	for _, c := range cases {
		if got := orderStatus(c.in, c.filled); got != c.want {
			t.Errorf("%s/%v: got %s want %s", c.in, c.filled, got, c.want)
		}
	}
}

func TestOpenOrdersQuery(t *testing.T) {
	exg, reqs, _ := stubServer(t, banexgtest.Routes{"GET /orders/historical/batch": {200, `{"orders":[],"has_next":false}`}})
	if _, err := exg.FetchOpenOrders("BTC/USD", 1700000000000, 10, nil); err != nil {
		t.Fatal(err)
	}
	q := lastReq(reqs, "GET").Query
	for _, want := range []string{"order_status=OPEN", "product_ids=BTC-USD", "limit=10", "start_date=2023-11-14T22%3A13%3A20Z"} {
		if !strings.Contains(q, want) {
			t.Fatalf("query %q lacks %s", q, want)
		}
	}
}

func TestCancelAndEdit(t *testing.T) {
	exg, reqs, _ := stubServer(t, banexgtest.Routes{
		"POST /orders/batch_cancel": {200, `{"results":[{"success":true,"failure_reason":"UNKNOWN_CANCEL_FAILURE_REASON","order_id":"o1"}]}`},
		"POST /orders/edit":         {200, `{"success":true}`},
		"GET /orders/historical/o1": {200, `{"order":{"order_id":"o1","product_id":"BTC-USD","side":"SELL","status":"OPEN","order_type":"LIMIT","order_configuration":{"limit_limit_gtc":{"base_size":"2","limit_price":"71000"}}}}`},
	})
	od, err := exg.CancelOrder("o1", "BTC/USD", nil)
	if err != nil || od.Status != banexg.OdStatusCanceling || od.ID != "o1" {
		t.Fatalf("cancel: %v %+v", err, od)
	}
	if body := lastReq(reqs, "POST").Body; body != `{"order_ids":["o1"]}` {
		t.Fatalf("cancel body: %s", body)
	}
	od, err = exg.EditOrder("BTC/USD", "o1", "sell", 2, 71000, nil)
	if err != nil || od.Price != 71000 || od.Amount != 2 {
		t.Fatalf("edit: %v %+v", err, od)
	}
	var body map[string]interface{}
	for _, r := range *reqs {
		if r.Path == "/api/v3/brokerage/orders/edit" {
			_ = json.Unmarshal([]byte(r.Body), &body)
		}
	}
	if body["order_id"] != "o1" || body["size"] != "2" || body["price"] != "71000" {
		t.Fatalf("edit body: %v", body)
	}
}

func TestCancelFailureMapping(t *testing.T) {
	exg, _, _ := stubServer(t, banexgtest.Routes{
		"POST /orders/batch_cancel": {200, `{"results":[{"success":false,"failure_reason":"UNKNOWN_CANCEL_ORDER","order_id":"o1"}]}`},
	})
	if _, err := exg.CancelOrder("o1", "BTC/USD", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("cancel failure: %v", err)
	}
}

func TestErrorMapping(t *testing.T) {
	exg, _, _ := stubServer(t, banexgtest.Routes{
		"GET /accounts":                {401, `Unauthorized`},
		"GET /orders/historical/gone":  {404, `{"error":"NOT_FOUND","error_details":"order not found","message":"order not found"}`},
		"GET /orders/historical/limit": {429, `{"error":"RATE_LIMIT_EXCEEDED"}`},
		"POST /orders/edit":            {200, `{"success":false,"errors":[{"edit_failure_reason":"ONLY_OPEN_ORDERS_CAN_BE_EDITED"}]}`},
	})
	if _, err := exg.FetchBalance(nil); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("401: %v", err)
	}
	if _, err := exg.FetchOrder("BTC/USD", "gone", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("404: %v", err)
	}
	if _, err := exg.EditOrder("BTC/USD", "x", "buy", 1, 1, nil); err == nil || err.Code != errs.CodeOrderNotCancelable {
		t.Fatalf("edit: %v", err)
	}
}

func TestFillParsing(t *testing.T) {
	exg, _, _ := stubServer(t, banexgtest.Routes{"GET /orders/historical/fills": {200, readFile(t, "fills.json")}})
	trades, err := exg.FetchMyTrades("BTC/USD", 0, 0, nil)
	if err != nil || len(trades) != 2 {
		t.Fatalf("fills: %v %d", err, len(trades))
	}
	tr := trades[0]
	if tr.Symbol != "BTC/USD" || tr.Price != 60000.44 || tr.Amount != 1 || tr.Maker || tr.Fee == nil || tr.Fee.Cost != 480.00352 || tr.Fee.Currency != "USD" ||
		tr.Order == "" || tr.Timestamp == 0 || trades[0].Timestamp > trades[1].Timestamp {
		t.Fatalf("fill: %+v", tr)
	}
}

func TestPublicParsing(t *testing.T) {
	exg, reqs, _ := stubServer(t, banexgtest.Routes{
		"GET /market/product_book":             {200, readFile(t, "book.json")},
		"GET /market/products/BTC-USD/candles": {200, readFile(t, "candles.json")},
		"GET /market/products/BTC-USD/ticker":  {200, readFile(t, "ticker.json")},
		"GET /market/products/BTC-USD":         {200, firstProduct(t)},
	})
	ob, err := exg.FetchOrderBook("BTC/USD", 3, nil)
	if err != nil || ob.Asks.Depth < 3 || ob.Bids.Price[0] >= ob.Asks.Price[0] || ob.Bids.Price[0] <= ob.Bids.Price[1] {
		t.Fatalf("book: %v %+v", err, ob)
	}
	ks, err := exg.FetchOHLCV("BTC/USD", "1m", 1796700000000, 5, nil)
	if err != nil || len(ks) < 5 || ks[0].Time >= ks[1].Time || ks[0].Open <= 0 {
		t.Fatalf("klines: %v %v", err, ks)
	}
	q := lastReq(reqs, "GET").Query
	if !strings.Contains(q, "granularity=ONE_MINUTE") || !strings.Contains(q, "start=1796700000") {
		t.Fatalf("candle query: %s", q)
	}
	tk, err := exg.FetchTicker("BTC/USD", nil)
	if err != nil || tk.Last != 47007.15 || tk.Bid <= 0 || tk.Ask < tk.Bid || tk.Symbol != "BTC/USD" || tk.PreviousClose != tk.Open || math.Abs(tk.Last-tk.PreviousClose-tk.Change) > 1e-9 {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
}

func TestWsBookSnapshotAndUpdate(t *testing.T) {
	exg, _, _ := stubServer(t, nil)
	client := &banexg.WsClient{}
	snap := `{"type":"snapshot","product_id":"BTC-USD","updates":[
		{"side":"bid","event_time":"2026-12-08T03:51:30.989965Z","price_level":"100","new_quantity":"1"},
		{"side":"bid","event_time":"2026-12-08T03:51:30.989965Z","price_level":"99","new_quantity":"2"},
		{"side":"offer","event_time":"2026-12-08T03:51:30.989965Z","price_level":"101","new_quantity":"3"},
		{"side":"offer","event_time":"2026-12-08T03:51:30.989965Z","price_level":"102","new_quantity":"4"}]}`
	upd := `{"type":"update","product_id":"BTC-USD","updates":[
		{"side":"bid","event_time":"2026-12-08T03:51:31.054905Z","price_level":"100","new_quantity":"0"},
		{"side":"bid","event_time":"2026-12-08T03:51:31.054905Z","price_level":"99.5","new_quantity":"5"},
		{"side":"offer","event_time":"2026-12-08T03:51:31.054905Z","price_level":"101","new_quantity":"3.5"}]}`
	if err := exg.handleWsBook(client, json.RawMessage(upd)); err != nil || len(exg.OrderBooks) != 0 {
		t.Fatalf("update before snapshot must be ignored: %v", err)
	}
	if err := exg.handleWsBook(client, json.RawMessage(snap)); err != nil {
		t.Fatal(err)
	}
	book := exg.OrderBooks["BTC/USD"]
	if book == nil || book.Bids.Price[0] != 100 || book.Asks.Price[0] != 101 || len(book.Asks.Price) != 2 {
		t.Fatalf("snapshot: %+v", book)
	}
	if err := exg.handleWsBook(client, json.RawMessage(upd)); err != nil {
		t.Fatal(err)
	}
	if book.Bids.Price[0] != 99.5 || book.Bids.Size[0] != 5 || len(book.Bids.Price) != 2 || book.Asks.Size[0] != 3.5 {
		t.Fatalf("after update: bids=%v/%v asks=%v/%v", book.Bids.Price, book.Bids.Size, book.Asks.Price, book.Asks.Size)
	}
}

func TestWsUserOrderToMyTrades(t *testing.T) {
	exg, _, _ := stubServer(t, nil)
	mk := func(cum, leaves, avg, value, status string) *banexg.Order {
		var wo wsOrder
		raw := `{"order_id":"o1","client_order_id":"c1","product_id":"BTC-USD","order_side":"BUY","order_type":"LIMIT","status":"` + status +
			`","cumulative_quantity":"` + cum + `","leaves_quantity":"` + leaves + `","avg_price":"` + avg + `","filled_value":"` + value +
			`","limit_price":"100","post_only":"false","total_fees":"0.1","creation_time":"2026-12-08T03:51:30.989965Z"}`
		if err := json.Unmarshal([]byte(raw), &wo); err != nil {
			t.Fatal(err)
		}
		return parseWsOrder(exg, &wo)
	}
	o := mk("0", "2", "0", "0", "OPEN")
	if o.Amount != 2 || o.Status != banexg.OdStatusOpen || o.Symbol != "BTC/USD" || o.Side != "buy" {
		t.Fatalf("order: %+v", o)
	}
	if exg.fills.MyTrade(exg, o, true) != nil {
		t.Fatal("snapshot order must only seed")
	}
	tr := exg.fills.MyTrade(exg, mk("0.5", "1.5", "100", "50", "OPEN"), false)
	if tr == nil || tr.Amount != 0.5 || tr.Price != 100 || tr.Order != "o1" || tr.Filled != 0.5 {
		t.Fatalf("first fill: %+v", tr)
	}
	if exg.fills.MyTrade(exg, mk("0.5", "1.5", "100", "50", "OPEN"), false) != nil {
		t.Fatal("duplicate push must not yield a trade")
	}
	tr = exg.fills.MyTrade(exg, mk("2", "0", "101", "202", "FILLED"), false)
	if tr == nil || tr.Amount != 1.5 || tr.State != banexg.OdStatusFilled || tr.Price != (202-50)/1.5 {
		t.Fatalf("final fill: %+v", tr)
	}
}

func TestWsRequests(t *testing.T) {
	exg, _, _ := stubServer(t, nil)
	client := &banexg.WsClient{}
	reqs, err := exg.wsRequests(client, wsSubscribe, []string{banexg.WsKey(WsChanLevel2, "BTC-USD"), banexg.WsKey(WsChanLevel2, "ETH-USD"), banexg.WsKey(WsChanHeartbeats)})
	if err != nil || len(reqs) != 2 {
		t.Fatalf("requests: %v %v", err, reqs)
	}
	r0, r1 := reqs[0].(map[string]interface{}), reqs[1].(map[string]interface{})
	ids := r0["product_ids"].([]string)
	if r0["channel"] != "level2" || r0["type"] != "subscribe" || len(ids) != 2 || r1["channel"] != "heartbeats" || r1["product_ids"] != nil {
		t.Fatalf("requests: %v", reqs)
	}
	if r0["jwt"] != nil {
		t.Fatal("public channels need no jwt")
	}
}

func TestStopLimitTimeInForce(t *testing.T) {
	sl := map[string]interface{}{banexg.ParamStopLossPrice: 49500.0}
	with := func(tif string) map[string]interface{} {
		p := map[string]interface{}{banexg.ParamTimeInForce: tif}
		for k, v := range sl {
			p[k] = v
		}
		return p
	}
	gtd := with("GTD")
	gtd[banexg.ParamGoodTillDate] = int64(1893456000000)
	body, _ := createOrder(t, banexg.OdTypeLimit, banexg.OdSideSell, 1, 49000, gtd)
	cfg := cfgOf(t, body, cfgStopLimGtd)
	if cfg["end_time"] != "2030-01-01T00:00:00Z" || cfg["stop_direction"] != stopDirDown {
		t.Fatalf("stop gtd: %v", cfg)
	}
	exg, _, _ := stubServer(t, banexgtest.Routes{})
	for _, tif := range []string{"IOC", "FOK", "GTD"} { // GTD without end_time
		if _, err := exg.CreateOrder("BTC/USD", banexg.OdTypeLimit, banexg.OdSideSell, 1, 49000, with(tif)); err == nil {
			t.Fatalf("stop-limit %s must be refused, not silently placed as GTC", tif)
		}
	}
	if _, err := exg.CreateOrder("BTC/USD", banexg.OdTypeLimit, banexg.OdSideSell, 1, 49000,
		map[string]interface{}{banexg.ParamStopLossPrice: 49500.0, banexg.ParamPostOnly: true}); err == nil {
		t.Fatal("postOnly stop-limit must be refused")
	}
}

func TestOrderNotFoundByMessage(t *testing.T) {
	exg, _, _ := stubServer(t, banexgtest.Routes{
		"GET /orders/historical/gone": {400, `{"error":"unknown","error_details":"order with this orderID was not found","message":"order with this orderID was not found"}`},
	})
	if _, err := exg.FetchOrder("BTC/USD", "gone", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("want order not found: %v", err)
	}
}

func TestSeqTrackerGap(t *testing.T) {
	var tr seqTracker
	c := &banexg.WsClient{}
	steps := []struct {
		seq int64
		gap bool
	}{{0, false}, {1, false}, {2, false}, {4, true}, {5, false}, {0, false}, {1, false}} // 0 = new connection
	for i, s := range steps {
		if got := tr.gap(c, s.seq); got != s.gap {
			t.Fatalf("step %d seq %d: gap=%v want %v", i, s.seq, got, s.gap)
		}
	}
}

func TestClipOrders(t *testing.T) {
	mk := func() []*banexg.Order { // newest first, as listed by the API
		return []*banexg.Order{{ID: "e", Timestamp: 5}, {ID: "d", Timestamp: 4}, {ID: "c", Timestamp: 3}, {ID: "b", Timestamp: 2}, {ID: "a", Timestamp: 1}}
	}
	ids := func(o []*banexg.Order) (s string) {
		for _, x := range o {
			s += x.ID
		}
		return
	}
	if got := ids(clipOrders(mk(), 1, 2)); got != "ab" {
		t.Fatalf("since keeps the earliest: %s", got)
	}
	if got := ids(clipOrders(mk(), 0, 2)); got != "de" {
		t.Fatalf("no since keeps the latest: %s", got)
	}
	if got := ids(clipOrders(mk(), 0, 0)); got != "abcde" {
		t.Fatalf("no limit: %s", got)
	}
}
