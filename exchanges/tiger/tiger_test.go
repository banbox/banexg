package tiger

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var testdata = banexgtest.Fixture

func testKeyText(t *testing.T) string { return testdata(t, "test_key_pkcs8.pem") }

type recorded struct {
	Method string
	Biz    map[string]interface{}
	Fields map[string]string
	Header http.Header
}

type handler func(biz map[string]interface{}) (int, string)

func fixed(status int, body string) handler {
	return func(map[string]interface{}) (int, string) { return status, body }
}

// stubServer is a Tiger gateway: it verifies the request signature with the test key, records every call and
// answers by wire method. Method names missing in extra give code 1000.
func stubServer(t *testing.T, extra map[string]handler, opts map[string]interface{}) (*Tiger, *[]recorded) {
	t.Helper()
	block, _ := pem.Decode([]byte(testKeyText(t)))
	k8, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pub := &k8.(*rsa.PrivateKey).PublicKey
	var mu sync.Mutex
	var reqs []recorded
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		body := []byte(r.Body)
		fields := map[string]string{}
		if err := json.Unmarshal(body, &fields); err != nil || r.Method != "POST" || r.Path != "/gateway" {
			return banexgtest.Reply{400, "bad request"}
		}
		sign := fields["sign"]
		delete(fields, "sign")
		sig, _ := base64.StdEncoding.DecodeString(sign)
		sum := sha1.Sum([]byte(signContent(fields)))
		status, out := 200, `{"code":0,"message":"success","data":null}`
		if rsa.VerifyPKCS1v15(pub, crypto.SHA1, sum[:], sig) != nil {
			out = `{"code":1000,"message":"common param error(failed to verify signature, please make sure you use the correct rsa private key)"}`
		} else {
			var biz map[string]interface{}
			_ = json.Unmarshal([]byte(fields["biz_content"]), &biz)
			mu.Lock()
			reqs = append(reqs, recorded{fields["method"], biz, fields, r.Header})
			mu.Unlock()
			if h, ok := extra[fields["method"]]; ok {
				status, out = h(biz)
			} else if fields["method"] == MethodSymbolNames {
				name := "symbol_names_us.json"
				if biz["market"] == MktHK {
					name = "symbol_names_hk.json"
				}
				out = testdata(t, name)
			} else if fields["method"] == MethodAccounts {
				out = testdata(t, "accounts.json")
			} else {
				out = `{"code":1000,"message":"common param error(the current requested method does not support)"}`
			}
		}
		return banexgtest.Reply{status, out}
	})
	options := map[string]interface{}{banexg.OptApiKey: "20150001", banexg.OptApiSecret: testKeyText(t),
		banexg.OptUID: "20190101", banexg.OptProxy: "no", banexg.OptExchanges: []string{"XNYS", "XHKG"}}
	for k, v := range opts {
		options[k] = v
	}
	noLoad := options["noLoad"] != nil
	delete(options, "noLoad")
	exg, err_ := New(options)
	if err_ != nil {
		t.Fatal(err_)
	}
	exg.Hosts.Prod[HostApi] = srv.URL
	exg.RateLimit = 1
	if _, err_ = exg.LoadMarkets(false, nil); err_ != nil && !noLoad {
		t.Fatal(err_)
	}
	return exg, &reqs
}

func last(reqs *[]recorded) recorded { return (*reqs)[len(*reqs)-1] }

func callsOf(reqs *[]recorded, method string) []recorded {
	var res []recorded
	for _, r := range *reqs {
		if r.Method == method {
			res = append(res, r)
		}
	}
	return res
}

func wantCode(t *testing.T, err *errs.Error, code int) {
	t.Helper()
	if err == nil || err.Code != code {
		t.Fatalf("want error code %d, got %v", code, err)
	}
}

func TestMarketParsing(t *testing.T) {
	exg, _ := stubServer(t, nil, nil)
	if len(exg.Markets) != 6 {
		t.Fatalf("markets: %d", len(exg.Markets))
	}
	aapl, err := exg.GetMarket("AAPL.US")
	if err != nil {
		t.Fatal(err)
	}
	if aapl.ID != "AAPL" || aapl.Base != "AAPL" || aapl.Quote != "USD" || aapl.Asset != banexg.AssetStock || !aapl.Spot ||
		!aapl.Active || aapl.TimeZone != "America/New_York" || aapl.Sessions[0].Start != 570 || aapl.Sessions[0].End != 960 {
		t.Fatalf("aapl: %+v", aapl)
	}
	if aapl.NameIn(banexg.LangEn) != "Apple Inc." || len(aapl.Names) != 1 {
		t.Fatalf("aapl names: %v", aapl.Names)
	}
	dji, err := exg.GetMarket(".DJI.US")
	if err != nil || dji.Asset != banexg.AssetIndex || dji.Active || dji.ExgReal != "" || dji.CalendarMIC() != "XNYS" {
		t.Fatalf("index: %v %+v", err, dji)
	}
	tc, err := exg.GetMarket("0700.HK")
	if err != nil || tc.ID != "00700" || tc.Quote != "HKD" || tc.ExgReal != "XHKG" || len(tc.Sessions) != 2 || tc.TimeZone != "Asia/Hong_Kong" {
		t.Fatalf("0700.HK: %v %+v", err, tc)
	}
	parts, err := exg.PriceSymbolParts("0700.HK")
	if err != nil || parts != [4]string{"0700", "HKD", "HKD", ""} {
		t.Fatalf("price symbol: %v %v", err, parts)
	}
}

func TestMarketsBySymbols(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{MethodContracts: fixed(200, testdata(t, "contracts.json"))},
		map[string]interface{}{banexg.OptSymbols: []string{"0700.HK", "SPY.US"}})
	calls := callsOf(reqs, MethodContracts)
	if len(calls) != 2 || len(callsOf(reqs, MethodSymbolNames)) != 0 {
		t.Fatalf("calls: %d", len(calls))
	}
	got := map[string]bool{}
	for _, c := range calls {
		syms := c.Biz["symbols"].([]interface{})
		got[syms[0].(string)] = true
		if c.Biz["sec_type"] != "STK" || c.Biz["account"] != "20190101" {
			t.Fatalf("contracts biz: %v", c.Biz)
		}
	}
	if !got["00700"] || !got["SPY"] {
		t.Fatalf("symbols: %v", got)
	}
	tc, _ := exg.GetMarket("0700.HK")
	// amounts are shares; the board lot is LotSize and, without other rules, the minimum and step of buys
	if tc.Precision.Amount != 1 || tc.Stock.LotSize != 100 || tc.Limits.Amount.Min != 100 || tc.Rules == nil || tc.Rules.MinBuyQty != 100 ||
		tc.Rules.BuyQtyStep != 100 || tc.Precision.Price != 0.001 || tc.ExgReal != "XHKG" {
		t.Fatalf("0700.HK: %+v %+v %+v %+v", tc.Precision, tc.Stock, tc.Rules, tc.Limits)
	}
	spy, _ := exg.GetMarket("SPY.US")
	if spy.Asset != banexg.AssetETF || spy.ExgReal != "ARCX" || spy.Precision.Price != 0.0001 || spy.Info.Map()["fractional"] != true {
		t.Fatalf("spy: %+v", spy)
	}
	if !spy.Stock.Fractional || spy.Stock.LotSize != 1 || tc.Stock.Fractional || tc.Stock.LotSize != 100 {
		t.Fatalf("stock spec: %+v %+v", spy.Stock, tc.Stock)
	}
	// tickSizes of contracts.json: 00700 [0,0.25] 0.001 and [0.25,Infinity) 0.01; SPY [0,1] 0.0001 and [1,Infinity) 0.01
	if len(tc.Ticks) != 2 || tc.Ticks[0] != (banexg.PriceTick{Upto: 0.25, Tick: 0.001}) || tc.Ticks[1] != (banexg.PriceTick{Tick: 0.01}) {
		t.Fatalf("0700.HK ticks: %+v", tc.Ticks)
	}
	for _, c := range []struct {
		m       *banexg.Market
		in, out float64
	}{{tc, 0.2444, 0.244}, {tc, 0.25, 0.25}, {tc, 0.2549, 0.25}, {tc, 380.126, 380.13}, {spy, 0.5555, 0.5555}, {spy, 1.2349, 1.23}, {spy, 1, 1}} {
		if got, err := exg.PrecPrice(c.m, c.in); err != nil || got != c.out {
			t.Errorf("%s PrecPrice(%v) = %v %v, want %v", c.m.Symbol, c.in, got, err, c.out)
		}
	}
}

func TestSymbolMapping(t *testing.T) {
	cases := map[[2]string]string{
		{MktUS, "AAPL"}: "AAPL.US", {MktHK, "00700"}: "0700.HK", {MktHK, "80737"}: "80737.HK", {MktHK, "00005"}: "0005.HK",
		{MktCN, "600519"}: "600519.SH", {MktCN, "000001"}: "000001.SZ", {MktSG, "D05"}: "D05.SG", {MktUS, ".DJI"}: ".DJI.US",
	}
	for in, want := range cases {
		if got := stdSymbol(in[0], in[1]); got != want {
			t.Errorf("%v: %s want %s", in, got, want)
		}
	}
	if tigerID(MktHK, "0700") != "00700" || tigerID(MktUS, "AAPL") != "AAPL" || marketOfSymbol("600519.SH") != MktCN {
		t.Fatal("id mapping")
	}
}

func TestTickerAndBook(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{
		MethodBrief: fixed(200, testdata(t, "briefs.json")), MethodDepth: fixed(200, testdata(t, "depth.json")),
	}, nil)
	tk, err := exg.FetchTicker("AAPL.US", nil)
	if err != nil || tk.Symbol != "AAPL.US" || tk.Last != 227.18 || tk.Bid != 226.3 || tk.AskVolume != 363 ||
		tk.PreviousClose != 229.09 || tk.BaseVolume != 61806132 || tk.TimeStamp != 1754942400000 || tk.Status != "" {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	var halted Brief // status NORMAL of briefs.json is trading as usual; HALTED is a suspension
	halted.Status = "HALTED"
	if exg.parseBrief(&halted, nil).Status != banexg.StatusSuspended {
		t.Fatal("halted status")
	}
	if chg := tk.Change; chg > -1.909 || chg < -1.911 {
		t.Fatalf("change %v", chg)
	}
	c := last(reqs)
	if c.Fields["method"] != "quote_real_time" || c.Fields["version"] != "2.0" || c.Fields["sign_type"] != "RSA" ||
		c.Fields["tiger_id"] != "20150001" || c.Biz["symbols"].([]interface{})[0] != "AAPL" || c.Biz["lang"] != "en_US" {
		t.Fatalf("request: %+v", c)
	}
	price, err := banexgtest.PriceMap(exg, "AAPL.US", nil)
	if err != nil || price["AAPL.US"] != 227.18 {
		t.Fatalf("price: %v %v", err, price)
	}
	if _, err = exg.FetchTickers(nil, nil); err == nil {
		t.Fatal("symbols must be required")
	}
	book, err := exg.FetchOrderBook("AAPL.US", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := book.Asks.Level(0); p != 226.4 {
		t.Fatalf("best ask %v", p)
	}
	if p, _ := book.Bids.Level(0); p != 226.3 {
		t.Fatalf("best bid %v", p)
	}
	c = last(reqs)
	if c.Fields["method"] != "quote_depth" || c.Biz["market"] != "US" {
		t.Fatalf("depth request: %+v", c)
	}
}

func TestOHLCV(t *testing.T) {
	page := 0
	exg, reqs := stubServer(t, map[string]handler{MethodKline: func(biz map[string]interface{}) (int, string) {
		if biz["page_token"] == "tok2" {
			page = 2
			return 200, testdata(t, "kline_p2.json")
		}
		page = 1
		return 200, testdata(t, "kline_p1.json")
	}}, nil)
	ks, err := exg.FetchOHLCV("AAPL.US", "1d", 0, 10, nil)
	if err != nil || len(ks) != 2 || page != 1 {
		t.Fatalf("latest: %v %d page=%d", err, len(ks), page) // newest bars come in one request
	}
	c := last(reqs)
	if c.Biz["right"] != "nr" || c.Biz["period"] != "day" || c.Biz["begin_time"] != float64(-1) || c.Biz["limit"] != float64(10) {
		t.Fatalf("raw request: %v", c.Biz)
	}
	ks, err = exg.FetchOHLCV("AAPL.US", "1d", 1754366400000, 10, nil)
	if err != nil || len(ks) != 3 || page != 2 || ks[0].Time >= ks[2].Time || ks[2].Close != 220.03 || ks[0].Quote != 8987659000 {
		t.Fatalf("paged: %v %d", err, len(ks))
	}
	c = last(reqs)
	if c.Biz["page_token"] != "tok2" || c.Biz["begin_time"] != float64(1754366400000) || c.Biz["limit"] != float64(10) {
		t.Fatalf("page request: %v", c.Biz)
	}
	if ks, err = exg.FetchOHLCV("AAPL.US", "1d", 1754366400000, 2, nil); err != nil || len(ks) != 2 || ks[0].Time != 1754366400000 {
		t.Fatalf("since/limit: %v %v", err, ks)
	}
	if _, err = exg.FetchOHLCV("AAPL.US", "1d", 0, 5, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre}); err != nil {
		t.Fatal(err)
	}
	if last(reqs).Biz["right"] != "br" {
		t.Fatalf("adjust pre: %v", last(reqs).Biz)
	}
	_, err = exg.FetchOHLCV("AAPL.US", "1d", 0, 5, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPost})
	wantCode(t, err, errs.CodeNotSupport)
	_, err = exg.FetchOHLCV("AAPL.US", "7m", 0, 5, nil)
	wantCode(t, err, errs.CodeInvalidTimeFrame)
}

func TestSignedRequest(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{MethodBrief: fixed(200, testdata(t, "briefs.json"))},
		map[string]interface{}{banexg.OptToken: "hk-token", OptDeviceId: "dev-1"})
	if _, err := exg.FetchTicker("AAPL.US", nil); err != nil {
		t.Fatal(err) // the stub verifies the signature
	}
	c := last(reqs)
	if c.Header.Get("Authorization") != "hk-token" || c.Fields["device_id"] != "dev-1" || c.Fields["charset"] != "UTF-8" {
		t.Fatalf("headers/fields: %v %v", c.Header, c.Fields)
	}
	if _, err := time.Parse("2006-01-02 15:04:05", c.Fields["timestamp"]); err != nil {
		t.Fatalf("timestamp: %v", err)
	}
}

func TestWrongKeyRejected(t *testing.T) {
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(other)}))
	exg, _ := stubServer(t, nil, map[string]interface{}{banexg.OptApiSecret: pemText, "noLoad": true})
	_, err2 := exg.RequestData("t", MethodBrief, map[string]interface{}{"symbols": []string{"AAPL"}})
	wantCode(t, err2, errs.CodeSignFail)
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		method string
		code   int
	}{
		{200, `{"code":1000,"message":"common param error(failed to verify signature, please make sure you use the correct rsa private key)"}`, MethodBrief, errs.CodeSignFail},
		{200, `{"code":1000,"message":"common param error(failed to get developer information)"}`, MethodBrief, errs.CodeAccKeyError},
		{200, `{"code":1000,"message":"common param error(invalid symbols)"}`, MethodBrief, errs.CodeSymbolInvalid},
		{200, `{"code":1010,"message":"biz param error(field 'symbols' cannot be empty)"}`, MethodBrief, errs.CodeParamInvalid},
		{200, `{"code":4,"message":"access forbidden"}`, MethodBrief, errs.CodeForbidden},
		{200, `{"code":4000,"message":"permission denied"}`, MethodBrief, errs.CodeForbidden},
		{200, `{"code":2400,"message":"user token expired invalid"}`, MethodBrief, errs.CodeAccKeyError},
		{429, `{"code":5,"message":"rate limit error(current limiting interface:quote_real_time, up to 120 times per minute)"}`, MethodBrief, errs.CodeRateLimit},
		{200, `{"code":5,"message":"rate limit error"}`, MethodBrief, errs.CodeRateLimit},
		{200, `{"code":1200,"message":"prime account response error(BAD_REQUEST:Orders cannot be place at this moment)"}`, MethodPlaceOrder, errs.CodeMarketUnavailable},
		{200, `{"code":1200,"message":"prime account response error(exceeds your currently available position)"}`, MethodPlaceOrder, errs.CodeInsufficientFunds},
		{200, `{"code":1100,"message":"global account response error(TRADE DUPLICATE ORDER ID)"}`, MethodPlaceOrder, errs.CodeDuplicateRequest},
		{200, `{"code":1200,"message":"prime account response error(something else)"}`, MethodPlaceOrder, errs.CodeOrderRejected},
		{200, `{"code":1,"message":"server error"}`, MethodPlaceOrder, errs.CodeExecutionUnknown},
		{200, `{"code":1,"message":"server error"}`, MethodBrief, errs.CodeServerError},
	}
	for i, c := range cases {
		entry := api(c.method, 1, c.method == MethodPlaceOrder)
		var err *errs.Error
		if c.status == 200 {
			err = mapBodyError(entry, c.status, c.body)
		} else {
			err = mapApiError(entry, c.status, c.body)
		}
		if err == nil || err.Code != c.code {
			t.Errorf("case %d: want %d, got %v", i, c.code, err)
		}
	}
	if err := mapBodyError(api(MethodBrief, 1, false), 200, `{"code":0,"message":"success","data":[]}`); err != nil {
		t.Fatalf("success mapped to error: %v", err)
	}
	if err := mapApiError(api(MethodBrief, 1, false), 502, `<html>`); err != nil {
		t.Fatalf("plain http failure must fall through to the shared mapping: %v", err)
	}
}

func TestAccountResolution(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{
		MethodAssets:      fixed(200, testdata(t, "assets_global.json")),
		MethodPrimeAssets: fixed(200, testdata(t, "assets_prime.json")),
	}, map[string]interface{}{banexg.OptUID: ""})
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	// no UID: the first account (STANDARD) is used and its prime_assets method is chosen
	if len(callsOf(reqs, MethodPrimeAssets)) != 1 || last(reqs).Biz["account"] != "U1234567" {
		t.Fatalf("prime request: %+v", last(reqs))
	}
	if bal.Total["USD"] != 3000 || bal.Free["USD"] != 2500.5 || bal.Used["USD"] != 499.5 || bal.Total["HKD"] != 10000 || len(bal.Assets) != 2 || bal.Assets["USD"].Equity != 9000 || bal.Assets["HKD"].Equity != 0 {
		t.Fatalf("prime balance: %+v", bal)
	}
	bal, err = exg.FetchBalance(map[string]interface{}{ParamAccountID: "20190101"})
	if err != nil {
		t.Fatal(err)
	}
	if last(reqs).Method != MethodAssets || last(reqs).Biz["account"] != "20190101" {
		t.Fatalf("global request: %+v", last(reqs))
	}
	if bal.Total["USD"] != 10500.5 || bal.Free["USD"] != 4200.25 || bal.Info.Map()["account"] != "20190101" ||
		bal.Assets["USD"].Equity != 10500.5 || bal.Assets["USD"].BuyingPower != 8000 || bal.Assets["USD"].MarginFree != 4000 {
		t.Fatalf("global balance: %+v", bal)
	}
	if n := len(callsOf(reqs, MethodAccounts)); n != 1 {
		t.Fatalf("accounts must be cached, got %d calls", n)
	}
}

func TestPositions(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{MethodPositions: fixed(200, testdata(t, "positions.json"))}, nil)
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 2 {
		t.Fatalf("positions: %v %d", err, len(pos))
	}
	c := last(reqs)
	if c.Biz["sec_type"] != "STK" || c.Biz["account"] != "20190101" || c.Biz["market"] != "ALL" {
		t.Fatalf("request: %v", c.Biz)
	}
	nv := pos[0]
	if nv.Symbol != "NVDA.US" || nv.Contracts != 0.00773 || nv.Side != banexg.PosSideLong || nv.EntryPrice != 129.45 || nv.Percentage != 41.77 || nv.Currency != "USD" {
		t.Fatalf("nvda: %+v", nv)
	}
	tc := pos[1]
	if tc.Symbol != "0700.HK" || tc.Contracts != 200 || tc.Side != banexg.PosSideShort || tc.Notional != 82100 || tc.Currency != "HKD" {
		t.Fatalf("tencent: %+v", tc)
	}
	one, err := exg.FetchPositions([]string{"0700.HK"}, nil)
	if err != nil || len(one) != 1 {
		t.Fatalf("filter: %v %d", err, len(one))
	}
}

func TestOrderQueries(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{MethodOrders: func(biz map[string]interface{}) (int, string) {
		if biz["id"] != nil {
			return 200, testdata(t, "order_big_id.json")
		}
		if biz["page_token"] == "p2" {
			return 200, testdata(t, "orders_p2.json")
		}
		return 200, testdata(t, "orders_p1.json")
	}, MethodActiveOrder: fixed(200, testdata(t, "order_big_id.json"))}, nil)
	od, err := exg.FetchOrder("AAPL.US", "40130901147389953", nil)
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "40130901147389953" || od.Status != banexg.OdStatusPartFilled || od.Symbol != "AAPL.US" || od.Filled != 4 ||
		od.Remaining != 6 || od.Average != 180.25 || od.Price != 180.5 || od.Side != "buy" || od.Type != "limit" ||
		od.ClientOrderID != "my-mark" || od.Fee == nil || od.Fee.Cost != 1.5 || od.Timestamp != 1755073677000 {
		t.Fatalf("order: %+v", od)
	}
	body := last(reqs)
	if !strings.Contains(body.Fields["biz_content"], `"id":40130901147389953`) { // a JSON number above 2^53 stays exact
		t.Fatalf("id encoding: %s", body.Fields["biz_content"])
	}
	_, err = exg.FetchOrder("AAPL.US", "abc", nil)
	wantCode(t, err, errs.CodeParamInvalid)

	all, err := exg.FetchOrders("", 0, 0, nil)
	if err != nil || len(all) != 3 {
		t.Fatalf("orders: %v %d", err, len(all))
	}
	if all[0].ID != "100" || all[2].ID != "300" { // ascending by time, pages merged
		t.Fatalf("order: %v %v", all[0].ID, all[2].ID)
	}
	if all[0].Status != banexg.OdStatusRejected || all[0].Type != banexg.OdTypeTrailingStopMarket || all[1].Amount != 0.5 ||
		all[1].Status != banexg.OdStatusFilled || all[2].Status != banexg.OdStatusCanceled || all[2].Symbol != "0700.HK" ||
		all[2].Type != banexg.OdTypeStopLimit || all[2].TriggerPrice != 400 || all[2].Price != 399 {
		t.Fatalf("parsed: %+v %+v %+v", all[0], all[1], all[2])
	}
	if last(reqs).Biz["page_token"] != "p2" || last(reqs).Biz["limit"] != float64(100) {
		t.Fatalf("paging: %v", last(reqs).Biz)
	}
	if first := callsOf(reqs, MethodOrders)[1]; first.Biz["start_date"] == nil {
		t.Fatalf("default window: %v", first.Biz)
	}
	newest, err := exg.FetchOrders("", 0, 1, nil)
	if err != nil || len(newest) != 1 || newest[0].ID != "300" {
		t.Fatalf("limit without since keeps the newest: %v %v", err, newest)
	}
	open, err := exg.FetchOpenOrders("AAPL.US", 0, 0, nil)
	if err != nil || len(open) != 1 {
		t.Fatalf("open: %v %d", err, len(open))
	}
	if c := last(reqs); c.Method != MethodActiveOrder || c.Biz["symbol"] != "AAPL" || c.Biz["market"] != "US" {
		t.Fatalf("open request: %+v", c)
	}
}

func TestOrderSession(t *testing.T) {
	exg, _ := stubServer(t, nil, nil)
	yes, no := true, false
	for _, c := range []struct {
		mkt  string
		rth  *bool
		want string
	}{{"US", &yes, banexg.OrdSessionExt}, {"US", &no, ""}, {"US", nil, ""}, {"HK", &yes, ""}} { // HK auction orders carry outsideRth too
		if od := exg.parseOrder(&Order{Market: c.mkt, Symbol: "AAPL", OutsideRth: c.rth}, nil); od.Session != c.want {
			t.Errorf("%s %v: session %q", c.mkt, c.rth, od.Session)
		}
	}
}

func TestOrderStatus(t *testing.T) {
	cases := []struct {
		raw           string
		filled, total float64
		want          string
	}{
		{"Initial", 0, 1, banexg.OdStatusOpen}, {"PendingSubmit", 0, 1, banexg.OdStatusOpen}, {"Submitted", 0, 5, banexg.OdStatusOpen},
		{"Submitted", 2, 5, banexg.OdStatusPartFilled}, {"PartiallyFilled", 2, 5, banexg.OdStatusPartFilled},
		{"Filled", 5, 5, banexg.OdStatusFilled}, {"PendingCancel", 0, 5, banexg.OdStatusCanceling},
		{"Cancelled", 0, 5, banexg.OdStatusCanceled}, {"CANCELLED", 0, 5, banexg.OdStatusCanceled}, {"Inactive", 0, 5, banexg.OdStatusRejected},
		{"Invalid", 0, 5, banexg.OdStatusExpired}, {"5", 0, 5, banexg.OdStatusOpen}, {"6", 5, 5, banexg.OdStatusFilled}, {"4", 0, 5, banexg.OdStatusCanceled},
		{"7", 0, 5, banexg.OdStatusRejected}, {"-2", 0, 5, banexg.OdStatusExpired}, {"3", 0, 5, banexg.OdStatusCanceling},
	}
	for _, c := range cases {
		if got := orderStatus(c.raw, c.filled, c.total); got != c.want {
			t.Errorf("%s: %s want %s", c.raw, got, c.want)
		}
	}
}

func TestCreateOrder(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{
		MethodOrderNo:    fixed(200, `{"code":0,"message":"success","data":{"orderId":77}}`),
		MethodPlaceOrder: fixed(200, `{"code":0,"message":"success","data":"{\"id\":40130901147389953,\"orderId\":77}"}`),
	}, nil)
	od, err := exg.CreateOrder("AAPL.US", "limit", "buy", 10, 180.5, map[string]interface{}{
		banexg.ParamClientOrderId: "my-mark", banexg.ParamSession: banexg.OrdSessionExt, banexg.ParamTimeInForce: "gtc"})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "40130901147389953" || od.Status != banexg.OdStatusOpen || od.Symbol != "AAPL.US" || od.ClientOrderID != "my-mark" ||
		od.Price != 180.5 || od.Amount != 10 || od.Type != "limit" {
		t.Fatalf("order: %+v", od)
	}
	if reqs0 := callsOf(reqs, MethodOrderNo); len(reqs0) != 1 || reqs0[0].Biz["account"] != "20190101" {
		t.Fatalf("order_no: %+v", reqs0)
	}
	b := last(reqs).Biz
	want := map[string]interface{}{"account": "20190101", "order_id": float64(77), "symbol": "AAPL", "currency": "USD", "sec_type": "STK",
		"action": "BUY", "order_type": "LMT", "total_quantity": float64(10), "limit_price": 180.5, "time_in_force": "GTC",
		"outside_rth": true, "trading_session_type": "PRE_RTH_POST", "user_mark": "my-mark"}
	for k, v := range want {
		if b[k] != v {
			t.Errorf("%s: %v want %v", k, b[k], v)
		}
	}
	if len(b) != len(want)+1 { // + lang
		t.Errorf("unexpected fields: %v", b)
	}
	if last(reqs).Fields["method"] != "place_order" {
		t.Fatal("method")
	}
}

func TestOrderRules(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{
		MethodOrderNo:    fixed(200, `{"code":0,"data":{"orderId":5}}`),
		MethodPlaceOrder: fixed(200, `{"code":0,"data":{"id":9}}`),
	}, nil)
	place := func(sym, typ, side string, amount, price float64, params map[string]interface{}) map[string]interface{} {
		t.Helper()
		if _, err := exg.CreateOrder(sym, typ, side, amount, price, params); err != nil {
			t.Fatalf("%s %s: %v", sym, typ, err)
		}
		return last(reqs).Biz
	}
	// fractional shares: integer quantity with a decimal scale
	b := place("AAPL.US", "market", "buy", 0.25, 0, nil)
	if b["total_quantity"] != float64(25) || b["total_quantity_scale"] != float64(2) || b["order_type"] != "MKT" || b["time_in_force"] != "DAY" {
		t.Fatalf("fractional: %v", b)
	}
	if b = place("AAPL.US", "market", "buy", 0, 0, map[string]interface{}{banexg.ParamCost: 100.5}); b["cash_amount"] != 100.5 || b["total_quantity"] != nil {
		t.Fatalf("cash amount: %v", b)
	}
	b = place("0700.HK", "stop_limit", "sell", 200, 399, map[string]interface{}{banexg.ParamTriggerPrice: 400.2})
	if b["symbol"] != "00700" || b["currency"] != "HKD" || b["order_type"] != "STP_LMT" || b["aux_price"] != 400.2 || b["limit_price"] != float64(399) {
		t.Fatalf("stop limit: %v", b)
	}
	if b = place("AAPL.US", "stop_market", "sell", 3, 150, nil); b["order_type"] != "STP" || b["aux_price"] != float64(150) || b["limit_price"] != nil {
		t.Fatalf("stop: %v", b)
	}
	if b = place("AAPL.US", "trailing_stop_market", "sell", 3, 0, map[string]interface{}{banexg.ParamCallbackRate: 2.5}); b["order_type"] != "TRAIL" || b["trailing_percent"] != 2.5 {
		t.Fatalf("trail percent: %v", b)
	}
	if b = place("AAPL.US", "trailing_stop_market", "sell", 3, 0, map[string]interface{}{banexg.ParamTrailingDistance: 1.5}); b["aux_price"] != 1.5 || b["trailing_percent"] != nil {
		t.Fatalf("trail amount: %v", b)
	}
	b = place("AAPL.US", "limit", "buy", 1, 10, map[string]interface{}{banexg.ParamGoodTillDate: int64(1760000000000), banexg.ParamSession: banexg.OrdSessionAll})
	if b["time_in_force"] != "GTD" || b["expire_time"] != float64(1760000000000) || b["trading_session_type"] != "FULL" || b["outside_rth"] != true {
		t.Fatalf("gtd: %v", b)
	}
	if b = place("0700.HK", "at_auction_limit", "buy", 100, 400, nil); b["order_type"] != "AL" || b["outside_rth"] != true {
		t.Fatalf("auction: %v", b)
	}
	if b = place("AAPL.US", "limit", "buy", 1, 10, map[string]interface{}{banexg.ParamSession: banexg.OrdSessionNight}); b["trading_session_type"] != "OVERNIGHT" || b["outside_rth"] != nil {
		t.Fatalf("night: %v", b)
	}
	if _, err := exg.CreateOrder("0700.HK", "limit", "buy", 100, 400, map[string]interface{}{banexg.ParamSession: banexg.OrdSessionExt}); err == nil {
		t.Error("HK order sessions must be rejected")
	}
	// rejected locally: nothing is sent
	n := len(*reqs)
	bad := []struct {
		typ    string
		amount float64
		price  float64
		params map[string]interface{}
		code   int
	}{
		{"limit", 1, 0, nil, errs.CodeParamRequired},
		{"limit", 0, 10, nil, errs.CodeParamInvalid},
		{"iceberg", 1, 10, nil, errs.CodeNotSupport},
		{"limit", 1, 10, map[string]interface{}{banexg.ParamPostOnly: true}, errs.CodeNotSupport},
		{"limit", 1, 10, map[string]interface{}{banexg.ParamReduceOnly: true}, errs.CodeNotSupport},
		{"limit", 1, 10, map[string]interface{}{banexg.ParamTimeInForce: "ioc"}, errs.CodeNotSupport},
		{"limit", 1, 10, map[string]interface{}{banexg.ParamTimeInForce: "gtd"}, errs.CodeParamRequired},
		{"limit", 1, 10, map[string]interface{}{banexg.ParamStopLossPrice: 9.0}, errs.CodeNotSupport},
		{"stop_limit", 1, 10, nil, errs.CodeParamRequired},
		{"trailing_stop_market", 1, 0, nil, errs.CodeParamRequired},
		{"limit", 1.123456789, 10, nil, errs.CodeParamInvalid},
	}
	for i, c := range bad {
		_, err := exg.CreateOrder("AAPL.US", c.typ, "buy", c.amount, c.price, c.params)
		if err == nil || err.Code != c.code {
			t.Errorf("case %d: want %d, got %v", i, c.code, err)
		}
	}
	if _, err := exg.CreateOrder("AAPL.US", "limit", "hold", 1, 10, nil); err == nil {
		t.Error("invalid side accepted")
	}
	if len(*reqs) != n {
		t.Fatalf("invalid orders were sent: %d new requests", len(*reqs)-n)
	}
}

func TestEditAndCancel(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{
		MethodOrders:      fixed(200, testdata(t, "order_big_id.json")),
		MethodModifyOrder: fixed(200, `{"code":0,"data":{"id":40130901147389953}}`),
		MethodCancelOrder: fixed(200, `{"code":0,"data":{"id":40130901147389953}}`),
	}, nil)
	od, err := exg.EditOrder("AAPL.US", "40130901147389953", "buy", 12, 181, nil)
	if err != nil {
		t.Fatal(err)
	}
	if od.Amount != 12 || od.Price != 181 || od.ID != "40130901147389953" {
		t.Fatalf("edit result: %+v", od)
	}
	body := last(reqs)
	if body.Fields["method"] != "modify_order" {
		t.Fatal("method")
	}
	b := body.Biz
	if b["total_quantity"] != float64(12) || b["limit_price"] != float64(181) || b["order_type"] != "LMT" || b["action"] != "BUY" ||
		b["account"] != "20190101" || b["symbol"] != "AAPL" || b["order_id"] != float64(1234) || b["time_in_force"] != "DAY" || b["outside_rth"] != false {
		t.Fatalf("modify body: %v", b)
	}
	if !strings.Contains(body.Fields["biz_content"], `"id":40130901147389953`) {
		t.Fatalf("id: %s", body.Fields["biz_content"])
	}
	_, err = exg.EditOrder("AAPL.US", "40130901147389953", "buy", 0, 0, nil)
	wantCode(t, err, errs.CodeParamRequired)

	co, err := exg.CancelOrder("40130901147389953", "AAPL.US", nil)
	if err != nil || co.Status != banexg.OdStatusCanceling {
		t.Fatalf("cancel: %v %+v", err, co)
	}
	if c := last(reqs); c.Fields["method"] != "cancel_order" || c.Biz["account"] != "20190101" || !strings.Contains(c.Fields["biz_content"], `"id":40130901147389953`) {
		t.Fatalf("cancel request: %+v", c)
	}
	_, err = exg.CancelOrder("x", "AAPL.US", nil)
	wantCode(t, err, errs.CodeParamInvalid)
}

func TestCalendar(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{MethodCalendar: fixed(200, testdata(t, "calendar.json"))}, nil)
	start := time.Date(2025, 8, 14, 12, 0, 0, 0, time.UTC).UnixMilli()
	end := time.Date(2025, 8, 17, 12, 0, 0, 0, time.UTC).UnixMilli()
	days, err := exg.FetchCalendar("AAPL.US", start, end, nil)
	if err != nil || len(days) != 2 {
		t.Fatalf("calendar: %v %d", err, len(days))
	}
	c := last(reqs)
	if c.Biz["market"] != "US" || c.Biz["begin_date"] != "2025-08-14" || c.Biz["end_date"] != "2025-08-18" {
		t.Fatalf("request: %v", c.Biz)
	}
	open := time.Date(2025, 8, 14, 9, 30, 0, 0, time.FixedZone("EDT", -4*3600)).UnixMilli()
	s := days[0].Sessions[0]
	if days[0].Date != "2025-08-14" || len(days[0].Sessions) != 1 || s.Kind != banexg.SessionRegular || s.Start != open || s.End != open+390*60000 {
		t.Fatalf("day: %+v %+v", days[0], s)
	}
	hk, err := exg.FetchCalendar("XHKG", start, end, nil)
	if err != nil || len(hk) != 2 || len(hk[0].Sessions) != 2 || last(reqs).Biz["market"] != "HK" {
		t.Fatalf("hk: %v %v", err, hk)
	}
}

func TestCorpActions(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{MethodCorpAction: func(biz map[string]interface{}) (int, string) {
		if biz["action_type"] == "split" {
			return 200, testdata(t, "corp_split.json")
		}
		return 200, testdata(t, "corp_dividend.json")
	}}, nil)
	acts, err := exg.FetchCorpActions("UVXY.US", 0, 0, nil)
	if err != nil || len(acts) != 2 {
		t.Fatalf("actions: %v %d", err, len(acts))
	}
	ny, _ := time.LoadLocation("America/New_York")
	split, div := acts[1], acts[0] // ascending by ex-date: the dividend (Feb) comes first
	if split.Type != banexg.CorpSplit || split.Ratio != 0.2 || split.ExTime != time.Date(2024, 4, 11, 0, 0, 0, 0, ny).UnixMilli() || split.Symbol != "UVXY.US" {
		t.Fatalf("split: %+v", split)
	}
	if div.Type != banexg.CorpDividend || div.Cash != 0.24 || div.Currency != "USD" || div.ExTime != time.Date(2024, 2, 9, 0, 0, 0, 0, ny).UnixMilli() ||
		div.PayTime != time.Date(2024, 2, 15, 0, 0, 0, 0, ny).UnixMilli() {
		t.Fatalf("dividend: %+v", div)
	}
	if c := last(reqs); c.Biz["symbols"].([]interface{})[0] != "UVXY" || c.Biz["market"] != "US" || c.Biz["begin_date"] == nil {
		t.Fatalf("request: %v", c.Biz)
	}
	only, err := exg.FetchCorpActions("UVXY.US", time.Date(2024, 3, 1, 0, 0, 0, 0, ny).UnixMilli(), 0, nil)
	if err != nil || len(only) != 1 || only[0].Type != banexg.CorpSplit {
		t.Fatalf("since filter: %v %v", err, only)
	}
}

func TestGrabQuote(t *testing.T) {
	exg, reqs := stubServer(t, map[string]handler{
		MethodBrief: fixed(200, testdata(t, "briefs.json")), MethodGrabQuote: fixed(200, `{"code":0,"data":[{"market":"US","status":"Authorized"}]}`),
	}, map[string]interface{}{OptGrabQuote: true})
	for i := 0; i < 2; i++ {
		if _, err := exg.FetchTicker("AAPL.US", nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(callsOf(reqs, MethodGrabQuote)); n != 1 {
		t.Fatalf("grab_quote_permission calls: %d", n)
	}
	off, offReqs := stubServer(t, map[string]handler{MethodBrief: fixed(200, testdata(t, "briefs.json"))}, nil)
	if _, err := off.FetchTicker("AAPL.US", nil); err != nil || len(callsOf(offReqs, MethodGrabQuote)) != 0 {
		t.Fatalf("grab is opt-in: %v", err)
	}
}

func TestQuantity(t *testing.T) {
	for _, c := range []struct {
		in    float64
		q     int64
		scale int
	}{{773, 773, 0}, {0.5, 5, 1}, {1.25, 125, 2}, {0.00773, 773, 5}, {100.1, 1001, 1}} {
		q, s, err := splitQty(c.in)
		if err != nil || q != c.q || s != c.scale {
			t.Errorf("%v: %d %d %v", c.in, q, s, err)
		}
		if got := joinQty(float64Num(q), float64Num(int64(s))); got != c.in {
			t.Errorf("join %v: %v", c.in, got)
		}
	}
}

func TestTickAndSessionParams(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptExchanges: []string{"XSHE", "XNAS"}})
	if err != nil {
		t.Fatal(err)
	}
	if exg.MarketsKey != "CN,US|https://openapi.tigerfintech.com" {
		t.Fatalf("markets key: %s", exg.MarketsKey)
	}
	m := parseContract(&Contract{Symbol: "00700", Market: MktHK, TickSizes: []TickSize{{Begin: "0", TickSize: 0.01}, {Begin: "100", TickSize: 0.2}}})
	body, err := orderBody(exg, m, banexg.OdTypeLimit, "buy", 100, 300.07, map[string]interface{}{})
	if err != nil || body["limit_price"] != 300.0 {
		t.Fatalf("tick: %v %v", err, body["limit_price"])
	}
	// a market listed without contract details keeps the price: its tick is a guess
	body, err = orderBody(exg, newMarket(MktUS, "PENNY", ""), banexg.OdTypeLimit, "buy", 1, 0.1234, map[string]interface{}{})
	if err != nil || body["limit_price"] != 0.1234 {
		t.Fatalf("listed market: %v %v", err, body["limit_price"])
	}
	args := map[string]interface{}{banexg.ParamSession: banexg.SessionPost}
	if err := setTradeSession(args); err != nil || args["trade_session"] != "AfterHours" {
		t.Fatalf("session: %v %v", err, args)
	}
	wantCode(t, setTradeSession(map[string]interface{}{banexg.ParamSession: banexg.OrdSessionExt}), errs.CodeNotSupport)
	_, err = New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptExchanges: []string{"XLON"}})
	wantCode(t, err, errs.CodeParamInvalid)
}

func TestCalendarContract(t *testing.T) {
	exg, _ := stubServer(t, map[string]handler{MethodCalendar: fixed(200, testdata(t, "calendar.json"))}, nil)
	if _, err := exg.FetchCalendar("XLON", 1, 2, nil); err == nil || err.Code != errs.CodeUnsupportMarket {
		t.Fatalf("an unknown market must not be answered as US: %v", err)
	}
	if _, err := exg.FetchCalendar("VOD.GB", 1, 2, nil); err == nil {
		t.Fatal("an unknown symbol suffix must fail")
	}
	ref := banexg.MicOf("XHKG")
	rows := []CalendarDay{{Date: "2025-12-24", Type: "EARLY_CLOSE"}, {Date: "2025-12-23", Type: "TRADING"}, {Date: "2025-12-23", Type: "TRADING"},
		{Date: "2025-12-25", Type: "NON_TRADING"}, {Date: "2025-12-29", Type: "TRADING"}}
	days, err := calendarDays(rows, ref, banexg.CalendarSpan{From: "2025-12-01", To: "2025-12-26"})
	if err != nil || len(days) != 2 || days[0].Date != "2025-12-23" || days[0].HalfDay || !days[1].HalfDay || len(days[0].Sessions) != 2 {
		t.Fatalf("days: %v %+v", err, days)
	}
	if err = banexg.CheckCalendar(days, ref.Loc()); err != nil {
		t.Fatal(err)
	}
}

func TestContractRules(t *testing.T) {
	yes := true
	c := &Contract{Symbol: "AAPL", Market: MktUS, PrimaryExchange: "NASDAQ", LotSize: 1, Shortable: true, Marginable: &yes,
		LongInitialMargin: 0.3, LongMaintenanceMargin: 0.25, ShortInitialMargin: 0.4, ShortMaintenanceMargin: 0.35}
	m := parseContract(c)
	if m.Rules == nil || m.Rules.ShortSell != banexg.TriYes || m.MarginRate != 0.3 || m.MarginSpec == nil ||
		*m.MarginSpec != (banexg.MarginSpec{InitLong: 0.3, InitShort: 0.4, MaintLong: 0.25, MaintShort: 0.35, Source: banexg.MarginSourceAccount}) {
		t.Fatalf("rules %+v margin %+v", m.Rules, m.MarginSpec)
	}
	plain := parseContract(&Contract{Symbol: "688981", Market: MktCN, LotSize: 200})
	if plain.Rules != nil || plain.MarginSpec != nil || plain.Stock.Board != banexg.BoardSTAR {
		t.Fatalf("absent fields stay unknown: %+v %+v %+v", plain.Rules, plain.MarginSpec, plain.Stock)
	}
	if no := parseContract(&Contract{Symbol: "00700", Market: MktHK, Shortable: float64(0)}); no.Rules.ShortSell != banexg.TriNo {
		t.Fatalf("shortable 0: %+v", no.Rules)
	}
}
