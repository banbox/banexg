package gate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	pairsJSON = `[{"id":"BTC_USDT","base":"BTC","quote":"USDT","fee":"0.2","min_base_amount":"0.00001","min_quote_amount":"1","amount_precision":6,"precision":1,"trade_status":"tradable"}]`
	linJSON   = `[{"name":"BTC_USDT","type":"direct","quanto_multiplier":"0.0001","leverage_max":"100","order_price_round":"0.1","order_size_min":1,"order_size_max":1000000,"maker_fee_rate":"-0.0001","taker_fee_rate":"0.00075","status":"trading","funding_interval":28800}]`
	invJSON   = `[{"name":"BTC_USD","type":"inverse","quanto_multiplier":"0","leverage_max":"100","order_price_round":"0.1","order_size_min":1,"order_size_max":1000000,"maker_fee_rate":"-0.0001","taker_fee_rate":"0.00075","status":"trading","funding_interval":28800}]`
)

type recorded = banexgtest.Req

// stubServer serves market data and records every request; extra maps "METHOD path" to a response
// ({status, body}). Unknown paths get 404.
func stubServer(t *testing.T, extra banexgtest.Routes) (*Gate, *[]recorded) {
	t.Helper()
	base := banexgtest.Routes{"GET /spot/currency_pairs": banexgtest.OK(pairsJSON), "GET /futures/usdt/contracts": banexgtest.OK(linJSON),
		"GET /futures/btc/contracts": banexgtest.OK(invJSON)}
	srv := banexgtest.NewStub(t, banexgtest.Table("/api/v4", banexgtest.Reply{404, `{"label":"INVALID_PARAM_VALUE","message":"no stub"}`}, base, extra))
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostRest] = srv.URL + "/api/v4"
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, srv.Log()
}

func TestSignVector(t *testing.T) {
	got, err := signRequest("secret", "POST", "/api/v4/futures/usdt/orders", "x=1", `{"a":1}`, 1700000000)
	if err != nil || got != "b2ada797f9bf25b3600bad61a43c81abccdd49f752645e47ecf116ecda3c081b76fff2d3fd53a4dae126fcb71a921b5b0dbb2a2c859e6045a2a45d21f0448675" {
		t.Fatalf("rest sign: %v %s", err, got)
	}
	got, err = wsSignature("secret", "futures.orders", "subscribe", 1700000000)
	if err != nil || got != "e40a0260c1d090a7b5f60f6171dfc3d9ca6a1b1dd6abfd8e92347bad5e134af77fb03930eff122f7f72cdcb3c41898a16dbf1ee7089615f540c11b12c19b6d04" {
		t.Fatalf("ws sign: %v %s", err, got)
	}
}

func TestMarketParsing(t *testing.T) {
	exg, _ := stubServer(t, nil)
	spot, _ := exg.GetMarket("BTC/USDT")
	lin, err := exg.GetMarket("BTC/USDT:USDT")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := exg.GetMarket("BTC/USD:BTC")
	if err != nil {
		t.Fatal(err)
	}
	if !spot.Spot || spot.Precision.Amount != 6 || spot.Limits.Amount.Min != 0.00001 {
		t.Fatalf("spot: %+v %+v", spot, spot.Precision)
	}
	if !lin.Linear || lin.ContractSize != 0.0001 || lin.Precision.Amount != 0.0001 || lin.Limits.Amount.Min != 0.0001 || lin.Settle != "USDT" {
		t.Fatalf("linear: %+v %+v", lin, lin.Precision)
	}
	if !inv.Inverse || inv.ContractSize != 1 || inv.Precision.Amount != 1 || inv.Settle != "BTC" {
		t.Fatalf("inverse: %+v", inv)
	}
	if lin.Limits.Leverage.Max != 100 {
		t.Fatalf("leverage: %+v", lin.Limits.Leverage)
	}
}

func TestCreateFuturesOrder(t *testing.T) {
	orderResp := `{"id":12345,"contract":"BTC_USDT","size":-30,"left":-30,"price":"50000","tif":"gtc","status":"open","text":"t-abc","create_time":1700000000.5,"is_reduce_only":false}`
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /futures/usdt/orders": {200, orderResp},
	})
	// 0.003 BTC = 30 contracts of 0.0001; sell is negative
	od, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, banexg.OdSideSell, 0.003, 50000,
		map[string]interface{}{banexg.ParamClientOrderId: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	var sent recorded
	for _, r := range *reqs {
		if r.Method == "POST" {
			sent = r
		}
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(sent.Body), &body)
	if body["size"].(float64) != -30 || body["price"] != "50000" || body["contract"] != "BTC_USDT" || body["text"] != "t-abc" {
		t.Fatalf("body: %s", sent.Body)
	}
	if sent.Header.Get("KEY") != "key" || len(sent.Header.Get("SIGN")) != 128 || sent.Header.Get("Timestamp") == "" {
		t.Fatalf("auth headers: %v", sent.Header)
	}
	if od.ID != "12345" || od.Amount != 0.003 || od.Side != banexg.OdSideSell || od.Status != banexg.OdStatusOpen || od.Symbol != "BTC/USDT:USDT" {
		t.Fatalf("parsed order: %+v", od)
	}
}

func TestMarketOrderIsIOCPriceZero(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /futures/usdt/orders": {200, `{"id":1,"contract":"BTC_USDT","size":10,"left":0,"price":"0","tif":"ioc","status":"finished","finish_as":"filled","fill_price":"50000","text":"t-x"}`},
	})
	od, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, banexg.OdSideBuy, 0.001, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	for _, r := range *reqs {
		if r.Method == "POST" {
			_ = json.Unmarshal([]byte(r.Body), &body)
		}
	}
	if body["tif"] != "ioc" || body["price"] != "0" || body["size"].(float64) != 10 {
		t.Fatalf("market body: %v", body)
	}
	if od.Status != banexg.OdStatusFilled || od.Filled != 0.001 || od.Average != 50000 {
		t.Fatalf("parsed: %+v", od)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := map[string]int{
		"INVALID_SIGNATURE":  errs.CodeAccKeyError,
		"BALANCE_NOT_ENOUGH": errs.CodeInsufficientFunds,
		"ORDER_NOT_FOUND":    errs.CodeOrderNotFound,
	}
	for label, want := range cases {
		e := newGateError(label, "m")
		if e.Code != want {
			t.Errorf("%s: got %d want %d", label, e.Code, want)
		}
	}
	if e := newGateError("WEIRD", "this is reduce only"); e.Code != errs.CodeReduceOnlyRejected {
		t.Errorf("reduce message: %d", e.Code)
	}
}

func TestOrderErrorFromServer(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"POST /futures/usdt/orders": {400, `{"label":"BALANCE_NOT_ENOUGH","message":"Not enough balance"}`},
	})
	_, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 0.001, 50000, nil)
	if err == nil || err.Code != errs.CodeInsufficientFunds {
		t.Fatalf("want insufficient funds, got %v", err)
	}
}

func TestClientOrderID(t *testing.T) {
	g := &Gate{}
	id := g.BuildClientOrderID("bot", 42, "", true)
	if !strings.HasPrefix(id, "t-") || len(id) != 2+6+12+4 {
		t.Fatalf("id: %s", id)
	}
	if got := g.ParseClientOrderID("bot", id); got != 42 {
		t.Fatalf("parse: %d", got)
	}
	if g.ParseClientOrderID("other", id) != 0 {
		t.Fatal("other namespace must not parse")
	}
	if n, err := normClientId("my-id.1"); err != nil || !strings.HasPrefix(n, "t-") {
		t.Fatalf("norm: %s %v", n, err)
	}
}

func TestWsMessageParsing(t *testing.T) {
	exg, _ := stubServer(t, nil)
	client := &banexg.WsClient{MarketType: banexg.MarketLinear}
	_ = client
	// futures order push -> per-fill deltas
	mk := func(left, size int, status string) *banexg.Order {
		raw := `{"id":7,"contract":"BTC_USDT","size":` + itoa(size) + `,"left":` + itoa(left) + `,"price":"100","fill_price":"100","status":"` + status + `","text":"t-a"}`
		var o FutOrder
		if err := json.Unmarshal([]byte(raw), &o); err != nil {
			t.Fatal(err)
		}
		m, _ := exg.GetMarket("BTC/USDT:USDT")
		return parseFutOrder(exg, &o, nil, m)
	}
	o1 := mk(6, 10, "open")
	if o1.Filled != 0.0004 {
		t.Fatalf("filled: %v", o1.Filled)
	}
	tr := exg.fills.MyTrade(exg, o1, false)
	if tr == nil || tr.Amount != 0.0004 || tr.Order != "7" {
		t.Fatalf("first delta: %+v", tr)
	}
	if exg.fills.MyTrade(exg, mk(6, 10, "open"), false) != nil {
		t.Fatal("duplicate push must not produce a trade")
	}
	tr = exg.fills.MyTrade(exg, mk(0, 10, "finished"), false)
	if tr == nil || tr.Amount < 0.00059 || tr.Amount > 0.00061 {
		t.Fatalf("second delta: %+v", tr)
	}
	// key helpers
	ch, payload := banexg.ParseWsKey(banexg.WsKey("futures.candlesticks", "1m", "BTC_USDT"))
	if ch != "futures.candlesticks" || len(payload) != 2 || payload[1] != "BTC_USDT" {
		t.Fatalf("key: %s %v", ch, payload)
	}
}

func TestWsEnvelopeAndBookDecode(t *testing.T) {
	var msg wsEnvelope
	raw := `{"time":1,"channel":"futures.order_book","event":"all","result":{"t":1,"id":5,"contract":"BTC_USDT","asks":[{"p":"101","s":3}],"bids":[{"p":"100","s":2}]}}`
	if err := json.Unmarshal([]byte(raw), &msg); err != nil || msg.Event != wsEventAll {
		t.Fatal(err)
	}
	b, _, err := utils.DecodeItem[FutBook](msg.Result)
	if err != nil || b.Contract != "BTC_USDT" || len(b.Asks) != 1 || float64(b.Bids[0].P) != 100 {
		t.Fatalf("book: %+v %v", b, err)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func lastReq(reqs *[]recorded, method, path string) recorded {
	var res recorded
	for _, r := range *reqs {
		if r.Method == method && strings.HasSuffix(r.Path, path) {
			res = r
		}
	}
	return res
}

func TestSpotAccountField(t *testing.T) {
	const spotOd = `{"id":"9","currency_pair":"BTC_USDT","type":"limit","side":"buy","amount":"0.001","price":"50000","status":"open","left":"0.001"}`
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /spot/orders":     {200, spotOd},
		"GET /spot/orders/9":    {200, spotOd},
		"GET /account/detail":   {200, `{"user_id":1,"key":{"mode":1}}`},
		"GET /spot/accounts":    {200, `[{"currency":"USDT","available":"5","locked":"1"}]`},
		"GET /unified/accounts": {200, `{"balances":{"USDT":{"available":"7","freeze":"2","borrowed":"1"}}}`},
	})
	// explicit acctType reaches Gate as `account` and does not select the credential account
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 0.001, 50000,
		map[string]interface{}{banexg.ParamAccountType: "margin"}); err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(lastReq(reqs, "POST", "/spot/orders").Body), &body)
	if body["account"] != "margin" || body[banexg.ParamAccountType] != nil {
		t.Fatalf("body: %v", body)
	}
	// classic account: no account field by default
	if _, err := exg.FetchOrder("BTC/USDT", "9", nil); err != nil {
		t.Fatal(err)
	}
	if q := lastReq(reqs, "GET", "/spot/orders/9").Query; strings.Contains(q, "account") {
		t.Fatalf("classic query: %s", q)
	}
	// unified account: spot calls default to account=unified and balances come from /unified/accounts
	exg.accInfos = map[string]*accInfo{}
	stubUnified(t, exg)
	if _, err := exg.FetchOrder("BTC/USDT", "9", nil); err != nil {
		t.Fatal(err)
	}
	if q := lastReq(reqs, "GET", "/spot/orders/9").Query; !strings.Contains(q, "account=unified") {
		t.Fatalf("unified query: %s", q)
	}
	bal, err := exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || bal.Assets["USDT"].Free != 7 || bal.Assets["USDT"].Used != 2 || bal.Assets["USDT"].Debt != 1 {
		t.Fatalf("unified balance: %+v %v", bal, err)
	}
}

// stubUnified marks the default account as unified without another round trip.
func stubUnified(t *testing.T, exg *Gate) {
	t.Helper()
	exg.accInfos[exg.GetAccName(nil)] = &accInfo{UserId: 1, Unified: true}
}

func TestErrorDetailAndLabels(t *testing.T) {
	risky := &banexg.Entry{}
	e := mapApiError(risky, 400, `{"label":"ORDER_POC_IMMEDIATE","detail":"order price 1700 while counter price 1793.55"}`)
	if e == nil || e.Code != errs.CodeOrderWouldTrigger || !strings.Contains(e.Error(), "counter price") {
		t.Fatalf("detail fallback: %v", e)
	}
	if e = newGateError("CLIENT_ID_NOT_FOUND", "m"); e.Code != errs.CodeOrderNotFound {
		t.Fatalf("client id: %d", e.Code)
	}
}

func TestDecimalContractSize(t *testing.T) {
	exg, _ := stubServer(t, nil)
	c := &Contract{Name: "ETH_USDT", QuantoMultiplier: 0.01, OrderSizeMin: 0.1, EnableDecimal: true, OrderSizeMax: 1000}
	m := parseContract(exg, c, banexg.MarketLinear)
	m.Info = banexg.InfoOf(map[string]interface{}{"enable_decimal": true})
	if m.Precision.Amount != 0.001 {
		t.Fatalf("step: %v", m.Precision.Amount)
	}
	size, err := exg.futSize(m, banexg.OdSideSell, 0.003) // 0.3 contracts
	if err != nil || size != "-0.3" || sizeKey(size) != "amount" {
		t.Fatalf("decimal size: %v %v", size, err)
	}
	lin, _ := exg.GetMarket("BTC/USDT:USDT")
	if size, err = exg.futSize(lin, banexg.OdSideBuy, 0.003); err != nil || size != int64(30) || sizeKey(size) != "size" {
		t.Fatalf("int size: %v %v", size, err)
	}
}

func TestFuturesCandleWindow(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{"GET /futures/usdt/candlesticks": {200, `[]`}})
	if _, err := exg.FetchOHLCV("BTC/USDT:USDT", "1m", 0, 5000, nil); err != nil {
		t.Fatal(err)
	}
	if q := lastReq(reqs, "GET", "/futures/usdt/candlesticks").Query; !strings.Contains(q, "limit=1999") {
		t.Fatalf("query: %s", q)
	}
}

// inverse contracts: Cost is the quote face value (contracts x 1 USD), the fill price comes from Average
func TestInverseCostIsFaceValue(t *testing.T) {
	exg, _ := stubServer(t, nil)
	m, _ := exg.GetMarket("BTC/USD:BTC")
	var o FutOrder
	raw := `{"id":9,"contract":"BTC_USD","size":500,"left":200,"price":"60000","fill_price":"60000","status":"open","text":"t-a"}`
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		t.Fatal(err)
	}
	od := parseFutOrder(exg, &o, nil, m)
	if od.Filled != 300 || od.Cost != 300 {
		t.Fatalf("order filled %v cost %v", od.Filled, od.Cost)
	}
	tr := exg.fills.MyTrade(exg, od, false)
	if tr == nil || tr.Amount != 300 || tr.Price != 60000 || tr.Cost != 300 {
		t.Fatalf("push trade %+v", tr)
	}
	f := &MyFill{Contract: "BTC_USD", Size: utils.Num(-40), Price: utils.Num(60000)}
	if mt := parseMyFill(exg, f, nil, banexg.MarketInverse); mt.Cost != 40 || mt.Amount != 40 {
		t.Fatalf("my fill %+v", mt)
	}
}
