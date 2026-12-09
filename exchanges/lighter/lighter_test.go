package lighter

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

type recorded = banexgtest.Req

var readTD = banexgtest.Fixture

// stub starts a fake Lighter REST server; extra maps "METHOD path" to {status, body}.
func stub(t *testing.T, extra banexgtest.Routes) (*Lighter, *[]recorded) {
	t.Helper()
	base := banexgtest.Routes{"GET /nextNonce": banexgtest.OK(`{"code":200,"nonce":42}`),
		"POST /sendTx": banexgtest.OK(`{"code":200,"message":"","tx_hash":"abc"}`)}
	for path, f := range map[string]string{"/orderBookDetails": "order_book_details.json", "/account": "account.json", "/trades": "trades.json",
		"/orderBookOrders": "book_orders.json", "/accountInactiveOrders": "orders.json", "/accountActiveOrders": "orders.json"} {
		base["GET "+path] = banexgtest.OK(readTD(t, f))
	}
	srv := banexgtest.NewStub(t, banexgtest.Table("/api/v1", banexgtest.Reply{404, `{"code":20001,"message":"no stub"}`}, extra, base))
	exg, err := New(map[string]interface{}{banexg.OptUID: "1", banexg.OptApiSecret: vecKey, OptApiKeyIndex: 4})
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostRest] = srv.URL + "/api/v1"
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, srv.Log()
}

func TestMarketParsing(t *testing.T) {
	exg, _ := stub(t, nil)
	eth, err := exg.GetMarket("ETH/USDC:USDC")
	if err != nil {
		t.Fatal(err)
	}
	if !eth.Swap || !eth.Linear || eth.ID != "0" || eth.Settle != "USDC" || !eth.Active {
		t.Fatalf("eth: %+v", eth)
	}
	if eth.Precision.Amount != 4 || eth.Precision.Price != 2 || eth.Precision.ModeAmount != banexg.PrecModeDecimalPlace {
		t.Fatalf("precision: %+v", eth.Precision)
	}
	if eth.Limits.Leverage.Max != 50 || eth.Limits.Amount.Min <= 0 || marketInfoInt(eth, "mmf") <= 0 {
		t.Fatalf("limits: %+v %+v", eth.Limits.Leverage, eth.Info)
	}
	spot, err := exg.GetMarket("ETH/USDC")
	if err != nil || !spot.Spot || spot.Base != "ETH" || spot.Quote != "USDC" {
		t.Fatalf("spot: %v %+v", err, spot)
	}
}

func TestStatusMapping(t *testing.T) {
	cases := []struct {
		in     string
		filled float64
		want   string
	}{
		{"in-progress", 0, banexg.OdStatusOpen}, {"pending", 0, banexg.OdStatusOpen}, {"open", 0, banexg.OdStatusOpen},
		{"open", 1, banexg.OdStatusPartFilled}, {"filled", 1, banexg.OdStatusFilled}, {"canceled", 0, banexg.OdStatusCanceled},
		{"canceled-expired", 0, banexg.OdStatusExpired}, {"canceled-post-only", 0, banexg.OdStatusCanceled},
		{"canceled-margin-not-allowed", 0, banexg.OdStatusRejected}, {"canceled-too-much-slippage", 0, banexg.OdStatusCanceled}, {"canceled-margin-not-allowed", 1, banexg.OdStatusCanceled},
		{"canceled-liquidation", 0, banexg.OdStatusCanceled},
	}
	for _, c := range cases {
		if got := mapStatus(c.in, c.filled); got != c.want {
			t.Errorf("%s/%v: got %s want %s", c.in, c.filled, got, c.want)
		}
	}
}

func TestOrderParsing(t *testing.T) {
	exg, _ := stub(t, nil)
	var rsp ordersRsp
	if err := json.Unmarshal([]byte(readTD(t, "orders.json")), &rsp); err != nil {
		t.Fatal(err)
	}
	var list []*banexg.Order
	for _, raw := range rsp.Orders {
		var o order
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatal(err)
		}
		list = append(list, exg.parseOrder(&o, nil))
	}
	a, b, c := list[0], list[1], list[2]
	if a.Symbol != "ETH/USDC:USDC" || a.Side != "buy" || a.Status != banexg.OdStatusPartFilled || a.Filled != 0.6 || a.Average != 1500 ||
		a.ID != "281474976710700" || a.ClientOrderID != "777" || a.Timestamp != 1796690000000 {
		t.Fatalf("a: %+v", a)
	}
	if a.PositionSide != banexg.PosSideBoth {
		t.Fatalf("one-way order must report positionSide both: %+v", a)
	}
	if b.Symbol != "BTC/USDC:USDC" || b.Status != banexg.OdStatusCanceled || !b.PostOnly || !b.ReduceOnly || b.TimeInForce != banexg.TimeInForcePO {
		t.Fatalf("b: %+v", b)
	}
	if c.Type != banexg.OdTypeMarket || c.Status != banexg.OdStatusFilled || c.Price != 1400 || c.Side != "sell" {
		t.Fatalf("c: %+v", c)
	}
}

func TestPositionAndBalance(t *testing.T) {
	exg, _ := stub(t, nil)
	bal, err := exg.FetchBalance(nil)
	if err != nil || bal.Total["USDC"] <= 0 || bal.Free["USDC"] > bal.Total["USDC"] {
		t.Fatalf("balance: %v %+v", err, bal)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 1 {
		t.Fatalf("positions: %v %v", err, pos)
	}
	p := pos[0]
	if p.Symbol != "ETH/USDC:USDC" || p.Side != "long" || p.Leverage != 50 || p.Contracts != 1498.4677 || p.EntryPrice != 1443.05 {
		t.Fatalf("position: %+v", p)
	}
	if cur, max := exg.GetLeverage("ETH/USDC:USDC", 0, ""); cur != 50 || max != 50 {
		t.Fatalf("leverage cache %v %v", cur, max)
	}
}

func TestMyTradeParsing(t *testing.T) {
	var rsp tradesRsp
	_ = json.Unmarshal([]byte(readTD(t, "trades.json")), &rsp)
	last1 := map[string]interface{}{}
	_ = json.Unmarshal([]byte(readTD(t, "trades.json")), &last1)
	last1["next_cursor"] = ""
	page, _ := json.Marshal(last1)
	exg, reqs := stub(t, banexgtest.Routes{"GET /trades": {200, string(page)}})
	var row tradeRow
	_ = json.Unmarshal(rsp.Trades[0], &row)
	// the account on the taker side (the sample trade: ask account is the taker, is_maker_ask=false)
	mt := exg.parseMyTrade(&row, row.AskAccount, nil)
	if mt == nil || mt.Side != "sell" || mt.Maker || mt.Order != string(row.AskID) || mt.Fee.Rate != fnum(row.TakerFee)/1e6 {
		t.Fatalf("taker: %+v", mt)
	}
	mt = exg.parseMyTrade(&row, row.BidAccount, nil)
	if mt == nil || mt.Side != "buy" || !mt.Maker || mt.Fee.Rate != fnum(row.MakerFee)/1e6 || mt.Fee.Cost < 0 {
		t.Fatalf("maker: %+v", mt)
	}
	if exg.parseMyTrade(&row, 1, nil) != nil {
		t.Fatal("foreign account must be ignored")
	}
	list, err := exg.FetchMyTrades("ETH/USDC:USDC", 0, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 { // account 1 took part in none of the sample trades
		t.Fatalf("unexpected trades %v", list)
	}
	last := (*reqs)[len(*reqs)-1]
	if last.Path != "/api/v1/trades" || !strings.Contains(last.Query, "account_index=1") || last.Header.Get("Authorization") == "" {
		t.Fatalf("trades request: %+v", last)
	}
}

func TestBookAggregation(t *testing.T) {
	exg, _ := stub(t, nil)
	ob, err := exg.FetchOrderBook("ETH/USDC:USDC", 3, nil)
	if err != nil || ob.Asks.Depth == 0 || ob.Bids.Depth == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
		t.Fatalf("book: %v %+v", err, ob)
	}
	side := levelsOf([]bookOrder{{Price: 10, Remaining: 1}, {Price: 10, Remaining: 2}, {Price: 11, Remaining: 4}}, false, 0)
	if side.Depth != 2 || side.Size[0] != 3 {
		t.Fatalf("aggregate: %+v", side)
	}
}

func TestBookDeltas(t *testing.T) {
	var s bookStore
	lv := func(p, sz float64) []wsLevel { return []wsLevel{{Price: numOf(p), Size: numOf(sz)}} }
	if _, ok := s.apply("0", false, 5, 4, lv(10, 1), nil); ok {
		t.Fatal("delta without snapshot must fail")
	}
	st, ok := s.apply("0", true, 10, 0, lv(10, 1), lv(9, 2))
	if !ok || st.asks[10] != 1 || st.bids[9] != 2 {
		t.Fatalf("snapshot: %+v", st)
	}
	st, ok = s.apply("0", false, 12, 10, lv(10, 0), lv(8, 3))
	if !ok || len(st.asks) != 0 || st.bids[8] != 3 || st.nonce != 12 {
		t.Fatalf("delta: %+v", st)
	}
	if _, ok = s.apply("0", false, 20, 15, nil, nil); ok { // begin_nonce != previous nonce
		t.Fatal("gap must be detected")
	}
	if _, ok = s.apply("0", false, 21, 20, nil, nil); ok {
		t.Fatal("state must be dropped after a gap")
	}
}

func TestCreateOrderRequest(t *testing.T) {
	exg, reqs := stub(t, nil)
	od, err := exg.CreateOrder("ETH/USDC:USDC", banexg.OdTypeLimit, "buy", 1.23456, 1500.126, map[string]interface{}{banexg.ParamClientOrderId: "99", banexg.ParamPostOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "99" || od.ClientOrderID != "99" || !od.PostOnly {
		t.Fatalf("order: %+v", od)
	}
	var tx recorded
	for _, r := range *reqs {
		if r.Path == "/api/v1/sendTx" {
			tx = r
		}
	}
	form, _ := url.ParseQuery(tx.Body)
	if tx.Method != "POST" || form.Get("tx_type") != "14" || !strings.Contains(tx.Header.Get("Content-Type"), "x-www-form-urlencoded") {
		t.Fatalf("sendTx: %+v", tx)
	}
	var info map[string]interface{}
	if err := json.Unmarshal([]byte(form.Get("tx_info")), &info); err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"AccountIndex": 1, "ApiKeyIndex": 4, "Nonce": 42, "MarketIndex": 0, "ClientOrderIndex": 99,
		"BaseAmount": 12345, "Price": 150013, "IsAsk": 0, "Type": 0, "TimeInForce": 2, "ReduceOnly": 0}
	for k, v := range want {
		if info[k] != v {
			t.Errorf("%s: got %v want %v (%v)", k, info[k], v, info)
		}
	}
	if info["Sig"] == "" || info["Sig"] == nil {
		t.Fatal("missing signature")
	}
	// the second order uses the next cached nonce without asking the server again
	if _, err = exg.CancelOrder("99", "ETH/USDC:USDC", nil); err != nil {
		t.Fatal(err)
	}
	nonces, last := 0, recorded{}
	for _, r := range *reqs {
		if r.Path == "/api/v1/nextNonce" {
			nonces++
		}
		if r.Path == "/api/v1/sendTx" {
			last = r
		}
	}
	f2, _ := url.ParseQuery(last.Body)
	if nonces != 1 || f2.Get("tx_type") != "15" || !strings.Contains(f2.Get("tx_info"), `"Nonce":43`) {
		t.Fatalf("nonce flow: nonces=%d %s", nonces, last.Body)
	}
}

func TestMarketOrderBand(t *testing.T) {
	exg, reqs := stub(t, nil)
	before := len(*reqs)
	plan, err := exg.planOrder(mustMarket(t, exg), banexg.OdTypeMarket, "buy", 1, 1000, map[string]interface{}{banexg.ParamSlippage: 0.01, banexg.ParamReduceOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	r := plan.req
	if r.Type != orderTypeMarket || r.TimeInForce != tifIOC || r.Price != 101000 || r.ReduceOnly != 1 || r.OrderExpiry != 0 {
		t.Fatalf("plan: %+v", r)
	}
	if len(*reqs) != before {
		t.Fatal("price given: no extra request expected")
	}
	if _, err = exg.planOrder(mustMarket(t, exg), banexg.OdTypeLimit, "sell", 0.00001, 1000, map[string]interface{}{}); err == nil {
		t.Fatal("amount below minimum must fail")
	}
	plan, err = exg.planOrder(mustMarket(t, exg), banexg.OdTypeLimit, "sell", 1, 2000, map[string]interface{}{banexg.ParamStopLossPrice: 2100.0})
	if err != nil || plan.req.Type != orderTypeStopLossL || plan.req.TriggerPrice != 210000 || plan.req.IsAsk != 1 || plan.req.OrderExpiry == 0 {
		t.Fatalf("stop limit: %v %+v", err, plan)
	}
}

func mustMarket(t *testing.T, exg *Lighter) *banexg.Market {
	t.Helper()
	m, err := exg.GetMarket("ETH/USDC:USDC")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSetLeverage(t *testing.T) {
	exg, reqs := stub(t, nil)
	res, err := exg.SetLeverage(20, "ETH/USDC:USDC", nil)
	if err != nil || res["leverage"] != 20.0 {
		t.Fatalf("set leverage: %v %v", err, res)
	}
	last := (*reqs)[len(*reqs)-1]
	form, _ := url.ParseQuery(last.Body)
	if form.Get("tx_type") != "20" || !strings.Contains(form.Get("tx_info"), `"InitialMarginFraction":500`) {
		t.Fatalf("leverage tx: %s", last.Body)
	}
	if _, err = exg.SetLeverage(500, "ETH/USDC:USDC", nil); err == nil {
		t.Fatal("leverage above market maximum must fail")
	}
}

func TestErrorMapping(t *testing.T) {
	exg, _ := stub(t, banexgtest.Routes{
		"POST /sendTx": {400, `{"code":21700,"message":"order not found"}`},
	})
	_, err := exg.CancelOrder("5", "ETH/USDC:USDC", nil)
	if err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("want order not found, got %v", err)
	}
	if e := mapBodyError(nil, 200, `{"code":200,"message":""}`); e != nil {
		t.Fatalf("code 200 is success: %v", e)
	}
}

func TestPrivateGetAuthHeader(t *testing.T) {
	exg, reqs := stub(t, nil)
	if _, err := exg.FetchOpenOrders("ETH/USDC:USDC", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	last := (*reqs)[len(*reqs)-1]
	parts := strings.Split(last.Header.Get("Authorization"), ":")
	if last.Path != "/api/v1/accountActiveOrders" || len(parts) != 4 || parts[1] != "1" || parts[2] != "4" ||
		!strings.Contains(last.Query, "account_index=1") || !strings.Contains(last.Query, "market_id=0") {
		t.Fatalf("active orders request: %+v", last)
	}
}

func TestCredentialErrors(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "1", banexg.OptApiSecret: vecKey})
	if err != nil {
		t.Fatal(err)
	}
	if _, err2 := exg.account(nil, true); err2 == nil || err2.Code != errs.CodeCredsRequired {
		t.Fatalf("missing key index: %v", err2)
	}
	if a, err2 := exg.account(map[string]interface{}{ParamApiKeyIndex: 7}, true); err2 != nil || a.keyIdx != 7 {
		t.Fatalf("param key index: %v %+v", err2, a)
	}
}

func numOf(v float64) utils.Num { return utils.Num(v) }

// A server that keeps answering with the cursor it was given must not make the page walk loop.
func TestPaginationStopsOnRepeatedCursor(t *testing.T) {
	orders := strings.Replace(readTD(t, "orders.json"), `"next_cursor":""`, `"next_cursor":"same"`, 1)
	exg, reqs := stub(t, banexgtest.Routes{"GET /accountInactiveOrders": {200, orders}})
	count := func(path string) (n int) {
		for _, r := range *reqs {
			if r.Path == "/api/v1"+path {
				n++
			}
		}
		return
	}
	if _, err := exg.FetchMyTrades("ETH/USDC:USDC", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if n := count("/trades"); n != 2 {
		t.Fatalf("trades pages: %d want 2", n)
	}
	if _, err := exg.FetchOrders("ETH/USDC:USDC", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if n := count("/accountInactiveOrders"); n != 2 {
		t.Fatalf("order pages: %d want 2", n)
	}
}

// A pre-change config (ApiKey = account index, UID = key slot) must not silently read account <slot>.
func TestAmbiguousAccountIndexRejected(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "242", banexg.OptApiSecret: vecKey, banexg.OptUID: "4"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err2 := exg.account(nil, false); err2 == nil || err2.Code != errs.CodeAccKeyError {
		t.Fatalf("want AccKeyError, got %v", err2)
	}
}
