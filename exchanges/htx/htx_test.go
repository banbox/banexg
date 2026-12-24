package htx

import (
	"math"
	"net/url"
	"strings"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	spotSymbolsJSON = `{"status":"ok","data":[
	 {"symbol":"btcusdt","state":"online","bc":"btc","qc":"usdt","pp":2,"ap":6,"minoa":0.00001,"maxoa":1000,"minov":1,"lominoa":0.00001,"lomaxoa":1000},
	 {"symbol":"oldusdt","state":"offline","bc":"old","qc":"usdt","pp":4,"ap":2,"minoa":1,"maxoa":100,"minov":5}]}`
	linContractsJSON = `{"status":"ok","data":[
	 {"symbol":"BTC","contract_code":"BTC-USDT","contract_size":0.001,"price_tick":0.1,"contract_status":1,"create_date":"20201021","contract_type":"swap","business_type":"swap"},
	 {"symbol":"BTC","contract_code":"BTC-USDT-250627","contract_size":0.001,"price_tick":0.1,"contract_status":1,"create_date":"20250101","contract_type":"this_week"}]}`
	accountsJSON = `{"status":"ok","data":[{"id":100009,"type":"margin","state":"working"},{"id":100010,"type":"spot","state":"working"}]}`
)

type recorded = banexgtest.Req

// stubServer serves market lists plus the given "METHOD /path" responses and records every request.
func stubServer(t *testing.T, extra map[string]string) (*HTX, *[]recorded) {
	t.Helper()
	return stubServerOpts(t, extra, nil)
}

// stubServerOpts is stubServer with extra exchange options (e.g. CareMarkets).
func stubServerOpts(t *testing.T, extra map[string]string, opts map[string]interface{}) (*HTX, *[]recorded) {
	t.Helper()
	routes := banexgtest.Routes{"GET /v1/settings/common/market-symbols": banexgtest.OK(spotSymbolsJSON),
		"GET /linear-swap-api/v1/swap_contract_info": banexgtest.OK(linContractsJSON), "GET /v1/account/accounts": banexgtest.OK(accountsJSON)}
	for k, v := range extra {
		routes[k] = banexgtest.OK(v)
	}
	// HTX reports errors with HTTP 200
	srv := banexgtest.NewStub(t, banexgtest.Table("", banexgtest.OK(`{"status":"error","err-code":"invalid-parameter","err-msg":"no stub"}`), routes))
	options := map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret"}
	for k, v := range opts {
		options[k] = v
	}
	exg, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostSpot], exg.Hosts.Prod[HostLinear] = srv.URL, srv.URL
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, srv.Log()
}

func lastReq(reqs *[]recorded, method, path string) recorded {
	for i := len(*reqs) - 1; i >= 0; i-- {
		if r := (*reqs)[i]; r.Method == method && r.Path == path {
			return r
		}
	}
	return recorded{}
}

// TestSignVector checks the signature against an independent HMAC-SHA256/base64 computation of the documented
// sign string "GET\napi.huobi.pro\n/v1/order/orders\n<sorted percent-encoded query>".
func TestSignVector(t *testing.T) {
	params := authParams("e2xxxxxx-99xxxxxx-84xxxxxx-7xxxx", "2017-05-11T15:19:30")
	params["order-id"] = "1234567890"
	query := sortedQuery(params)
	want := "AccessKeyId=e2xxxxxx-99xxxxxx-84xxxxxx-7xxxx&SignatureMethod=HmacSHA256&SignatureVersion=2&Timestamp=2017-05-11T15%3A19%3A30&order-id=1234567890"
	if query != want {
		t.Fatalf("query %s", query)
	}
	sig, err := signQuery("b0xxxxxx-c6xxxxxx-94xxxxxx-dxxxx", "GET", "api.huobi.pro", "/v1/order/orders", query)
	if err != nil || sig != "Nmd8AU8uAe0mkFpxNbiava0aeZzBEtYjCdie1ZYZjoM=" {
		t.Fatalf("sig %q %v", sig, err)
	}
}

// TestSignOfficialVector uses the vector of the official huobi_Golang SDK (internal/requestbuilder/signer_test.go).
func TestSignOfficialVector(t *testing.T) {
	sig, err := signQuery("secret", "GET", "api.huobi.pro", "/v1/account/history", "account-id=1&currency=btcusdt")
	if err != nil || sig != "HUP3n78npIuTzVKyjEOrPictRKEUTRoYs7Ld5y38hmA=" {
		t.Fatalf("sig %q %v", sig, err)
	}
}

func TestMarkets(t *testing.T) {
	exg, _ := stubServer(t, nil)
	spot, err := exg.GetMarket("BTC/USDT")
	if err != nil || spot.ID != "btcusdt" || !spot.Active || spot.Precision.Price != 2 || spot.Precision.Amount != 6 {
		t.Fatalf("spot %+v %v", spot, err)
	}
	if old, _ := exg.GetMarket("OLD/USDT"); old == nil || old.Active {
		t.Fatalf("offline symbol must be inactive: %+v", old)
	}
	lin, err := exg.GetMarket("BTC/USDT:USDT")
	if err != nil || lin.ID != "BTC-USDT" || !lin.Linear || lin.ContractSize != 0.001 || lin.Precision.Price != 0.1 {
		t.Fatalf("linear %+v %v", lin, err)
	}
	if _, err = exg.GetMarket("BTC/USDT:USDT-250627"); err == nil {
		t.Fatal("delivery contracts must be skipped")
	}
}

func TestSignedRequestShape(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{
		"POST /v1/order/orders/place": `{"status":"ok","data":"359548417862784"}`,
		"POST /v5/trade/order":        `{"code":200,"message":"Success","data":{"order_id":"1329503956647878656","client_order_id":"77"}}`,
	})
	od, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 0.0123456789, 50000.123,
		map[string]interface{}{banexg.ParamClientOrderId: "abc"})
	if err != nil || od.ID != "359548417862784" || od.Status != banexg.OdStatusOpen {
		t.Fatalf("spot order %+v %v", od, err)
	}
	r := lastReq(reqs, "POST", "/v1/order/orders/place")
	q, _ := url.ParseQuery(r.Query)
	if q.Get("Signature") == "" || q.Get("AccessKeyId") != "key" || q.Get("SignatureVersion") != "2" || q.Has("symbol") {
		t.Fatalf("post must sign only auth params: %s", r.Query)
	}
	for _, want := range []string{`"account-id":"100010"`, `"symbol":"btcusdt"`, `"type":"buy-limit"`, `"amount":"0.012345"`, `"price":"50000.12"`, `"client-order-id":"abc"`} {
		if !strings.Contains(strings.ReplaceAll(r.Body, " ", ""), want) {
			t.Fatalf("body lacks %s: %s", want, r.Body)
		}
	}
	od, err = exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, banexg.OdSideSell, 0.0105, 50000, map[string]interface{}{
		banexg.ParamPostOnly: true, banexg.ParamReduceOnly: true, banexg.ParamClientOrderId: "77", banexg.ParamPositionSide: "long"})
	if err != nil || od.ID != "1329503956647878656" {
		t.Fatalf("linear order %+v %v", od, err)
	}
	r = lastReq(reqs, "POST", "/v5/trade/order")
	for _, want := range []string{`"contract_code":"BTC-USDT"`, `"margin_mode":"cross"`, `"type":"post_only"`, `"volume":"10"`, `"reduce_only":1`, `"client_order_id":"77"`, `"position_side":"long"`} {
		if !strings.Contains(strings.ReplaceAll(r.Body, " ", ""), want) {
			t.Fatalf("body lacks %s: %s", want, r.Body)
		}
	}
	if _, err = exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 0.01, 1, map[string]interface{}{banexg.ParamClientOrderId: "x"}); err == nil {
		t.Fatal("non numeric contract client id must be rejected")
	}
}

func TestErrorMapping(t *testing.T) {
	exg, _ := stubServer(t, map[string]string{
		"GET /v1/order/orders/123":    `{"status":"error","err-code":"order-accountbalance-error","err-msg":"insufficient"}`,
		"GET /v5/trade/order":         `{"code":1017,"message":"Order doesn't exist.","data":null}`,
		"POST /v5/trade/cancel_order": `{"code":1071,"message":"Repeated cancellation.","data":null}`,
	})
	_, err := exg.FetchOrder("BTC/USDT", "123", nil)
	if err == nil || err.Code != errs.CodeInsufficientFunds {
		t.Fatalf("spot error %v", err)
	}
	_, err = exg.FetchOrder("BTC/USDT:USDT", "9", nil)
	if err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("linear error %v", err)
	}
	_, err = exg.CancelOrder("9", "BTC/USDT:USDT", nil)
	if err == nil || err.Code != errs.CodeOrderNotCancelable {
		t.Fatalf("cancel error %v", err)
	}
}

func TestOrderParsing(t *testing.T) {
	exg, _ := stubServer(t, map[string]string{
		"GET /v1/order/orders/357632718898331": `{"status":"ok","data":{"id":357632718898331,"symbol":"btcusdt","client-order-id":"c1","type":"buy-limit-maker",
		  "state":"partial-canceled","price":"50000","amount":"0.2","filled-amount":"0.1","filled-cash-amount":"5000","filled-fees":"0.0001","created-at":1700000000000,"canceled-at":1700000005000}}`,
		"GET /v5/trade/order": `{"code":200,"message":"Success","data":{"order_id":"1331","client_order_id":"5","contract_code":"BTC-USDT","side":"sell","position_side":"both",
		  "type":"post_only","price":"60000","volume":"10","state":3,"time_in_force":"gtc","reduce_only":"true","trade_avg_price":"60010","trade_volume":"4","trade_turnover":"240.04",
		  "fee_currency":"USDT","fee":"0.12","created_time":"1737430710575","updated_time":"1737455579520"}}`,
	})
	od, err := exg.FetchOrder("BTC/USDT", "357632718898331", nil)
	if err != nil || od.ID != "357632718898331" || od.Side != "buy" || od.Status != banexg.OdStatusCanceled || !od.PostOnly ||
		od.Filled != 0.1 || od.Average != 50000 || od.Fee.Currency != "BTC" || od.LastUpdateTimestamp != 1700000005000 {
		t.Fatalf("spot %+v %v", od, err)
	}
	od, err = exg.FetchOrder("BTC/USDT:USDT", "1331", nil)
	if err != nil || od.Status != banexg.OdStatusOpen || !near(od.Amount, 0.01) || !near(od.Filled, 0.004) || !od.PostOnly || !od.ReduceOnly ||
		od.Type != banexg.OdTypeLimit || od.Average != 60010 || od.Timestamp != 1737430710575 || od.Fee.Cost != 0.12 || od.PositionSide != banexg.PosSideBoth {
		t.Fatalf("linear %+v %v", od, err)
	}
}

func TestStatusMaps(t *testing.T) {
	for in, want := range map[string]string{"1": "open", "3": "open", "4": "part_filled", "5": "canceled", "6": "filled", "7": "canceled",
		"new": "open", "partially_filled": "part_filled", "partially_canceled": "canceled", "rejected": "rejected"} {
		if got := linStatus(in); got != want {
			t.Fatalf("lin %s -> %s", in, got)
		}
	}
	for in, want := range map[string]string{"submitted": "open", "partial-filled": "part_filled", "partial-canceled": "canceled", "canceling": "canceling"} {
		if got := spotStatus(in); got != want {
			t.Fatalf("spot %s -> %s", in, got)
		}
	}
}

func TestBalancesAndPositions(t *testing.T) {
	exg, _ := stubServer(t, map[string]string{
		"GET /v1/account/accounts/100010/balance": `{"status":"ok","data":{"list":[{"currency":"usdt","type":"trade","balance":"90"},{"currency":"usdt","type":"frozen","balance":"10"},{"currency":"btc","type":"trade","balance":"0"}]}}`,
		"GET /v5/account/balance":                 `{"code":200,"data":{"details":[{"currency":"USDT","equity":"100","available":"80","isolated_equity":"5","profit_unreal":"1.5","isolated_profit_unreal":"0.5"}]}}`,
		"GET /v5/trade/position/opens": `{"code":200,"data":[{"contract_code":"BTC-USDT","position_side":"both","direction":"sell","margin_mode":"cross","open_avg_price":"60000",
		  "volume":"20","lever_rate":5,"initial_margin":"10","margin":"10","profit_unreal":"-2","mark_price":"60100","liquidation_price":"70000","updated_time":1740451087505}]}`,
	})
	b, err := exg.FetchBalance(nil)
	if err != nil || b.Free["USDT"] != 90 || b.Used["USDT"] != 10 || b.Total["USDT"] != 100 || b.Assets["BTC"] != nil {
		t.Fatalf("spot balance %+v %v", b, err)
	}
	b, err = exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || b.Free["USDT"] != 80 || b.Total["USDT"] != 105 || b.Assets["USDT"].UPol != 2 {
		t.Fatalf("linear balance %+v %v", b, err)
	}
	pos, err := exg.FetchPositions(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || len(pos) != 1 {
		t.Fatalf("positions %v %v", pos, err)
	}
	p := pos[0]
	if p.Symbol != "BTC/USDT:USDT" || p.Side != banexg.PosSideShort || !near(p.Contracts, 0.02) || p.ContractSize != 0.001 || p.Leverage != 5 ||
		!near(p.Notional, 20*0.001*60100) || p.Hedged || p.Isolated {
		t.Fatalf("position %+v", p)
	}
}

func TestMarketData(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{
		"GET /market/tickers":                               `{"status":"ok","ts":1700000000123,"data":[{"symbol":"btcusdt","open":100,"high":120,"low":90,"close":110,"amount":5,"vol":550,"bid":109,"bidSize":1,"ask":111,"askSize":2}]}`,
		"GET /v2/linear-swap-ex/market/detail/batch_merged": `{"status":"ok","ticks":[{"contract_code":"BTC-USDT","ts":1796701849843,"ask":[47065.1,661],"bid":[47065,3836],"open":"100","close":"110","low":"90","high":"120","amount":"12.5","vol":"1250"}]}`,
		"GET /market/history/kline":                         `{"status":"ok","data":[{"id":1700000120,"open":2,"close":3,"low":1,"high":4,"amount":5,"vol":15,"count":2},{"id":1700000060,"open":1,"close":2,"low":1,"high":3,"amount":4,"vol":8,"count":1}]}`,
		"GET /linear-swap-ex/market/depth":                  `{"status":"ok","tick":{"ts":1700000000000,"version":7,"bids":[[100,10],[99,5]],"asks":[[101,3]]}}`,
		"GET /v5/market/funding_rate":                       `{"code":200,"data":[{"contract_code":"BTC-USDT","funding_rate":"0.0001","funding_time":"1796716800000","next_funding_time":"1796745600000"}]}`,
	})
	tk, err := exg.FetchTicker("BTC/USDT", nil)
	if err != nil || tk.Last != 110 || tk.Bid != 109 || tk.BaseVolume != 5 || tk.QuoteVolume != 550 || tk.Percentage != 10 {
		t.Fatalf("spot ticker %+v %v", tk, err)
	}
	// the list carries one time for all its rows
	if tk.TimeStamp != 1700000000123 {
		t.Fatalf("spot ticker time %d, want the venue's", tk.TimeStamp)
	}
	tk, err = exg.FetchTicker("BTC/USDT:USDT", nil)
	if err != nil || tk.Last != 110 || !near(tk.BidVolume, 3.836) || !near(tk.AskVolume, 0.661) {
		t.Fatalf("linear ticker %+v %v", tk, err)
	}
	ks, err := exg.FetchOHLCV("BTC/USDT", "1m", 0, 0, nil)
	if err != nil || len(ks) != 2 || ks[0].Time != 1700000060000 || ks[1].Close != 3 || ks[1].Volume != 5 || ks[1].Quote != 15 {
		t.Fatalf("klines %+v %v", ks, err)
	}
	if q := lastReq(reqs, "GET", "/market/history/kline").Query; !strings.Contains(q, "period=1min") || !strings.Contains(q, "symbol=btcusdt") {
		t.Fatalf("kline query %s", q)
	}
	book, err := exg.FetchOrderBook("BTC/USDT:USDT", 1, nil)
	if err != nil || len(book.Bids.Price) != 1 || !near(book.Bids.Size[0], 0.01) || !near(book.Asks.Size[0], 0.003) || book.Nonce != 7 {
		t.Fatalf("book %+v %v", book, err)
	}
	fr, err := exg.FetchFundingRate("BTC/USDT:USDT", nil)
	if err != nil || fr.FundingRate != 0.0001 || fr.NextFundingTimestamp != 1796745600000 {
		t.Fatalf("funding %+v %v", fr, err)
	}
}

func TestMyTrades(t *testing.T) {
	exg, _ := stubServer(t, map[string]string{
		"GET /v1/order/matchresults": `{"status":"ok","data":[{"id":2,"order-id":9,"trade-id":102,"symbol":"btcusdt","type":"sell-limit","price":"50000","filled-amount":"0.1","filled-fees":"5","fee-currency":"usdt","role":"taker","created-at":1700000002000},
		  {"id":1,"order-id":9,"trade-id":101,"symbol":"btcusdt","type":"sell-limit","price":"50000","filled-amount":"0.2","filled-fees":"10","fee-currency":"usdt","role":"maker","created-at":1700000001000}]}`,
		"GET /v5/trade/order/details": `{"code":200,"data":[{"id":"1","order_id":"77","trade_id":"5","contract_code":"BTC-USDT","side":"buy","position_side":"long","type":"limit","trade_price":"60000","trade_volume":"3","trade_fee":"-0.1","fee_currency":"USDT","role":"Maker","created_time":"1700000003000"}]}`,
	})
	res, err := exg.FetchMyTrades("BTC/USDT", 1700000000000, 0, nil)
	if err != nil || len(res) != 2 || res[0].ID != "101" || !res[0].Maker || !near(res[1].Filled, 0.3) || res[1].Side != "sell" || res[1].Fee.Currency != "USDT" {
		t.Fatalf("spot fills %+v %v", res, err)
	}
	res, err = exg.FetchMyTrades("BTC/USDT:USDT", 0, 0, nil)
	if err != nil || len(res) != 1 || !near(res[0].Amount, 0.003) || !near(res[0].Cost, 180) || res[0].PosSide != "long" || res[0].Fee.Cost != 0.1 {
		t.Fatalf("linear fills %+v %v", res, err)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
