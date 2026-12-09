package cryptocom

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	return []byte(banexgtest.Fixture(t, name))
}

// resultOf returns the result of a recorded reply.
func resultOf(t *testing.T, name string) json.RawMessage {
	t.Helper()
	var rsp rspHead
	if err := json.Unmarshal(readFile(t, name), &rsp); err != nil {
		t.Fatal(err)
	}
	return rsp.Result
}

func newTestExg(t *testing.T) *Cryptocom {
	t.Helper()
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "token", banexg.OptApiSecret: "secretKey"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return exg
}

// loadMarkets installs the recorded instruments.
func loadMarkets(t *testing.T, exg *Cryptocom) map[string]*banexg.Market {
	t.Helper()
	items, infos, err := utils.DecodeList[Instrument](decodeData(t, resultOf(t, "instruments.json")))
	if err != nil {
		t.Fatal(err)
	}
	res := map[string]*banexg.Market{}
	exg.Markets = banexg.MarketMap{}
	exg.MarketsById = map[string][]*banexg.Market{}
	for i, it := range items {
		m := parseInstrument(it)
		m.Info = infos[i]
		res[m.ID] = m
		exg.Markets[m.Symbol] = m
		exg.MarketsById[m.ID] = []*banexg.Market{m}
	}
	return res
}

func decodeData(t *testing.T, raw json.RawMessage) json.RawMessage {
	t.Helper()
	var d dataRsp
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(d.Data)
	return out
}

// Vectors computed with the reference algorithm of the API reference (key + value of sorted params, arrays and
// objects expanded recursively): method + id + api_key + params + nonce, HMAC-SHA256 hex.
func TestSign_Vectors(t *testing.T) {
	nested := `{"contingency_type":"LIST","order_list":[{"instrument_name":"ONE_USDT","side":"BUY","type":"LIMIT","price":"0.24","quantity":"1.0"},
{"instrument_name":"ONE_USDT","side":"BUY","type":"STOP_LIMIT","price":"0.27","quantity":"1.0","trigger_price":"0.26"}]}`
	order := `{"instrument_name":"BTCUSD-PERP","side":"SELL","type":"LIMIT","price":"50000.5","quantity":"1","client_oid":"c5f682ed","exec_inst":["POST_ONLY"],"time_in_force":"GOOD_TILL_CANCEL"}`
	cases := []struct {
		method, key, params, secret, want string
		id, nonce                         int64
	}{
		{"public/auth", "token", `{}`, "secretKey", "9dcebf6eeec155f829227ee447dee73120e0aead42fab74d38ed5d8271793dc8", 11, 1589594102779},
		{"private/get-order-detail", "token", `{"order_id":"53287421324"}`, "secretKey", "02ef0a52c9428e5d3dcc5dd24d534ca39ef73f35acd3f6945f139a2364ef67a9", 11, 1587846358253},
		{"private/create-order-list", "token", nested, "secretKey", "58bc3cca0965d75ad5168ecc39a44c5dd6ca4b17c16295d3d759eedaa9b7f48f", 14, 1610905028000},
		{"private/create-order", "key", order, "secret", "ca56609712aae1b4207e27d8e4072ec9a266f132028c4eff3253d0b46582f88f", 1, 1610905028000},
	}
	for _, c := range cases {
		var params map[string]interface{}
		if err := json.Unmarshal([]byte(c.params), &params); err != nil {
			t.Fatal(err)
		}
		got, err := sign(c.secret, c.method, c.id, c.key, params, c.nonce)
		if err != nil || got != c.want {
			t.Errorf("%s: got %s (%v) want %s", c.method, got, err, c.want)
		}
	}
	if got := paramString(map[string]interface{}{"a": nil, "b": []interface{}{"x", "y"}, "c": 1.5}); got != "anullbxyc1.5" {
		t.Errorf("paramString %q", got)
	}
}

// fakeServer serves the recorded public data and records private calls.
type fakeServer struct {
	*httptest.Server
	mu    sync.Mutex
	calls []map[string]interface{}
	reply map[string]string // path -> body of private replies
	code  int               // HTTP status of private replies, 200 when 0
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	fs := &fakeServer{reply: map[string]string{}}
	fs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if r.Method == "GET" {
			if path == "public/get-instruments" {
				w.Write(readFile(t, "instruments.json"))
				return
			}
			if f, ok := map[string]string{"public/get-tickers": "ticker_perp.json", "public/get-candlestick": "candles.json",
				"public/get-book": "book.json"}[path]; ok {
				w.Write(readFile(t, f))
				return
			}
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("bad body %s", raw)
		}
		body["_query"] = r.URL.RawQuery
		body["_ctype"] = r.Header.Get("Content-Type")
		fs.mu.Lock()
		fs.calls = append(fs.calls, body)
		fs.mu.Unlock()
		if fs.code != 0 {
			w.WriteHeader(fs.code)
		}
		w.Write([]byte(fs.reply[path]))
	}))
	t.Cleanup(fs.Close)
	return fs
}

func (fs *fakeServer) last(t *testing.T) map[string]interface{} {
	t.Helper()
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.calls) == 0 {
		t.Fatal("no private call recorded")
	}
	return fs.calls[len(fs.calls)-1]
}

func newExgFor(t *testing.T, fs *fakeServer) *Cryptocom {
	exg := newTestExg(t)
	exg.SetOnHost(func(n string) string {
		if n == HostRest {
			return fs.URL
		}
		return ""
	})
	return exg
}

// checkSigned verifies the envelope of a recorded private call and recomputes its signature from the body.
func checkSigned(t *testing.T, body map[string]interface{}, method string) map[string]interface{} {
	t.Helper()
	if body["method"] != method || body["api_key"] != "token" || body["_ctype"] != "application/json" {
		t.Fatalf("envelope %v", body)
	}
	params, _ := body["params"].(map[string]interface{})
	if params == nil {
		t.Fatalf("params must be an object: %v", body)
	}
	id, nonce := int64(body["id"].(float64)), int64(body["nonce"].(float64))
	want, _ := sign("secretKey", method, id, "token", params, nonce)
	if body["sig"] != want {
		t.Fatalf("sig %v want %s", body["sig"], want)
	}
	return params
}

func TestCreateOrder_Limit(t *testing.T) {
	fs := newFakeServer(t)
	fs.reply["private/create-order"] = `{"id":1,"method":"private/create-order","code":0,"result":{"client_oid":"c1","order_id":"18342311"}}`
	exg := newExgFor(t, fs)
	od, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, "buy", 0.12345, 47000.26, map[string]interface{}{
		banexg.ParamClientOrderId: "c1", banexg.ParamPostOnly: true, banexg.ParamReduceOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	p := checkSigned(t, fs.last(t), "private/create-order")
	inst, _ := p["exec_inst"].([]interface{})
	if p["instrument_name"] != "BTCUSD-PERP" || p["side"] != "BUY" || p["type"] != "LIMIT" || p["quantity"] != "0.1234" ||
		p["price"] != "47000.3" || p["client_oid"] != "c1" || p["time_in_force"] != "GOOD_TILL_CANCEL" ||
		len(inst) != 2 || inst[0] != "POST_ONLY" || inst[1] != "REDUCE_ONLY" || p["spot_margin"] != nil {
		t.Fatalf("params %v", p)
	}
	if od.ID != "18342311" || od.ClientOrderID != "c1" || od.Symbol != "BTC/USD:USD" || od.Status != banexg.OdStatusOpen ||
		!od.PostOnly || !od.ReduceOnly || od.Type != banexg.OdTypeLimit {
		t.Fatalf("order %+v", od)
	}
}

func TestCreateOrder_SpotMarketAndTrigger(t *testing.T) {
	fs := newFakeServer(t)
	fs.reply["private/create-order"] = `{"id":1,"code":0,"result":{"client_oid":"9","order_id":"1"}}`
	fs.reply["private/advanced/create-order"] = `{"id":1,"code":0,"result":{"client_oid":"9","order_id":"2"}}`
	exg := newExgFor(t, fs)
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeMarket, "buy", 0, 0, map[string]interface{}{banexg.ParamCost: 100.0}); err != nil {
		t.Fatal(err)
	}
	p := checkSigned(t, fs.last(t), "private/create-order")
	if p["type"] != "MARKET" || p["notional"] != "100" || p["quantity"] != nil || p["spot_margin"] != "SPOT" || p["price"] != nil {
		t.Fatalf("market buy params %v", p)
	}
	od, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, "sell", 0.5, 46000, map[string]interface{}{banexg.ParamStopLossPrice: 46500.0})
	if err != nil {
		t.Fatal(err)
	}
	p = checkSigned(t, fs.last(t), "private/advanced/create-order")
	if p["type"] != "STOP_LIMIT" || p["ref_price"] != "46500" || p["price"] != "46000" || p["quantity"] != "0.5" || p["spot_margin"] != nil {
		t.Fatalf("trigger params %v", p)
	}
	if od.ID != "2" || od.TriggerPrice != 46500 || od.Type != banexg.OdTypeStopLimit {
		t.Fatalf("trigger order %+v", od)
	}
	if _, err = exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, "buy", 1, 0, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("limit order without price: %v", err)
	}
	if _, err = exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, "buy", 1, 1, map[string]interface{}{banexg.ParamClientOrderId: strings.Repeat("x", 37)}); err == nil {
		t.Fatal("client_oid longer than 36 chars must be rejected")
	}
}

func TestCancelEditFetchOrder(t *testing.T) {
	fs := newFakeServer(t)
	fs.reply["private/cancel-order"] = `{"id":1,"code":0,"result":{"client_oid":"c","order_id":"77"}}`
	fs.reply["private/amend-order"] = `{"id":1,"code":0,"result":{"client_oid":"c","order_id":"78"}}`
	fs.reply["private/get-order-detail"] = string(readFile(t, "order_detail.json"))
	exg := newExgFor(t, fs)
	od, err := exg.CancelOrder("77", "BTC/USD:USD", nil)
	if err != nil || od.ID != "77" || od.Status != banexg.OdStatusCanceling || od.Symbol != "BTC/USD:USD" {
		t.Fatalf("cancel %v %+v", err, od)
	}
	if p := checkSigned(t, fs.last(t), "private/cancel-order"); p["order_id"] != "77" || len(p) != 1 {
		t.Fatalf("cancel params %v", p)
	}
	if _, err = exg.CancelOrder("", "", map[string]interface{}{banexg.ParamClientOrderId: "cc"}); err != nil {
		t.Fatal(err)
	}
	if p := checkSigned(t, fs.last(t), "private/cancel-order"); p["client_oid"] != "cc" || p["order_id"] != nil {
		t.Fatalf("cancel by client id %v", p)
	}
	od, err = exg.EditOrder("BTC/USD:USD", "77", "buy", 0.3, 47000.5, nil)
	if err != nil || od.ID != "78" || od.Amount != 0.3 || od.Price != 47000.5 {
		t.Fatalf("edit %v %+v", err, od)
	}
	if p := checkSigned(t, fs.last(t), "private/amend-order"); p["order_id"] != "77" || p["new_quantity"] != "0.3" || p["new_price"] != "47000.5" {
		t.Fatalf("amend params %v", p)
	}
	if _, err = exg.EditOrder("BTC/USD:USD", "77", "buy", 0.3, 0, nil); err == nil {
		t.Fatal("amend needs a price")
	}
	od, err = exg.FetchOrder("BTC/USD:USD", "19848525", nil)
	if err != nil || od.Status != banexg.OdStatusPartFilled || od.Filled != 0.004 || od.Remaining != 0.006 {
		t.Fatalf("fetch %v %+v", err, od)
	}
}

func TestParseOrder(t *testing.T) {
	exg := newTestExg(t)
	loadMarkets(t, exg)
	o, info, err := utils.DecodeItem[OrderRsp](resultOf(t, "order_detail.json"))
	if err != nil {
		t.Fatal(err)
	}
	od := exg.parseOrder(o, info)
	if od.ID != "19848525" || od.ClientOrderID != "1613571154900" || od.Symbol != "BTC/USD:USD" || od.Side != "buy" ||
		od.Type != banexg.OdTypeLimit || od.TimeInForce != banexg.TimeInForceGTC || od.Price != 50000 || od.Amount != 0.01 ||
		od.Average != 49990.5 || od.Cost != 199.962 || !od.PostOnly || od.Timestamp != 1613575617173 ||
		od.LastUpdateTimestamp != 1613575617180 || od.Fee == nil || od.Fee.Currency != "USD" || od.Fee.Cost != 0.05 {
		t.Fatalf("order %+v fee %+v", od, od.Fee)
	}
	cases := []struct {
		status string
		filled float64
		want   string
	}{{"ACTIVE", 0, "open"}, {"NEW", 0, "open"}, {"PENDING", 0, "open"}, {"ACTIVE", 1, "part_filled"}, {"FILLED", 1, "filled"},
		{"CANCELED", 0, "canceled"}, {"REJECTED", 0, "rejected"}, {"EXPIRED", 0, "expired"}}
	for _, c := range cases {
		if got := orderStatus(c.status, c.filled); got != c.want {
			t.Errorf("%+v got %s", c, got)
		}
	}
	if tp := exg.parseOrder(&OrderRsp{OrderType: odTakeLimit, RefPrice: 9, Instrument: "BTCUSD-PERP"}, nil); tp.TakeProfitPrice != 9 || tp.Type != banexg.OdTypeTakeProfitLimit {
		t.Fatalf("take profit %+v", tp)
	}
}

func TestMyTradesAndPositionsAndBalance(t *testing.T) {
	exg := newTestExg(t)
	loadMarkets(t, exg)
	trades, infos, err := utils.DecodeList[MyTradeRsp](decodeData(t, resultOf(t, "my_trades.json")))
	if err != nil {
		t.Fatal(err)
	}
	tr := exg.parseMyTrade(trades[0], infos[0])
	if tr.ID != "38554669" || tr.Order != "19708564" || tr.Symbol != "BTC/USD:USD" || tr.Side != "buy" || !tr.Maker ||
		tr.Amount != 0.05 || tr.Price != 51278.5 || tr.Fee == nil || tr.Fee.Cost != 1.02557 || tr.Fee.Currency != "USD" ||
		tr.ClientID != "7665b001-2753-4d17-b266-61ecb755922d" || tr.Timestamp != 1613570791060 {
		t.Fatalf("trade %+v fee %+v", tr, tr.Fee)
	}
	if tr.PosSide != banexg.PosSideBoth {
		t.Fatalf("pos side %q", tr.PosSide)
	}
	if rb := exg.parseMyTrade(&MyTradeRsp{Instrument: "BTCUSD-PERP", Quantity: 1, Price: 2, Fees: 0.5, FeeCurrency: "USD"}, nil); rb.Fee.Cost != -0.5 {
		t.Fatalf("rebate %+v", rb.Fee) // positive fees are a rebate
	}
	pos, pinfos, err := utils.DecodeList[PositionRsp](decodeData(t, resultOf(t, "positions.json")))
	if err != nil {
		t.Fatal(err)
	}
	short, iso := exg.parsePosition(pos[0], pinfos[0]), exg.parsePosition(pos[1], pinfos[1])
	if short.Side != "short" || short.Contracts != 0.1984 || short.Symbol != "BTC/USD:USD" || short.UnrealizedPnl != -497.743736 ||
		short.MarginMode != banexg.MarginCross || short.Isolated || int(short.EntryPrice) != 51206 {
		t.Fatalf("short %+v", short)
	}
	if !iso.Isolated || iso.MarginMode != banexg.MarginIsolated || iso.ID != "19848526" || iso.Side != "long" || iso.EntryPrice != 2000 {
		t.Fatalf("isolated %+v", iso)
	}
	items, binfos, err := utils.DecodeList[BalanceRsp](decodeData(t, resultOf(t, "balance.json")))
	if err != nil {
		t.Fatal(err)
	}
	bal := parseBalance(items[0], binfos[0])
	if len(bal.Assets) != 2 || bal.Total["CRO"] != 24422.72427884 || bal.Used["USD"] != 113.5 || bal.Free["USD"] != 3113.50747209-113.5 {
		t.Fatalf("balance %+v", bal.Assets)
	}
}

func TestParseInstrument(t *testing.T) {
	ms := loadMarkets(t, newTestExg(t))
	cases := []struct {
		id, symbol, typ, settle string
		swap, future            bool
		price, amount           float64
	}{
		{"BTC_USDT", "BTC/USDT", "spot", "", false, false, 0.01, 0.00001},
		{"BTCUSD-PERP", "BTC/USD:USD", "linear", "USD", true, false, 0.1, 0.0001},
		{"BTCUSD-261225", "BTC/USD:USD-261225", "linear", "USD", false, true, 0.1, 0.0001},
	}
	for _, c := range cases {
		m := ms[c.id]
		if m == nil {
			t.Fatalf("%s missing", c.id)
		}
		if m.Symbol != c.symbol || m.Type != c.typ || m.Settle != c.settle || m.Swap != c.swap || m.Future != c.future ||
			m.Precision.Price != c.price || m.Precision.Amount != c.amount || !m.Active || m.Precision.ModeAmount != banexg.PrecModeTickSize {
			t.Errorf("%s: got %+v prec %+v", c.id, *m, *m.Precision)
		}
		if c.typ == "linear" && (!m.Contract || !m.Linear || m.Inverse || m.ContractSize != 1) {
			t.Errorf("%s: contract flags %+v", c.id, *m)
		}
	}
	if f := ms["BTCUSD-261225"]; f.Expiry != 1798185600000 || f.ExpiryDatetime == "" {
		t.Errorf("future expiry %d %s", f.Expiry, f.ExpiryDatetime)
	}
	if m := ms["TSLAUSD-PERP"]; m.Asset != banexg.AssetCFD || m.Symbol != "TSLA/USD:USD" || ms["BTCUSD-PERP"].Asset != "" {
		t.Errorf("asset classes: %+v", m)
	}
	if parseInstrument(&Instrument{InstType: "WARRANT", Symbol: "X"}) != nil {
		t.Error("unknown instrument types must be skipped")
	}
}

func TestParseTicker(t *testing.T) {
	exg := newTestExg(t)
	loadMarkets(t, exg)
	items, infos, err := utils.DecodeList[TickerRsp](decodeData(t, resultOf(t, "ticker_perp.json")))
	if err != nil {
		t.Fatal(err)
	}
	tk := exg.parseTicker(items[0], infos[0])
	if tk.Symbol != "BTC/USD:USD" || tk.Last != 47331 || tk.Bid != 47334 || tk.Ask != 47338.7 || tk.High != 48737.6 ||
		tk.Percentage != -0.75 || tk.BaseVolume != 2759.3223 || tk.QuoteVolume != 130981797.81 || tk.OpenInterest != 6169.7939 ||
		tk.TimeStamp != 1796707041415 || tk.Open >= tk.High || tk.PreviousClose != tk.Open {
		t.Fatalf("ticker %+v", tk)
	}
	// 3.955106 % must not carry float noise
	if got := exg.parseTicker(&TickerRsp{Instrument: "BTC_USDT", Change: 0.03955106, Last: 1, Volume: 2, VolumeUsd: 3}, nil); got.Percentage != 3.955106 || got.QuoteVolume != 0 {
		t.Fatalf("percentage %v quote volume %v", got.Percentage, got.QuoteVolume)
	}
}

func TestFetchTickersAndOHLCVAndBook(t *testing.T) {
	fs := newFakeServer(t)
	exg := newExgFor(t, fs)
	tks, err := exg.FetchTickers([]string{"BTC/USD:USD"}, nil)
	if err != nil || len(tks) != 1 || tks[0].Last != 47331 {
		t.Fatalf("tickers %v %v", err, tks)
	}
	ks, err := exg.FetchOHLCV("BTC/USDT", "1h", 0, 3, nil)
	if err != nil || len(ks) != 3 || ks[0].Time >= ks[2].Time || ks[0].Open <= 0 || ks[0].Volume <= 0 {
		t.Fatalf("ohlcv %v %v", err, ks)
	}
	if _, err = exg.FetchOHLCV("BTC/USDT", "3m", 0, 3, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("3m must be rejected: %v", err)
	}
	ob, err := exg.FetchOrderBook("BTC/USDT", 5, nil)
	if err != nil || ob.Symbol != "BTC/USDT" {
		t.Fatalf("book %v %+v", err, ob)
	}
	bp, bs := ob.Bids.Level(0)
	ap, _ := ob.Asks.Level(0)
	if bp <= 0 || bs <= 0 || ap <= bp || ob.Bids.IsBuy != true {
		t.Fatalf("book levels bid %v/%v ask %v", bp, bs, ap)
	}
}

func TestMapError(t *testing.T) {
	risky := &banexg.Entry{Path: "private/create-order", Risky: true}
	cases := []struct {
		api     *banexg.Entry
		status  int
		body    string
		wantErr bool
		code    int
	}{
		{nil, 200, `{"id":1,"method":"public/get-tickers","code":0,"result":{"data":[]}}`, false, 0},
		{nil, 200, `{"id":1,"code":40401,"message":"NOT_FOUND"}`, true, errs.CodeOrderNotFound},
		{risky, 500, `{"id":1,"code":306,"message":"INSUFFICIENT_AVAILABLE_BALANCE"}`, true, errs.CodeInsufficientFunds},
		{nil, 502, `<html>bad gateway</html>`, false, 0},
		{nil, 401, `{"id":1,"code":40101,"message":"UNAUTHORIZED"}`, true, errs.CodeAccKeyError},
		{risky, 400, `{"id":1,"code":1110,"message":"REDUCE_ONLY_REJECTED"}`, true, errs.CodeReduceOnlyRejected},
		{risky, 500, `{"id":1,"code":43005,"message":"POST_ONLY_REJ"}`, true, errs.CodeOrderWouldTrigger},
		{nil, 400, `{"id":1,"code":99999,"message":"NEW"}`, true, errs.CodeExchangeError},
		{nil, 200, `{"id":1,"code":"0","result":{}}`, false, 0},
	}
	for i, c := range cases {
		check := mapError
		if c.api != nil && c.api.Risky && c.status >= 500 {
			check = mapRiskyError // 5xx on a trading request is unknown unless the code proves it was not executed
		}
		err := check(c.api, c.status, c.body)
		if (err != nil) != c.wantErr || err != nil && err.Code != c.code {
			t.Errorf("case %d: got %v want code %d", i, err, c.code)
		}
	}
}

func TestPrivateCallErrorSurfaces(t *testing.T) {
	fs := newFakeServer(t)
	fs.code = 500
	fs.reply["private/create-order"] = `{"id":1,"method":"private/create-order","code":306,"message":"INSUFFICIENT_AVAILABLE_BALANCE"}`
	exg := newExgFor(t, fs)
	_, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeMarket, "buy", 1, 0, nil)
	if err == nil || err.Code != errs.CodeInsufficientFunds {
		t.Fatalf("expected insufficient funds, got %v", err)
	}
	n := len(fs.calls)
	fs.reply["private/create-order"] = `{"id":1,"code":50001,"message":"ERR_INTERNAL"}`
	if _, err = exg.CreateOrder("BTC/USD:USD", banexg.OdTypeMarket, "buy", 1, 0, nil); err == nil || err.Code != errs.CodeExecutionUnknown {
		t.Fatalf("expected execution unknown, got %v", err)
	}
	if len(fs.calls) != n+1 {
		t.Fatalf("a risky call must not be retried: %d calls", len(fs.calls)-n)
	}
}

func TestNoTradeAccountBlocksOrders(t *testing.T) {
	fs := newFakeServer(t)
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "k", banexg.OptApiSecret: "s", banexg.OptNoTrade: true})
	if err != nil {
		t.Fatal(err)
	}
	exg.SetOnHost(func(n string) string { return map[bool]string{true: fs.URL}[n == HostRest] })
	if _, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeMarket, "buy", 1, 0, nil); err == nil || err.Code != errs.CodeNoTrade {
		t.Fatalf("NoTrade account must not place orders: %v", err)
	}
}

func TestSignEntry_PublicAndPrivate(t *testing.T) {
	exg := newTestExg(t)
	pubApi := exg.Apis[MethodGetBook]
	pubApi.Url = exg.GetHost(pubApi.Host) + "/" + pubApi.Path
	req := exg.Sign(pubApi, map[string]interface{}{"instrument_name": "BTC_USDT", "depth": 5})
	if req.Error != nil || req.Method != "GET" || req.Body != "" || !strings.HasSuffix(req.Url, "/exchange/v1/public/get-book?depth=5&instrument_name=BTC_USDT") {
		t.Fatalf("public %+v", req)
	}
	api := exg.Apis[MethodUserBalance]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req = exg.Sign(api, nil)
	var body map[string]interface{}
	if req.Error != nil || req.Method != "POST" || !strings.HasSuffix(req.Url, "/exchange/v1/private/user-balance") || json.Unmarshal([]byte(req.Body), &body) != nil {
		t.Fatalf("private %+v", req)
	}
	if p, _ := body["params"].(map[string]interface{}); p == nil || len(p) != 0 || body["sig"] == "" {
		t.Fatalf("empty params must stay an object: %s", req.Body)
	}
	if exg.nextID() >= exg.nextID() {
		t.Fatal("ids must grow")
	}
}

// Only lower case keys exist in the wire formats, so the case-insensitive Go decoder cannot mix fields up; this
// guards the tags against a future case-only collision.
func TestWireTagsAreCaseDistinct(t *testing.T) {
	for _, v := range []interface{}{TickerRsp{}, CandleRsp{}, TradeRsp{}, ValueRsp{}, BookRsp{}, wsBookDelta{}, OrderRsp{}, MyTradeRsp{}, PositionRsp{}} {
		var m map[string]interface{}
		raw, _ := json.Marshal(v)
		_ = json.Unmarshal(raw, &m)
		seen := map[string]string{}
		for k := range m {
			if prev, ok := seen[strings.ToLower(k)]; ok && prev != k {
				t.Errorf("%T: tags %s and %s differ only by case", v, prev, k)
			}
			seen[strings.ToLower(k)] = k
		}
	}
}
