package bitget

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func TestSignPayloadVectors(t *testing.T) {
	// vectors computed independently with python hmac/hashlib/base64
	cases := []struct{ payload, want string }{
		{signPayload("1700000000000", "GET", "/api/v2/mix/account/accounts", "productType=usdt-futures", ""),
			"7u+Er2pKrC4RvarOsrmqolyqNmDeXJNkTHaLF64nUHg="},
		{signPayload("1700000000000", "POST", "/api/v2/spot/trade/place-order", "",
			`{"orderType":"limit","price":"1","side":"buy","size":"2","symbol":"BTCUSDT"}`),
			"f/eFxACJxR0TYBz8S0tP161PCkqw/4ufgpb8hk5ABtw="},
		{"1700000000GET/user/verify", "asp8h2LSGzNFWF9BshQJj0WiZA5uDIWsAk9FCfz2Ilk="},
	}
	for _, c := range cases {
		got, err := utils.Signature(c.payload, "secret", "hmac", "sha256", "base64")
		if err != nil || got != c.want {
			t.Fatalf("sign %q: got %s err %v want %s", c.payload, got, err, c.want)
		}
	}
}

func TestSignPublicAndPrivate(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret", banexg.OptPassword: "pass"})
	if err != nil {
		t.Fatalf("new bitget: %v", err)
	}
	pub := exg.Apis[MethodMixGetTickers]
	pub.Url = exg.GetHost(pub.Host) + "/" + pub.Path
	req := exg.Sign(pub, map[string]interface{}{"productType": "usdt-futures"})
	if req.Private || req.Headers.Get("ACCESS-KEY") != "" || !strings.HasSuffix(req.Url, "mix/market/tickers?productType=usdt-futures") {
		t.Fatalf("bad public request: %+v", req)
	}

	get := exg.Apis[MethodMixGetAccounts]
	get.Url = exg.GetHost(get.Host) + "/" + get.Path
	req = exg.Sign(get, map[string]interface{}{"productType": "usdt-futures", "coin": "USDT"})
	query := "coin=USDT&productType=usdt-futures" // keys are sorted
	if !req.Private || !strings.HasSuffix(req.Url, "?"+query) {
		t.Fatalf("bad private GET url: %s", req.Url)
	}
	checkSig := func(req *banexg.HttpReq, method, path, query, body string) {
		t.Helper()
		ts := req.Headers.Get("ACCESS-TIMESTAMP")
		mac := hmac.New(sha256.New, []byte("secret"))
		payload := ts + method + path
		if query != "" {
			payload += "?" + query
		}
		mac.Write([]byte(payload + body))
		if want := base64.StdEncoding.EncodeToString(mac.Sum(nil)); req.Headers.Get("ACCESS-SIGN") != want {
			t.Fatalf("signature mismatch for %s: got %s want %s", payload, req.Headers.Get("ACCESS-SIGN"), want)
		}
		if req.Headers.Get("ACCESS-KEY") != "key" || req.Headers.Get("ACCESS-PASSPHRASE") != "pass" || len(ts) != 13 {
			t.Fatalf("bad auth headers: %v", req.Headers)
		}
	}
	checkSig(req, "GET", "/api/v2/mix/account/accounts", query, "")

	post := exg.Apis[MethodSpotPostPlaceOrder]
	post.Url = exg.GetHost(post.Host) + "/" + post.Path
	req = exg.Sign(post, map[string]interface{}{"symbol": "BTCUSDT", "side": "buy", "size": "2", "price": "1", "orderType": "limit"})
	if req.Body == "" || strings.Contains(req.Url, "?") || req.Headers.Get("Content-Type") != "application/json" {
		t.Fatalf("bad POST request: %+v", req)
	}
	checkSig(req, "POST", "/api/v2/spot/trade/place-order", "", req.Body)
}

func TestDemoTradingHeaderAndHosts(t *testing.T) {
	prod, _ := New(nil)
	demo, err := New(map[string]interface{}{banexg.OptEnv: "test"})
	if err != nil {
		t.Fatalf("new demo: %v", err)
	}
	ent := demo.Apis[MethodMixGetContracts]
	ent.Url = demo.GetHost(ent.Host) + "/" + ent.Path
	if demo.Sign(ent, nil).Headers.Get("paptrading") != "1" {
		t.Fatalf("demo request must carry paptrading: 1")
	}
	if prod.Sign(prod.Apis[MethodMixGetContracts], nil).Headers.Get("paptrading") != "" {
		t.Fatalf("production request must not carry paptrading")
	}
	if got := demo.GetHost(HostWsPrivate); got != "wss://wspap.bitget.com/v2/ws/private" {
		t.Fatalf("demo private ws host: %s", got)
	}
	if got := prod.GetHost(HostWsPublic); got != "wss://ws.bitget.com/v2/ws/public" {
		t.Fatalf("prod public ws host: %s", got)
	}
	if got := demo.productTypes("linear", []string{"USDT", "USDC"}); strings.Join(got, ",") != "susdt-futures,susdc-futures" {
		t.Fatalf("demo product types: %v", got)
	}
	if got := demo.productTypes("inverse", nil); got[0] != "scoin-futures" {
		t.Fatalf("demo inverse product type: %v", got)
	}
}

func TestPrivateCallNeedsCredentials(t *testing.T) {
	exg, _ := New(nil)
	ent := exg.Apis[MethodSpotGetAssets]
	ent.Url = exg.GetHost(ent.Host) + "/" + ent.Path
	if req := exg.Sign(ent, nil); req.Error == nil {
		t.Fatalf("expected credentials error")
	}
}

func TestHasCapabilities(t *testing.T) {
	exg, _ := New(nil)
	has := exg.Has[""]
	for _, key := range []string{banexg.ApiFetchTicker, banexg.ApiFetchOHLCV, banexg.ApiCreateOrder, banexg.ApiEditOrder,
		banexg.ApiWatchOrderBooks, banexg.ApiWatchMyTrades, banexg.ApiWatchPositions, banexg.ApiCalcMaintMargin} {
		if has[key] != banexg.HasOk {
			t.Fatalf("capability %s missing", key)
		}
	}
	var _ banexg.BanExchange = exg
	var _ banexg.MarginModeSetter = exg
}

func TestParseSpotSymbol(t *testing.T) {
	exg, _ := New(nil)
	items, _, err := decodeItems[SpotSymbol]([]interface{}{map[string]interface{}{
		"symbol": "BTCUSDT", "baseCoin": "BTC", "quoteCoin": "USDT", "minTradeAmount": "0.0001", "maxTradeAmount": "10000",
		"takerFeeRate": "0.001", "makerFeeRate": "0.0008", "pricePrecision": "2", "quantityPrecision": "6",
		"minTradeUSDT": "1", "status": "online", "openTime": "1700000000000",
	}})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	m := parseSpotSymbol(exg, &items[0])
	if m.Symbol != "BTC/USDT" || m.ID != "BTCUSDT" || !m.Spot || !m.Active || m.Type != banexg.MarketSpot {
		t.Fatalf("bad spot market: %+v", m)
	}
	if m.Precision.Price != 2 || m.Precision.ModePrice != banexg.PrecModeDecimalPlace || m.Precision.Amount != 6 {
		t.Fatalf("bad precision: %+v", m.Precision)
	}
	if m.Limits.Amount.Min != 0.0001 || m.Limits.Cost.Min != 1 || m.Taker != 0.001 || m.Maker != 0.0008 || m.FeeSide != "get" {
		t.Fatalf("bad limits/fees: %+v %+v", m.Limits.Amount, m.Limits.Cost)
	}
	if got, _ := exg.PrecAmount(m, 0.12345678); got != 0.123456 {
		t.Fatalf("spot amount precision: %v", got)
	}
}

func TestParseContracts(t *testing.T) {
	exg, _ := New(nil)
	linear, _, _ := decodeItems[Contract]([]interface{}{map[string]interface{}{
		"symbol": "BTCUSDT", "baseCoin": "BTC", "quoteCoin": "USDT", "supportMarginCoins": []interface{}{"USDT"},
		"makerFeeRate": "0.0002", "takerFeeRate": "0.0006", "minTradeNum": "0.0001", "priceEndStep": "5", "pricePlace": "2",
		"sizeMultiplier": "0.0001", "symbolType": "perpetual", "minTradeUSDT": "5", "symbolStatus": "normal",
		"minLever": "1", "maxLever": "150", "maxOrderQty": "1200", "maxMarketOrderQty": "220", "launchTime": "",
	}})
	m := parseContract(exg, &linear[0], ProdUsdtFutures)
	if m.Symbol != "BTC/USDT:USDT" || !m.Swap || !m.Linear || m.Type != banexg.MarketLinear || m.Settle != "USDT" || !m.Active {
		t.Fatalf("bad linear market: %+v", m)
	}
	if m.Precision.Price != 0.05 || m.Precision.Amount != 0.0001 || m.Precision.ModePrice != banexg.PrecModeTickSize {
		t.Fatalf("bad precision: %+v", m.Precision)
	}
	if got, _ := exg.PrecPrice(m, 100.07); got != 100.05 && got != 100.1 {
		t.Fatalf("price tick: %v", got)
	}
	if m.Limits.Leverage.Max != 150 || m.Limits.Amount.Max != 1200 || m.Limits.Cost.Min != 5 || m.Info["productType"] != ProdUsdtFutures {
		t.Fatalf("bad limits: %+v info=%v", m.Limits, m.Info)
	}

	usdc, _, _ := decodeItems[Contract]([]interface{}{map[string]interface{}{
		"symbol": "BTCPERP", "baseCoin": "BTC", "quoteCoin": "USDC", "supportMarginCoins": []interface{}{"USDC"},
		"symbolType": "perpetual", "priceEndStep": "1", "pricePlace": "1", "sizeMultiplier": "0.0001", "symbolStatus": "normal",
	}})
	if m := parseContract(exg, &usdc[0], ProdUsdcFutures); m.Symbol != "BTC/USDC:USDC" || m.ID != "BTCPERP" || !m.Linear {
		t.Fatalf("bad usdc market: %+v", m)
	}

	inverse, _, _ := decodeItems[Contract]([]interface{}{map[string]interface{}{
		"symbol": "BTCUSD", "baseCoin": "BTC", "quoteCoin": "USD", "supportMarginCoins": []interface{}{"BTC", "ETH"},
		"symbolType": "perpetual", "priceEndStep": "5", "pricePlace": "1", "sizeMultiplier": "1", "symbolStatus": "normal",
	}})
	if m := parseContract(exg, &inverse[0], ProdCoinFutures); m.Symbol != "BTC/USD:BTC" || !m.Inverse || m.Linear || m.Type != banexg.MarketInverse {
		t.Fatalf("bad inverse market: %+v", m)
	}

	delivery, _, _ := decodeItems[Contract]([]interface{}{map[string]interface{}{
		"symbol": "BTCUSDT_260327", "baseCoin": "BTC", "quoteCoin": "USDT", "supportMarginCoins": []interface{}{"USDT"},
		"symbolType": "delivery", "deliveryTime": "1774598400000", "priceEndStep": "1", "pricePlace": "1", "sizeMultiplier": "0.001",
		"symbolStatus": "normal",
	}})
	if m := parseContract(exg, &delivery[0], ProdUsdtFutures); m.Symbol != "BTC/USDT:USDT-260327" || !m.Future || m.Swap || m.Expiry != 1774598400000 {
		t.Fatalf("bad delivery market: %+v", m)
	}

	demo, _, _ := decodeItems[Contract]([]interface{}{map[string]interface{}{
		"symbol": "SBTCSUSDT", "baseCoin": "SBTC", "quoteCoin": "SUSDT", "supportMarginCoins": []interface{}{"SUSDT"},
		"symbolType": "perpetual", "priceEndStep": "1", "pricePlace": "1", "sizeMultiplier": "0.0001", "symbolStatus": "normal",
	}})
	if m := parseContract(exg, &demo[0], "susdt-futures"); m.Symbol != "SBTC/SUSDT:SUSDT" || !m.Linear || m.SettleID != "SUSDT" {
		t.Fatalf("bad demo market: %+v", m)
	}
}

func TestFetchMarketsStub(t *testing.T) {
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/spot/public/symbols"):
			_, _ = w.Write([]byte(ok(`[{"symbol":"ETHUSDT","baseCoin":"ETH","quoteCoin":"USDT","pricePrecision":"2","quantityPrecision":"4","status":"online"}]`)))
		case r.URL.Query().Get("productType") == "usdt-futures":
			_, _ = w.Write([]byte(ok(`[{"symbol":"ETHUSDT","baseCoin":"ETH","quoteCoin":"USDT","supportMarginCoins":["USDT"],"priceEndStep":"1","pricePlace":"2","sizeMultiplier":"0.01","symbolType":"perpetual","symbolStatus":"normal"}]`)))
		case r.URL.Query().Get("productType") == "usdc-futures":
			_, _ = w.Write([]byte(ok(`[{"symbol":"ETHPERP","baseCoin":"ETH","quoteCoin":"USDC","supportMarginCoins":["USDC"],"priceEndStep":"1","pricePlace":"2","sizeMultiplier":"0.01","symbolType":"perpetual","symbolStatus":"normal"}]`)))
		default: // coin-futures may be empty
			_, _ = w.Write([]byte(ok(`[]`)))
		}
	}, MethodSpotGetSymbols, MethodMixGetContracts)
	markets, err := exg.LoadMarkets(true, nil)
	if err != nil {
		t.Fatalf("load markets: %v", err)
	}
	for _, sym := range []string{"ETH/USDT", "ETH/USDT:USDT", "ETH/USDC:USDC"} {
		if markets[sym] == nil {
			t.Fatalf("missing %s in %v", sym, exg.Symbols)
		}
	}
	// spot and linear share the id: the market type picks the right one
	if m := exg.GetMarketById("ETHUSDT", banexg.MarketLinear); m == nil || m.Symbol != "ETH/USDT:USDT" {
		t.Fatalf("linear lookup by id: %+v", m)
	}
	if m := exg.GetMarketById("ETHUSDT", banexg.MarketSpot); m == nil || m.Symbol != "ETH/USDT" {
		t.Fatalf("spot lookup by id: %+v", m)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		code, msg string
		want      int
	}{
		{"40009", "sign signature error", errs.CodeAccKeyError},
		{"40006", "Invalid ACCESS_KEY", errs.CodeAccKeyError},
		{"40018", "Invalid IP", errs.CodeForbidden},
		{"40005", "Invalid ACCESS_TIMESTAMP", errs.CodeExpired},
		{"40008", "Request timestamp expired", errs.CodeExpired},
		{"40109", "The data of the order cannot be found", errs.CodeOrderNotFound},
		{"40712", "Insufficient margin", errs.CodeInsufficientMargin},
		{"40711", "Insufficient contract account balance", errs.CodeInsufficientFunds},
		{"41114", "The current trading pair is under maintenance", errs.CodeSystemBusy},
		{"1001", "The request is too frequent", errs.CodeRateLimit},
		{"43001", "The order does not exist", errs.CodeOrderNotFound},
		{"43012", "Insufficient balance", errs.CodeInsufficientFunds},
		{"40786", "Duplicate clientOid", errs.CodeDuplicateRequest},
		{"40774", "The order type for unilateral position must also be the unilateral position type", errs.CodePositionModeConflict},
		{"40309", "The symbol has been removed", errs.CodeSymbolInvalid},
		{"400172", "Parameter verification failed", errs.CodeParamInvalid},
		{"45110", "less than the minimum amount 5 USDT", errs.CodeOrderRejected},
		{"99999", "Order does not exist", errs.CodeOrderNotFound},
		{"99999", "reduce only order would increase position", errs.CodeReduceOnlyRejected},
		{"99999", "Request too frequent", errs.CodeRateLimit},
		{"99999", "something new", errs.CodeExchangeError},
	}
	for _, c := range cases {
		err := newBitgetError(c.code, c.msg)
		if err.Code != c.want || err.BizCode != 0 {
			t.Fatalf("%s %q: got code %d want %d", c.code, c.msg, err.Code, c.want)
		}
		if strings.Contains(err.Short(), c.code) {
			t.Fatalf("native code leaked: %s", err.Short())
		}
	}
	risky := &banexg.Entry{Risky: true}
	if e := mapBitgetHTTPError(risky, 502, ""); e == nil || e.Code != errs.CodeExecutionUnknown {
		t.Fatalf("5xx on risky api: %v", e)
	}
	if e := mapBitgetHTTPError(nil, 429, ""); e == nil || e.Code != errs.CodeRateLimit {
		t.Fatalf("429: %v", e)
	}
	if e := mapBitgetHTTPError(nil, 400, `{"code":"43001","msg":"The order does not exist"}`); e == nil || e.Code != errs.CodeOrderNotFound {
		t.Fatalf("400 body: %v", e)
	}
	if e := mapBitgetHTTPError(nil, 200, `{"code":"00000","msg":"success"}`); e != nil {
		t.Fatalf("success must not map to an error: %v", e)
	}
}

func TestRequestMapsApiError(t *testing.T) {
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"43012","msg":"Insufficient balance","requestTime":1,"data":null}`))
	}, MethodSpotGetAssets)
	seedMarkets(exg)
	_, err := exg.FetchBalance(nil)
	if err == nil || err.Code != errs.CodeInsufficientFunds {
		t.Fatalf("expected insufficient funds, got %v", err)
	}
	exg2 := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":"40009","msg":"sign signature error","requestTime":1,"data":null}`))
	}, MethodSpotGetAssets)
	seedMarkets(exg2)
	if _, err := exg2.FetchBalance(nil); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("expected key error on 200 body, got %v", err)
	}
}
