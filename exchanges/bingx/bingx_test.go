package bingx

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestSignatureVector(t *testing.T) {
	// the documented signing string; the expected value was produced with
	// `echo -n '<string>' | openssl dgst -sha256 -hmac testsecret` (the docs use a placeholder secret)
	params := map[string]interface{}{"symbol": "BTC-USDT", "recvWindow": 0, "timestamp": 1696751141337}
	if s := canonical(params); s != "recvWindow=0&symbol=BTC-USDT&timestamp=1696751141337" {
		t.Fatalf("canonical %s", s)
	}
	sig, err := signature("testsecret", params)
	if err != nil || sig != "9f141701f0f4b46d6264a4f487513b78d82c401b153f0ef886d0fa9de8d7cfcd" {
		t.Fatalf("sig %s %v", sig, err)
	}
	q, _ := signedQuery("testsecret", params)
	if q != "recvWindow=0&symbol=BTC-USDT&timestamp=1696751141337&signature="+sig {
		t.Fatalf("query %s", q)
	}
}

func TestSendQueryEncodesOnlyJSON(t *testing.T) {
	got := sendQuery(map[string]interface{}{"b": `[{"a":"x y"}]`, "a": "BTC-USDT"})
	want := "a=BTC-USDT&b=%5B%7B%22a%22%3A%22x%20y%22%7D%5D"
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func loadMarkets(t *testing.T) (*BingX, *banexg.Market, *banexg.Market) {
	t.Helper()
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	var sp struct {
		Data struct {
			Symbols []*spotSymbol `json:"symbols"`
		} `json:"data"`
	}
	var ct struct {
		Data []*contract `json:"data"`
	}
	for f, v := range map[string]interface{}{"testdata/spot_symbols.json": &sp, "testdata/contracts.json": &ct} {
		b, err_ := os.ReadFile(f)
		if err_ != nil || json.Unmarshal(b, v) != nil {
			t.Fatalf("%s: %v", f, err_)
		}
	}
	spot, lin := parseSpotSymbol(e, sp.Data.Symbols[0]), parseContract(e, ct.Data[0])
	e.Markets = banexg.MarketMap{spot.Symbol: spot, lin.Symbol: lin}
	e.MarketsById = banexg.MarketArrMap{spot.ID: {spot}, lin.ID: {lin}}
	return e, spot, lin
}

func TestParseMarkets(t *testing.T) {
	_, spot, lin := loadMarkets(t)
	if spot.Symbol != "BTC/USDT" || !spot.Spot || spot.Precision.ModePrice != banexg.PrecModeTickSize || spot.Precision.Price != 0.01 {
		t.Fatalf("spot %+v", spot)
	}
	if lin.Symbol != "BTC/USDT:USDT" || !lin.Linear || lin.Settle != "USDT" || lin.ContractSize != 1 || lin.Precision.Amount != 4 {
		t.Fatalf("linear %+v %+v", lin, lin.Precision)
	}
}

func TestParseOrder(t *testing.T) {
	e, _, _ := loadMarkets(t)
	var o order
	raw := `{"symbol":"BTC-USDT","orderId":1736011209182994432,"side":"BUY","positionSide":"LONG","type":"LIMIT","status":"PARTIALLY_FILLED",
	"price":"60000","origQty":"0.5","executedQty":"0.2","avgPrice":"59990","cumQuote":"11998","commission":"-1.2","time":1700000000000,"updateTime":1700000001000}`
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		t.Fatal(err)
	}
	od := e.parseOrder(&o, banexg.MarketLinear, nil)
	if od.ID != "1736011209182994432" || od.Symbol != "BTC/USDT:USDT" || od.Status != banexg.OdStatusPartFilled ||
		od.Remaining != 0.3 || od.Cost != 11998 || od.Fee == nil || od.Fee.Cost != 1.2 || od.Fee.Currency != "USDT" ||
		od.Type != banexg.OdTypeLimit || od.Side != "buy" {
		t.Fatalf("%+v fee=%+v", od, od.Fee)
	}
}

func TestFeeSignAndTicker(t *testing.T) {
	e, _, _ := loadMarkets(t)
	var o order
	if err := json.Unmarshal([]byte(`{"symbol":"BTC-USDT","orderId":1,"side":"SELL","positionSide":"BOTH","type":"LIMIT","status":"FILLED","commission":"0.5"}`), &o); err != nil {
		t.Fatal(err)
	}
	od := e.parseOrder(&o, banexg.MarketLinear, nil)
	if od.Fee == nil || od.Fee.Cost != -0.5 || od.PositionSide != banexg.PosSideBoth { // positive commission is a rebate
		t.Fatalf("%+v fee=%+v", od, od.Fee)
	}
	f := parseSwapFill(od2market(t, e), &swapFill{Qty: 1, Price: 2, Fee: -0.3}, nil)
	if f.Fee == nil || f.Fee.Cost != 0.3 {
		t.Fatalf("fill fee %+v", f.Fee)
	}
	tk := parseTicker(e, &ticker{Symbol: "BTC-USDT", Last: 110, Open: 100}, banexg.MarketLinear, nil)
	if tk.PreviousClose != 100 || tk.Change != 10 || tk.Percentage != 10 {
		t.Fatalf("%+v", tk)
	}
}

func od2market(t *testing.T, e *BingX) *banexg.Market {
	m, err := e.GetMarket("BTC/USDT:USDT")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestOrderStatus(t *testing.T) {
	for in, want := range map[string]string{"NEW": banexg.OdStatusOpen, "PENDING": banexg.OdStatusOpen, "FILLED": banexg.OdStatusFilled,
		"CANCELED": banexg.OdStatusCanceled, "CANCELLED": banexg.OdStatusCanceled, "FAILED": banexg.OdStatusRejected,
		"PARTIALLY_FILLED": banexg.OdStatusPartFilled} {
		if got := orderStatus(in); got != want {
			t.Errorf("%s: %s want %s", in, got, want)
		}
	}
}

func TestBodyError(t *testing.T) {
	if bodyError(nil, `{"code":0,"msg":"","data":{}}`) != nil {
		t.Fatal("code 0 must be success")
	}
	err := bodyError(nil, `{"code":100202,"msg":"Insufficient balance"}`)
	if err == nil || err.Code != errs.CodeInsufficientFunds {
		t.Fatalf("%v", err)
	}
}

func TestDecodeWsKline(t *testing.T) {
	e, _, lin := loadMarkets(t)
	_ = e
	var m wsMsg
	raw := `{"code":0,"dataType":"BTC-USDT@kline_1m","s":"BTC-USDT","data":[{"c":"61000","h":"61010","l":"60990","o":"60995","v":"12.5","T":1700000000000}]}`
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m.DataType != "BTC-USDT@kline_1m" {
		t.Fatalf("%v %+v", err, m)
	}
	var rows []*wsKline
	if err := json.Unmarshal(m.Data, &rows); err != nil || float64(rows[0].Close) != 61000 || rows[0].Ts != 1700000000000 {
		t.Fatalf("%v %+v", err, rows)
	}
	if dataTypeOf(banexg.WsKey(wsChanDepth, lin.ID, "5"), banexg.MarketLinear) != "BTC-USDT@depth5@500ms" {
		t.Fatal("depth dataType")
	}
}

func TestDepthLevels(t *testing.T) {
	for in, want := range map[int]string{0: "100", 3: "5", 10: "10", 11: "20", 100: "100", 500: "100"} {
		if got := depthLevels(in); got != want {
			t.Errorf("%d: %s want %s", in, got, want)
		}
	}
}

func TestSpotKlineZoneDefaultsToUTC(t *testing.T) {
	args := map[string]interface{}{}
	spotKlineZone(args)
	if args["timeZone"] != 0 {
		t.Fatalf("timeZone %v", args["timeZone"])
	}
	args = map[string]interface{}{"timeZone": 8}
	spotKlineZone(args)
	if args["timeZone"] != 8 {
		t.Fatal("explicit timeZone must be kept")
	}
}

func TestError100421(t *testing.T) {
	order := bodyError(nil, `{"code":100421,"msg":"Request rejected: LIMIT pending orders reached max (1000)"}`)
	if order == nil || order.Code != errs.CodeOrderRejected {
		t.Fatalf("order rejection: %v", order)
	}
	clock := bodyError(nil, `{"code":100421,"msg":"Null timestamp or timestamp mismatch with server time"}`)
	if clock == nil || clock.Code != errs.CodeAccKeyError {
		t.Fatalf("clock: %v", clock)
	}
}

func TestFillSettle(t *testing.T) {
	_, spot, lin := loadMarkets(t)
	usdc := *lin
	usdc.Settle = "USDC"
	args := map[string]interface{}{}
	fillSettle(args, &usdc)
	if args[banexg.ParamCurrency] != "USDC" {
		t.Fatalf("%v", args)
	}
	args = map[string]interface{}{banexg.ParamCurrency: "USDT"}
	fillSettle(args, &usdc)
	fillSettle(args, nil)
	if args[banexg.ParamCurrency] != "USDT" {
		t.Fatal("explicit currency must be kept")
	}
	args = map[string]interface{}{}
	fillSettle(args, spot)
	if len(args) != 0 {
		t.Fatal("spot has no settle currency")
	}
}

func TestSpotMarketLimits(t *testing.T) {
	e, _, _ := loadMarkets(t)
	off := false
	m := parseSpotSymbol(e, &spotSymbol{Symbol: "AAA-USDT", Status: 1, MinNotional: 5, ApiBuy: &off})
	if m.Active {
		t.Fatal("buying disabled must not be active")
	}
	if m.Limits.Amount.Min != 0 || m.Limits.Cost.Min != 5 {
		t.Fatalf("deprecated minQty must not become a limit: %+v", m.Limits)
	}
	if !parseSpotSymbol(e, &spotSymbol{Symbol: "AAA-USDT", Status: 1}).Active {
		t.Fatal("missing api flags default to active")
	}
}

// The account mode, not the positionSide label, decides Hedged and the direction of a position.
func TestParsePositionUsesAccountMode(t *testing.T) {
	e, _, lin := loadMarkets(t)
	p := &position{Symbol: lin.ID, Amt: -2, Side: "LONG"} // a one-way account labelled LONG with a negative amount
	if got := parsePosition(e, p, nil, false); got.Hedged || got.Side != banexg.PosSideShort {
		t.Fatalf("one-way: hedged=%v side=%s", got.Hedged, got.Side)
	}
	p = &position{Symbol: lin.ID, Amt: 2, Side: "SHORT"}
	if got := parsePosition(e, p, nil, true); !got.Hedged || got.Side != banexg.PosSideShort {
		t.Fatalf("hedge: hedged=%v side=%s", got.Hedged, got.Side)
	}
}
