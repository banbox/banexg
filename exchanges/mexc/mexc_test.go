package mexc

import (
	"encoding/json"
	"math"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var readTestdata = banexgtest.Fixture

type recorded = banexgtest.Req

// stubServer serves market data from testdata and records every request; extra maps "METHOD path" to a
// response ({status, body}). Unknown paths get 404.
func stubServer(t *testing.T, extra banexgtest.Routes) (*MEXC, *[]recorded) {
	t.Helper()
	base := banexgtest.Routes{"GET /api/v3/exchangeInfo": banexgtest.OK(readTestdata(t, "spot_exchangeinfo.json")),
		"GET /api/v1/contract/detail": banexgtest.OK(readTestdata(t, "fut_detail.json"))}
	srv := banexgtest.NewStub(t, banexgtest.Table("", banexgtest.Reply{404, `{"code":700008,"msg":"no stub"}`}, base, extra))
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "mx0key", banexg.OptApiSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostRest] = srv.URL
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, srv.Log()
}

func lastReq(t *testing.T, reqs *[]recorded, method string) recorded {
	t.Helper()
	for i := len(*reqs) - 1; i >= 0; i-- {
		if (*reqs)[i].Method == method {
			return (*reqs)[i]
		}
	}
	t.Fatalf("no %s request recorded", method)
	return recorded{}
}

// Official example of spot-v3/introduction ("POST /api/v3/order", all parameters in the query string).
func TestSpotSignVector(t *testing.T) {
	got, err := hmacHex("45d0b3c26f2644f19bfb98b07741b2f5",
		"symbol=BTCUSDT&side=BUY&type=LIMIT&quantity=1&price=11&recvWindow=5000&timestamp=1644489390087")
	if err != nil || got != "fd3e4e8543c5188531eb7279d68ae7d26a573d0fc5ab0d18eb692451654d837a" {
		t.Fatalf("spot sign: %v %s", err, got)
	}
}

// Futures: HMAC-SHA256(secret, accessKey + requestTime + body|query), vectors computed with python hmac.
func TestFuturesSignVector(t *testing.T) {
	got, err := hmacHex("secret", "mx0key"+"1700000000000"+`{"price":1,"symbol":"BTC_USDT"}`)
	if err != nil || got != "aa43ea956e1ca08203fa21c8a7bd5db024290448d8720c7863ab8d6273df3edb" {
		t.Fatalf("fut post sign: %v %s", err, got)
	}
	got, err = hmacHex("secret", "mx0key"+"1700000000000"+utils.UrlEncodeMap(map[string]interface{}{"symbol": "BTC_USDT", "states": "3,4"}, true))
	if err != nil || got != "28f061bad21af3dbd366128ebff9c21c791b5d6d2dc69cad202f66e44c8492a4" {
		t.Fatalf("fut get sign: %v %s", err, got)
	}
}

func TestMarketParsing(t *testing.T) {
	exg, _ := stubServer(t, nil)
	spot, err := exg.GetMarket("BTC/USDT")
	if err != nil {
		t.Fatal(err)
	}
	lin, err := exg.GetMarket("BTC/USDT:USDT")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := exg.GetMarket("BTC/USD:BTC")
	if err != nil {
		t.Fatal(err)
	}
	if !spot.Spot || spot.ID != "BTCUSDT" || spot.Precision.Price != 2 || spot.Precision.Amount != 6 ||
		spot.Limits.Amount.Min != 0.000001 || spot.Limits.Cost.Min != 1 || !spot.Active || spot.Taker != 0.0005 {
		t.Fatalf("spot: %+v %+v", spot, spot.Precision)
	}
	if !lin.Linear || lin.ID != "BTC_USDT" || lin.ContractSize != 0.0001 || lin.Precision.Amount != 0.0001 ||
		lin.Precision.Price != 0.1 || lin.Limits.Amount.Min != 0.0001 || lin.Limits.Leverage.Max != 500 || lin.Settle != "USDT" {
		t.Fatalf("linear: %+v %+v %+v", lin, lin.Precision, lin.Limits.Amount)
	}
	if !inv.Inverse || inv.ID != "BTC_USD" || inv.ContractSize != 100 || inv.Precision.Amount != 1 || inv.Settle != "BTC" {
		t.Fatalf("inverse: %+v", inv)
	}
}

func TestTickerParsing(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /api/v3/ticker/24hr":     {200, readTestdata(t, "spot_ticker.json")},
		"GET /api/v1/contract/ticker": {200, readTestdata(t, "fut_ticker.json")},
	})
	s, err := exg.FetchTicker("BTC/USDT", nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Last != 47143.63 || s.Percentage != -0.02 || s.BaseVolume != 7217.35605081 || s.Bid != 47143.03 || s.PreviousClose != 47157.13 || s.Open != s.PreviousClose || s.Symbol != "BTC/USDT" {
		t.Fatalf("spot ticker %+v", s)
	}
	f, err := exg.FetchTicker("BTC/USDT:USDT", nil)
	if err != nil {
		t.Fatal(err)
	}
	// volume24 is in contracts of 0.0001 BTC
	if f.Last != 47114.7 || f.Percentage != -1 || f.MarkPrice != 47110.3 || f.PreviousClose != f.Open || math.Abs(f.Last-f.PreviousClose-f.Change) > 1e-9 || f.IndexPrice != 47131.5 || f.BaseVolume < 95370.2 || f.BaseVolume > 95370.3 {
		t.Fatalf("fut ticker %+v", f)
	}
}

func TestSpotMarketBuyUsesQuoteQty(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /api/v3/order": {200, `{"symbol":"BTCUSDT","orderId":"06a480e69e604477bfb48dddd5f0b750","orderListId":-1,"price":"0","origQty":"0","type":"MARKET","side":"BUY","stpMode":"","transactTime":1666676533741}`},
	})
	od, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeMarket, banexg.OdSideBuy, 0.001, 47000, map[string]interface{}{banexg.ParamClientOrderId: "cid1"})
	if err != nil {
		t.Fatal(err)
	}
	r := lastReq(t, reqs, "POST")
	q, _ := url.ParseQuery(r.Query)
	if q.Get("quoteOrderQty") != "47" || q.Get("quantity") != "" || q.Get("type") != "MARKET" || q.Get("side") != "BUY" ||
		q.Get("symbol") != "BTCUSDT" || q.Get("newClientOrderId") != "cid1" || q.Get("price") != "" || r.Body != "" {
		t.Fatalf("query %s body %q", r.Query, r.Body)
	}
	if r.Header.Get("X-MEXC-APIKEY") != "mx0key" {
		t.Fatalf("header %v", r.Header)
	}
	// the signature is HMAC-SHA256 over the query without the signature parameter
	sig := q.Get("signature")
	signed := strings.TrimSuffix(r.Query, "&signature="+sig)
	if want, _ := hmacHex("secret", signed); want != sig || q.Get("timestamp") == "" {
		t.Fatalf("signature mismatch: %s vs %s (%s)", sig, want, r.Query)
	}
	if od.ID != "06a480e69e604477bfb48dddd5f0b750" || od.Status != banexg.OdStatusOpen || od.Type != banexg.OdTypeMarket || od.Timestamp != 1666676533741 {
		t.Fatalf("order %+v", od)
	}
}

func TestSpotLimitOrderTypes(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /api/v3/order": {200, `{"symbol":"BTCUSDT","orderId":"1","price":"47000","origQty":"0.002","type":"LIMIT","side":"SELL","transactTime":1}`},
	})
	cases := []struct {
		odType string
		params map[string]interface{}
		want   string
	}{
		{banexg.OdTypeLimit, nil, SpotTypeLimit},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamPostOnly: true}, SpotTypeLimitMaker},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamPostOnly: true}, SpotTypeLimitMaker},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamTimeInForce: "IOC"}, SpotTypeIOC},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamTimeInForce: "FOK"}, SpotTypeFOK},
	}
	for _, c := range cases {
		if _, err := exg.CreateOrder("BTC/USDT", c.odType, banexg.OdSideSell, 0.0020009, 47000.123, c.params); err != nil {
			t.Fatal(err)
		}
		q, _ := url.ParseQuery(lastReq(t, reqs, "POST").Query)
		// quantity truncated to 6 decimals, price rounded to 2
		if q.Get("type") != c.want || q.Get("quantity") != "0.002" || q.Get("price") != "47000.12" || q.Get("side") != "SELL" {
			t.Fatalf("%v -> %s", c, q.Encode())
		}
	}
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 1, map[string]interface{}{banexg.ParamStopLossPrice: 1.0}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("stop orders must be unsupported: %v", err)
	}
}

func TestSpotOrderParsing(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /api/v3/order": {200, readTestdata(t, "spot_order_query.json")},
	})
	od, err := exg.FetchOrder("BTC/USDT", "C02__505979017439002624115", nil)
	if err != nil {
		t.Fatal(err)
	}
	if od.Status != banexg.OdStatusPartFilled || od.Type != banexg.OdTypeLimit || !od.PostOnly || od.Side != "buy" ||
		od.Amount != 0.002 || od.Filled != 0.001 || od.Remaining != 0.001 || od.Average != 47001 || od.ClientOrderID != "myOrder1" ||
		od.Cost != 47.001 || od.Timestamp != 1499827319559 || od.Symbol != "BTC/USDT" {
		t.Fatalf("%+v", od)
	}
}

func TestSpotStatusMapping(t *testing.T) {
	exg, _ := stubServer(t, nil)
	for status, want := range map[string]string{"NEW": banexg.OdStatusOpen, "FILLED": banexg.OdStatusFilled,
		"CANCELED": banexg.OdStatusCanceled, "PARTIALLY_CANCELED": banexg.OdStatusCanceled, "PARTIALLY_FILLED": banexg.OdStatusPartFilled} {
		got := parseSpotOrder(exg, &SpotOrder{Symbol: "BTCUSDT", Status: status, OrigQty: 1}, nil)
		if got.Status != want {
			t.Fatalf("%s -> %s want %s", status, got.Status, want)
		}
	}
	// the cancel response reports the original client id apart from the id of the cancel request
	got := parseSpotOrder(exg, &SpotOrder{Symbol: "BTCUSDT", Status: "CANCELED", OrigClientOrderId: "orig", ClientOrderId: "cancelX"}, nil)
	if got.ClientOrderID != "orig" {
		t.Fatalf("client id %s", got.ClientOrderID)
	}
}

func TestCreateFuturesOrder(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /api/v1/private/order/create": {200, `{"success":true,"code":0,"data":{"orderId":"739113577038255616","ts":1761888808839}}`},
	})
	// 0.0035 BTC at 0.0001 BTC per contract = 35 contracts; reduceOnly sell closes a long
	od, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, banexg.OdSideSell, 0.0035, 50000.04, map[string]interface{}{
		banexg.ParamReduceOnly: true, banexg.ParamClientOrderId: "abc", banexg.ParamTimeInForce: "IOC", banexg.ParamMarginMode: "cross"})
	if err != nil {
		t.Fatal(err)
	}
	r := lastReq(t, reqs, "POST")
	var sent map[string]interface{}
	if err := json.Unmarshal([]byte(r.Body), &sent); err != nil {
		t.Fatal(err)
	}
	if sent["symbol"] != "BTC_USDT" || sent["vol"] != float64(35) || sent["side"] != float64(FutSideCloseLong) || sent["sideType"] != "sell" ||
		sent["type"] != float64(FutTypeIOC) || sent["openType"] != float64(FutOpenCross) || sent["price"] != 50000.0 || sent["externalOid"] != "abc" {
		t.Fatalf("body %s", r.Body)
	}
	ts := "1761888808839"
	if r.Header.Get("ApiKey") != "mx0key" || r.Header.Get("Request-Time") == "" || r.Query != "" {
		t.Fatalf("headers %v", r.Header)
	}
	want, _ := hmacHex("secret", "mx0key"+r.Header.Get("Request-Time")+r.Body)
	if r.Header.Get("Signature") != want {
		t.Fatalf("signature %s want %s", r.Header.Get("Signature"), want)
	}
	if od.ID != "739113577038255616" || od.Timestamp != 1761888808839 || !od.ReduceOnly || od.Symbol != "BTC/USDT:USDT" || od.PositionSide != banexg.PosSideBoth {
		t.Fatalf("order %+v %s", od, ts)
	}
	// isolated margin needs a leverage
	if _, err = exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, banexg.OdSideBuy, 0.001, 0,
		map[string]interface{}{banexg.ParamMarginMode: "isolated"}); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("isolated without leverage: %v", err)
	}
	if _, err = exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, banexg.OdSideBuy, 0.001, 0,
		map[string]interface{}{banexg.ParamMarginMode: "isolated", "leverage": 5}); err != nil {
		t.Fatal(err)
	}
	var mk map[string]interface{}
	_ = json.Unmarshal([]byte(lastReq(t, reqs, "POST").Body), &mk)
	if _, hasPrice := mk["price"]; hasPrice || mk["type"] != float64(FutTypeMarket) || mk["side"] != float64(FutSideOpenLong) || mk["openType"] != float64(FutOpenIsolated) || mk["leverage"] != float64(5) {
		t.Fatalf("market body %v", mk)
	}
}

func TestFutOrderSide(t *testing.T) {
	cases := []struct {
		side    string
		reduce  bool
		posSide string
		want    int
	}{
		{"buy", false, "", FutSideOpenLong}, {"sell", false, "", FutSideOpenShort},
		{"buy", true, "", FutSideCloseShort}, {"sell", true, "", FutSideCloseLong},
		{"sell", false, "long", FutSideCloseLong}, {"buy", false, "short", FutSideCloseShort},
		{"buy", false, "long", FutSideOpenLong}, {"sell", false, "short", FutSideOpenShort},
	}
	for _, c := range cases {
		if got := futOrderSide(c.side, c.reduce, c.posSide); got != c.want {
			t.Fatalf("%+v got %d", c, got)
		}
	}
}

func TestFuturesOrderAndPositionParsing(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /api/v1/private/order/get/739106551624717312": {200, readTestdata(t, "fut_order.json")},
		"GET /api/v1/private/position/open_positions":      {200, readTestdata(t, "fut_positions.json")},
	})
	od, err := exg.FetchOrder("BTC/USDT:USDT", "739106551624717312", nil)
	if err != nil {
		t.Fatal(err)
	}
	// 5 contracts of 0.0001 BTC
	if od.Status != banexg.OdStatusFilled || od.Side != "buy" || od.Type != banexg.OdTypeMarket || od.Amount != 0.0005 || od.Filled != 0.0005 ||
		od.Remaining != 0 || od.Average != 109777.5 || od.PositionSide != banexg.PosSideLong || od.Fee == nil || od.Fee.Cost != 0.021 || od.ID != "739106551624717312" {
		t.Fatalf("%+v", od)
	}
	pos, err := exg.FetchPositions(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	if len(pos) != 1 {
		t.Fatalf("positions %d", len(pos))
	}
	p := pos[0]
	if p.Symbol != "BTC/USDT:USDT" || p.Side != banexg.PosSideShort || !p.Isolated || p.Contracts != 0.0005 || p.ContractSize != 0.0001 ||
		p.Leverage != 2 || p.LiquidationPrice != 155020.5 || p.UnrealizedPnl != -0.0039 || p.InitialMargin != 27.444375 {
		t.Fatalf("%+v", p)
	}
	if want := 5 * 0.0001 * 109777.5; p.Notional < want-1e-9 || p.Notional > want+1e-9 {
		t.Fatalf("notional %v", p.Notional)
	}
}

func TestFuturesStateMapping(t *testing.T) {
	exg, _ := stubServer(t, nil)
	m, _ := exg.GetMarket("BTC/USDT:USDT")
	for _, c := range []struct {
		state int
		deal  float64
		want  string
	}{{1, 0, banexg.OdStatusOpen}, {2, 0, banexg.OdStatusOpen}, {2, 2, banexg.OdStatusPartFilled}, {3, 5, banexg.OdStatusFilled},
		{4, 0, banexg.OdStatusCanceled}, {5, 0, banexg.OdStatusRejected}} {
		got := parseFutOrder(exg, &FutOrder{Symbol: "BTC_USDT", Vol: 5, DealVol: utils.Num(c.deal), State: c.state, Side: FutSideOpenShort}, nil, m)
		if got.Status != c.want || got.Side != "sell" || got.PositionSide != banexg.PosSideShort {
			t.Fatalf("%+v -> %+v", c, got)
		}
	}
}

func TestCancelFuturesOrder(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /api/v1/private/order/cancel": {200, `{"success":true,"code":0,"data":[{"orderId":739113577038255616,"errorCode":0,"errorMsg":"success"}]}`},
	})
	if _, err := exg.CancelOrder("739113577038255616", "BTC/USDT:USDT", nil); err != nil {
		t.Fatal(err)
	}
	// the exchange expects a bare JSON array of numeric ids
	if r := lastReq(t, reqs, "POST"); r.Body != "[739113577038255616]" {
		t.Fatalf("body %q", r.Body)
	}
	exg2, _ := stubServer(t, banexgtest.Routes{
		"POST /api/v1/private/order/cancel": {200, `{"success":true,"code":0,"data":[{"orderId":1,"errorCode":2041,"errorMsg":"order state cannot be cancelled"}]}`},
	})
	if _, err := exg2.CancelOrder("1", "BTC/USDT:USDT", nil); err == nil || err.Code != errs.CodeOrderNotCancelable {
		t.Fatalf("cancel error %v", err)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   int
	}{
		{400, `{"code":-2011,"msg":"Unknown order sent","_extend":null}`, errs.CodeOrderNotFound},
		{200, `{"code":30002,"msg":"The minimum transaction volume cannot be less than :1"}`, errs.CodeOrderRejected},
		{200, `{"success":false,"code":2005,"message":"Insufficient balance"}`, errs.CodeInsufficientMargin},
		{200, `{"success":false,"code":510,"message":"Requests are too frequent"}`, errs.CodeRateLimit},
		{429, ``, errs.CodeRateLimit},
		{401, `{"code":700002,"msg":"Signature for this request is not valid"}`, errs.CodeAccKeyError},
		{400, `{"code":99999,"msg":"mystery"}`, errs.CodeExchangeError},
	}
	for _, c := range cases {
		exg, _ := stubServer(t, banexgtest.Routes{"GET /api/v3/order": {c.status, c.body}, "GET /api/v1/private/order/get/1": {c.status, c.body}})
		exg.Retries["FetchOrder"] = 0 // rate-limit errors otherwise sleep 30+ seconds before retrying
		_, err := exg.FetchOrder("BTC/USDT", "1", nil)
		if err == nil || err.Code != c.want {
			t.Fatalf("%d %s: got %v want %d", c.status, c.body, err, c.want)
		}
	}
	// a successful futures envelope or a plain order object is not an error
	if checkBody(`{"success":true,"code":0,"data":1}`) != nil || checkBody(`{"symbol":"BTCUSDT","orderId":"1"}`) != nil || checkBody(`[{"code":5}]`) != nil {
		t.Fatal("false positive")
	}
}

func TestOHLCVParams(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"GET /api/v3/klines":                  {200, `[[1796695200000,"46878.44","47462.5","46813.71","46836.41","261.16852762",1796698800000,"12308389.54"],[1796698800000,"46836.41","47166.58","46562.71","47045.15","141.8","1796702400000","6643300.1"]]`},
		"GET /api/v1/contract/kline/BTC_USDT": {200, `{"success":true,"code":0,"data":{"time":[1796680800,1796684400],"open":[1,2],"close":[3,4],"high":[5,6],"low":[0.5,1],"vol":[10,20],"amount":[100,200]}}`},
	})
	ks, err := exg.FetchOHLCV("BTC/USDT", "1h", 1796695200000, 2, nil)
	if err != nil || len(ks) != 2 {
		t.Fatalf("%v %v", err, ks)
	}
	if *ks[0] != (banexg.Kline{Time: 1796695200000, Open: 46878.44, High: 47462.5, Low: 46813.71, Close: 46836.41, Volume: 261.16852762, Quote: 12308389.54}) {
		t.Fatalf("%+v", ks[0])
	}
	// spot requires startTime together with endTime: a lone since is completed with the span of limit candles
	q, _ := url.ParseQuery(lastReq(t, reqs, "GET").Query)
	if q.Get("interval") != "60m" || q.Get("startTime") != "1796695200000" || q.Get("endTime") != "1796702400000" || q.Get("limit") != "2" {
		t.Fatalf("query %v", q)
	}
	if _, err = exg.FetchOHLCV("BTC/USDT", "3m", 0, 2, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("3m: %v", err)
	}
	fk, err := exg.FetchOHLCV("BTC/USDT:USDT", "1h", 0, 1, nil)
	if err != nil || len(fk) != 1 {
		t.Fatalf("%v %v", err, fk)
	}
	// newest candle kept; volume in contracts of 0.0001 BTC, time in seconds
	if fk[0].Time != 1796684400000 || fk[0].Volume != 20*0.0001 || fk[0].Quote != 200 || fk[0].Close != 4 {
		t.Fatalf("%+v", fk[0])
	}
}

func TestOrderBookParsing(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /api/v3/depth":                   {200, `{"lastUpdateId":88814248451,"bids":[["47143.03","0.00635837"]],"asks":[["47143.04","0.00480011"]],"timestamp":1796701710974}`},
		"GET /api/v1/contract/depth/BTC_USDT": {200, `{"success":true,"code":0,"data":{"asks":[[47114.8,173624,1]],"bids":[[47114.7,294935,1]],"version":44667600005,"timestamp":1796701731335}}`},
	})
	ob, err := exg.FetchOrderBook("BTC/USDT", 5, nil)
	if err != nil || ob.Bids.Price[0] != 47143.03 || ob.Asks.Size[0] != 0.00480011 || ob.Nonce != 88814248451 || ob.TimeStamp != 1796701710974 {
		t.Fatalf("%v %+v", err, ob)
	}
	fb, err := exg.FetchOrderBook("BTC/USDT:USDT", 5, nil)
	if err != nil || fb.Asks.Price[0] != 47114.8 || fb.Bids.Size[0] != 294935*0.0001 || fb.Nonce != 44667600005 {
		t.Fatalf("%v %+v", err, fb)
	}
}

func TestBalances(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /api/v3/account":                {200, `{"canTrade":true,"balances":[{"asset":"USDT","free":"10.5","locked":"2","available":"10.5"},{"asset":"BTC","free":"0","locked":"0"}],"permissions":["SPOT"]}`},
		"GET /api/v1/private/account/assets": {200, `{"success":true,"code":0,"data":[{"currency":"USDT","positionMargin":3,"frozenBalance":1,"availableBalance":32.8,"cashBalance":32.8,"equity":37,"unrealized":0.2}]}`},
	})
	b, err := exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || b.Assets["USDT"].Free != 10.5 || b.Assets["USDT"].Used != 2 || b.Assets["USDT"].Total != 12.5 {
		t.Fatalf("%v %+v", err, b)
	}
	fb, err := exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	a := fb.Assets["USDT"]
	if err != nil || a.Free != 32.8 || a.Used != 4.2 || a.Total != 37 || a.UPol != 0.2 {
		t.Fatalf("%v %+v", err, a)
	}
}

func TestClientOrderID(t *testing.T) {
	exg, _ := stubServer(t, nil)
	id := exg.BuildClientOrderID("bot", 42, "", true)
	if len(id) != 22 || exg.ParseClientOrderID("bot", id) != 42 || exg.ParseClientOrderID("other", id) != 0 {
		t.Fatalf("id %s", id)
	}
}

func TestFundingParsing(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /api/v1/contract/funding_rate/BTC_USDT": {200, `{"success":true,"code":0,"data":{"symbol":"BTC_USDT","fundingRate":0.000024,"maxFundingRate":0.0018,"collectCycle":8,"nextSettleTime":1796716800000,"timestamp":1796701733684,"idxPrice":47136.3,"fairPrice":47115.3}}`},
	})
	f, err := exg.FetchFundingRate("BTC/USDT:USDT", nil)
	if err != nil || f.FundingRate != 0.000024 || f.FundingTimestamp != 1796716800000 || f.Interval != "8h" || f.MarkPrice != 47115.3 {
		t.Fatalf("%v %+v", err, f)
	}
}

// An explicit market type must reach the filter after ArgsMarketTypes consumed the key.
func TestFundingRatesHonorExplicitMarket(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /api/v1/contract/funding_rate": {200, `{"success":true,"code":0,"data":[{"symbol":"BTC_USDT","fundingRate":0.0001,"collectCycle":8},{"symbol":"BTC_USD","fundingRate":0.0002,"collectCycle":8}]}`},
	})
	got := func(params map[string]interface{}) []string {
		t.Helper()
		rates, err := exg.FetchFundingRates(nil, params)
		if err != nil {
			t.Fatal(err)
		}
		var syms []string
		for _, r := range rates {
			syms = append(syms, r.Symbol)
		}
		slices.Sort(syms)
		return syms
	}
	if all := got(nil); len(all) != 2 {
		t.Fatalf("without market both contract types: %v", all)
	}
	if lin := got(map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear}); len(lin) != 1 || lin[0] != "BTC/USDT:USDT" {
		t.Fatalf("market=linear: %v", lin)
	}
}

// inverse contracts: amounts stay contract counts, Cost is the quote face value (contracts x ContractSize)
func TestInverseCostIsFaceValue(t *testing.T) {
	exg, _ := stubServer(t, nil)
	inv, err := exg.GetMarket("BTC/USD:BTC")
	if err != nil {
		t.Skip("inverse market not in the stub")
	}
	od := parseFutOrder(exg, &FutOrder{Symbol: "BTC_USD", Vol: 5, DealVol: 3, DealAvgPrice: 60000, State: 2, Side: FutSideOpenLong}, nil, inv)
	if od.Amount != 5 || od.Filled != 3 || od.Cost != 300 {
		t.Fatalf("%+v", od)
	}
	if amount, cost := futAmountCost(inv, 3, 60000); amount != 3 || cost != 300 {
		t.Fatalf("trade %v %v", amount, cost)
	}
}
