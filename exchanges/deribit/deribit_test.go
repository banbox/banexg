package deribit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func newTestExg(t *testing.T) *Deribit {
	t.Helper()
	exg, err := New(nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return exg
}

func loadMarkets(t *testing.T, exg *Deribit) map[string]*banexg.Market {
	t.Helper()
	raw, err := os.ReadFile("testdata/instruments.json")
	if err != nil {
		t.Fatal(err)
	}
	items, infos, err2 := utils.DecodeList[Instrument](raw)
	if err2 != nil {
		t.Fatal(err2)
	}
	res := map[string]*banexg.Market{}
	for i, it := range items {
		m := parseInstrument(it)
		m.Info = infos[i]
		res[m.ID] = m
	}
	exg.MarketsById = map[string][]*banexg.Market{}
	for _, m := range res {
		exg.MarketsById[m.ID] = []*banexg.Market{m}
	}
	return res
}

// The websocket client_signature vector published in the Deribit authentication guide.
func TestSignWs_DocVector(t *testing.T) {
	sig, err := signWs("AMANDASECRECT", 1576074319000, "1iqt2wls", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "56590594f97921b09b18f166befe0d1319b198bbcdad7ca73382de2f88fe9aa1"; sig != want {
		t.Fatalf("sig %s want %s", sig, want)
	}
}

func TestSignHTTP_Format(t *testing.T) {
	got, err := signHTTP("AMANDA", "AMANDASECRECT", "get", "/api/v2/private/get_account_summary?currency=BTC", "", "abc12345", 1576074319000)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := utils.Signature("1576074319000\nabc12345\nGET\n/api/v2/private/get_account_summary?currency=BTC\n\n", "AMANDASECRECT", "hmac", "sha256", "hex")
	if !strings.HasPrefix(got, "deri-hmac-sha256 id=AMANDA,ts=1576074319000,nonce=abc12345,sig="+want) {
		t.Fatalf("auth header: %s", got)
	}
}

func TestSign_PrivateRequest(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "id1", banexg.OptApiSecret: "sec1"})
	if err != nil {
		t.Fatal(err)
	}
	api := exg.Apis[MethodGetPositions]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(api, map[string]interface{}{"currency": "any", "kind": "option"})
	if req.Error != nil {
		t.Fatal(req.Error)
	}
	if !strings.HasSuffix(req.Url, "/api/v2/private/get_positions?currency=any&kind=option") {
		t.Fatalf("url %s", req.Url)
	}
	if !strings.HasPrefix(req.Headers.Get("Authorization"), "deri-hmac-sha256 id=id1,ts=") {
		t.Fatalf("auth %q", req.Headers.Get("Authorization"))
	}
	pub := exg.Sign(exg.Apis[MethodGetInstruments], nil)
	if pub.Headers.Get("Authorization") != "" {
		t.Fatal("public request must not be signed")
	}
}

func TestParseInstrument(t *testing.T) {
	ms := loadMarkets(t, newTestExg(t))
	cases := []struct {
		id, symbol, typ               string
		inverse, swap, future, option bool
		settle                        string
		strike                        float64
		optType                       string
		step, tick                    float64
	}{
		{"BTC-PERPETUAL", "BTC/USD:BTC", "inverse", true, true, false, false, "BTC", 0, "", 10, 0.5},
		{"BTC_USDC-PERPETUAL", "BTC/USDC:USDC", "linear", false, true, false, false, "USDC", 0, "", 0.0001, 0.1},
		{"BTC-25DEC26", "BTC/USD:BTC-261225", "inverse", true, false, true, false, "BTC", 0, "", 10, 0},
		{"ETH_USDC-25DEC26", "ETH/USDC:USDC-261225", "linear", false, false, true, false, "USDC", 0, "", 0, 0},
		{"BTC-8DEC26-28000-P", "BTC/USD:BTC-261208-28000-P", "option", true, false, false, true, "BTC", 28000, "put", 0.1, 0.0001},
		{"AVAX_USDC-8DEC26-4d8-C", "AVAX/USDC:USDC-261208-4.8-C", "option", false, false, false, true, "USDC", 4.8, "call", 100, 0.0005},
		{"AAVE_USDC", "AAVE/USDC", "spot", false, false, false, false, "", 0, "", 0.001, 0.01},
	}
	for _, c := range cases {
		m := ms[c.id]
		if m == nil {
			t.Fatalf("%s missing", c.id)
		}
		if m.Symbol != c.symbol || m.Type != c.typ || m.Inverse != c.inverse || m.Swap != c.swap || m.Future != c.future ||
			m.Option != c.option || m.Settle != c.settle || m.Strike != c.strike || m.OptionType != c.optType {
			t.Errorf("%s: got %+v", c.id, *m)
		}
		if c.option != (m.Exercise == banexg.ExerciseEuropean) || c.option != (m.Rules != nil && m.Rules.Delivery == banexg.DeliveryCash) {
			t.Errorf("%s: exercise style and delivery of options only: %+v %+v", c.id, m.Exercise, m.Rules)
		}
		if c.typ != "spot" && (m.Linear == m.Inverse || !m.Contract || m.ContractSize != 1) {
			t.Errorf("%s: linear/inverse/contract flags %+v", c.id, *m)
		}
		if c.step > 0 && m.Precision.Amount != c.step {
			t.Errorf("%s: amount step %v want %v", c.id, m.Precision.Amount, c.step)
		}
		if c.tick > 0 && m.Precision.Price != c.tick {
			t.Errorf("%s: tick %v want %v", c.id, m.Precision.Price, c.tick)
		}
		if (c.future || c.option) && m.Expiry == 0 {
			t.Errorf("%s: expiry missing", c.id)
		}
	}
	if ms["BTC-25DEC26"].Expiry%(3600*1000) != 0 || ms["BTC-25DEC26"].ExpiryDatetime == "" {
		t.Errorf("expiry %+v", ms["BTC-25DEC26"].Expiry)
	}
}

func TestFmtPrice_TickSteps(t *testing.T) {
	ms := loadMarkets(t, newTestExg(t))
	opt := ms["BTC-8DEC26-28000-P"] // tick 0.0001, 0.0005 above 0.005
	cases := map[float64]string{0.0012: "0.0012", 0.00123: "0.0012", 0.0123: "0.0125", 0.0127: "0.0125"}
	for in, want := range cases {
		if got := fmtPrice(opt, in); got != want {
			t.Errorf("fmtPrice(%v)=%s want %s", in, got, want)
		}
	}
	if got := fmtPrice(ms["BTC-PERPETUAL"], 47000.3); got != "47000.5" {
		t.Errorf("perp price %s", got)
	}
}

func TestOrderTypeOf(t *testing.T) {
	cases := []struct {
		odType            string
		price, stop, take float64
		want              string
	}{
		{"limit", 10, 0, 0, "limit"}, {"market", 0, 0, 0, "market"}, {"limit", 10, 9, 0, "stop_limit"},
		{"market", 0, 9, 0, "stop_market"}, {"limit", 10, 0, 11, "take_limit"}, {"limit", 0, 0, 11, "take_market"},
	}
	for _, c := range cases {
		if got := orderTypeOf(c.odType, c.price, c.stop, c.take); got != c.want {
			t.Errorf("%+v got %s", c, got)
		}
	}
}

const orderJSON = `{"order": {"order_id": "ETH-584849853", "label": "bot-1", "instrument_name": "BTC-PERPETUAL",
"direction": "buy", "order_state": "open", "order_type": "limit", "time_in_force": "good_til_cancelled",
"price": 46000.5, "amount": 40, "filled_amount": 10, "average_price": 46000.5, "commission": -0.0000005,
"creation_timestamp": 1796703830912, "last_update_timestamp": 1796703831000, "post_only": true, "reduce_only": false},
"trades": [{"trade_id": "ETH-1", "order_id": "ETH-584849853", "instrument_name": "BTC-PERPETUAL", "direction": "buy",
"amount": 10, "price": 46000.5, "fee": 0.0000005, "fee_currency": "BTC", "liquidity": "M", "timestamp": 1796703831000}]}`

func TestParseOrderResult(t *testing.T) {
	exg := newTestExg(t)
	loadMarkets(t, exg)
	res, info, err := utils.DecodeItem[OrderResult]([]byte(orderJSON))
	if err != nil {
		t.Fatal(err)
	}
	od := exg.parseOrderResult(res, info)
	if od.Symbol != "BTC/USD:BTC" || od.Status != banexg.OdStatusPartFilled || od.Side != "buy" || od.Type != "limit" ||
		od.Amount != 40 || od.Filled != 10 || od.Remaining != 30 || od.Cost != 10 || od.ClientOrderID != "bot-1" ||
		!od.PostOnly || od.TimeInForce != banexg.TimeInForceGTC || od.Fee == nil || od.Fee.Currency != "BTC" || od.Fee.Cost != 0.0000005 {
		t.Fatalf("order %+v fee %+v", od, od.Fee)
	}
	if len(od.Trades) != 1 || !od.Trades[0].Maker || od.Trades[0].Order != od.ID || od.Info.Map()["order_id"] != od.ID {
		t.Fatalf("trades %+v info %v", od.Trades, od.Info)
	}
	if od.PositionSide != banexg.PosSideBoth {
		t.Fatalf("derivatives are one-way: %q", od.PositionSide)
	}
	if mt := exg.parseMyTrade(&res.Trades[0], nil); mt.PosSide != banexg.PosSideBoth || mt.Cost != 10 {
		t.Fatalf("my trade %+v", mt)
	}
}

func TestOrderStatusAndMarketPrice(t *testing.T) {
	var o OrderRsp
	if err := json.Unmarshal([]byte(`{"price":"market_price","order_state":"cancelled","amount":5}`), &o); err != nil || o.Price != 0 {
		t.Fatalf("market_price: %v %v", err, o.Price)
	}
	cases := []struct {
		state          string
		filled, amount float64
		want           string
	}{
		{"open", 0, 5, "open"}, {"untriggered", 0, 5, "open"}, {"filled", 5, 5, "filled"}, {"cancelled", 1, 5, "canceled"},
		{"rejected", 0, 5, "rejected"}, {"archive", 5, 5, "filled"}, {"archive", 0, 5, "canceled"},
	}
	for _, c := range cases {
		if got := orderStatus(c.state, c.filled, c.amount); got != c.want {
			t.Errorf("%+v got %s", c, got)
		}
	}
}

func TestMapError(t *testing.T) {
	body := `{"jsonrpc":"2.0","error":{"code":10028,"message":"too_many_requests","data":{"reason":"rate"}},"usIn":1}`
	if err := mapError(nil, 400, body); err == nil || err.Code != errs.CodeRateLimit {
		t.Fatalf("rate limit: %v", err)
	}
	body = `{"jsonrpc":"2.0","error":{"code":13009,"data":{"reason":"invalid_token"},"message":"unauthorized"}}`
	if err := mapError(nil, 400, body); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("unauthorized: %v", err)
	}
	body = `{"jsonrpc":"2.0","error":{"code":-32602,"message":"Invalid params","data":{"reason":"invalid currency","param":"currency"}}}`
	if err := mapError(nil, 400, body); err == nil || err.Code != errs.CodeParamInvalid || !strings.Contains(err.Error(), "currency") {
		t.Fatalf("invalid params: %v", err)
	}
	if err := mapError(nil, 200, `{"jsonrpc":"2.0","result":[]}`); err != nil {
		t.Fatalf("no error expected: %v", err)
	}
}

func TestParseTicker(t *testing.T) {
	exg := newTestExg(t)
	loadMarkets(t, exg)
	raw, _ := os.ReadFile("testdata/ticker_perp.json")
	tk, info, err := utils.DecodeItem[TickerRsp](raw)
	if err != nil {
		t.Fatal(err)
	}
	got := exg.parseTicker(tk, info)
	num := func(k string) float64 { v, _ := info.Get(k).(float64); return v }
	stats, _ := info.Get("stats").(map[string]interface{})
	if got.Symbol != "BTC/USD:BTC" || got.Last != num("last_price") || got.Bid != num("best_bid_price") || got.Ask != num("best_ask_price") ||
		got.BidVolume != num("best_bid_amount") || got.MarkPrice != num("mark_price") || got.IndexPrice != num("index_price") ||
		got.BaseVolume != stats["volume"] || got.QuoteVolume != stats["volume_notional"] || got.Percentage != stats["price_change"] ||
		got.High != stats["high"] || got.Last <= 0 {
		t.Fatalf("ticker %+v", got)
	}
	if got.PreviousClose != got.Open || got.PreviousClose <= 0 || got.Change != got.Last-got.PreviousClose {
		t.Fatalf("previous close %+v", got)
	}
	f := exg.fundingOf(tk, info)
	if f.FundingRate != num("funding_8h") || f.Interval != "8h" {
		t.Fatalf("funding %+v", f)
	}
	raw, _ = os.ReadFile("testdata/ticker_option.json")
	otk, oinfo, _ := utils.DecodeItem[TickerRsp](raw)
	og := exg.parseTicker(otk, oinfo)
	if _, ok := og.Info.Map()["greeks"]; !ok || og.Info.Map()["mark_iv"] == nil || og.Info.Map()["underlying_price"] == nil {
		t.Fatalf("option greeks/iv must stay in Info: %v", og.Info)
	}
	exg.MarketsById[otk.InstrumentName] = []*banexg.Market{{ID: otk.InstrumentName, Symbol: "BTC/USD:BTC-261211-40000-C", Type: banexg.MarketOption, Option: true, Inverse: true}}
	if og = exg.parseTicker(otk, oinfo); og.QuoteVolume != 0 { // a coin-settled option has no turnover in its price unit
		t.Fatalf("option quote volume: %v", og.QuoteVolume)
	}
}

func bookMsg(typ string, prev, id int64, bids, asks string) *wsBook {
	var b wsBook
	raw := `{"type":"` + typ + `","timestamp":1,"instrument_name":"BTC-PERPETUAL","change_id":` + json.Number(utils.FmtFloat(float64(id))).String() +
		`,"prev_change_id":` + utils.FmtFloat(float64(prev)) + `,"bids":` + bids + `,"asks":` + asks + `}`
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		panic(err)
	}
	return &b
}

func TestApplyBook_Continuity(t *testing.T) {
	exg := newTestExg(t)
	ms := loadMarkets(t, exg)
	m := ms["BTC-PERPETUAL"]
	book, ok := exg.applyBook(m, bookMsg("snapshot", 0, 100, `[["new",100,5],["new",99,3]]`, `[["new",101,4],["new",102,2]]`), 10)
	if !ok || book.Nonce != 100 || book.Bids.Price[0] != 100 || book.Asks.Price[0] != 101 {
		t.Fatalf("snapshot %+v", book)
	}
	book, ok = exg.applyBook(m, bookMsg("change", 100, 101, `[["change",100,7],["delete",99,0]]`, `[["new",100.5,1]]`), 10)
	if !ok || book.Nonce != 101 || len(book.Bids.Price) != 1 || book.Bids.Size[0] != 7 || book.Asks.Price[0] != 100.5 {
		t.Fatalf("change %+v bids %v asks %v", book, book.Bids, book.Asks)
	}
	if _, ok = exg.applyBook(m, bookMsg("change", 105, 106, `[]`, `[]`), 10); ok {
		t.Fatal("gap must be rejected")
	}
	if exg.OrderBooks[m.Symbol] != nil {
		t.Fatal("gapped book must be dropped until the next snapshot")
	}
	if _, ok = exg.applyBook(m, bookMsg("change", 106, 107, `[]`, `[]`), 10); ok {
		t.Fatal("change without a book must be rejected")
	}
}

func TestChannelOf(t *testing.T) {
	cases := map[string]string{
		banexg.WsKey(keyBook, "BTC-PERPETUAL"):        "book.BTC-PERPETUAL.100ms",
		banexg.WsKey(keyTrades, "ETH-25DEC26-3000-C"): "trades.ETH-25DEC26-3000-C.100ms",
		banexg.WsKey(keyChart, "BTC-PERPETUAL", "60"): "chart.trades.BTC-PERPETUAL.60",
		banexg.WsKey(keyTicker, "BTC-PERPETUAL"):      "ticker.BTC-PERPETUAL.100ms",
		banexg.WsKey(keyMyTrades, "any", "any"):       "user.trades.any.any.raw",
		banexg.WsKey(keyMyTrades, "BTC-PERPETUAL"):    "user.trades.BTC-PERPETUAL.raw",
		banexg.WsKey(keyBalance, "BTC"):               "user.portfolio.BTC",
	}
	for key, want := range cases {
		if got := channelOf(key); got != want {
			t.Errorf("%s got %s want %s", key, got, want)
		}
	}
}

func TestBookDepth(t *testing.T) {
	for in, want := range map[int]int{0: 20, 1: 1, 7: 10, 21: 50, 300: 1000, 99999: 10000} {
		if got := bookDepth(in); got != want {
			t.Errorf("bookDepth(%d)=%d want %d", in, got, want)
		}
	}
}

// A real testnet market fill: the order row carries no commission, the fee is only on the fills.
func TestParseOrderResult_RealMarketFill(t *testing.T) {
	exg := newTestExg(t)
	loadMarkets(t, exg)
	raw, err := os.ReadFile("testdata/order_market_buy.json")
	if err != nil {
		t.Fatal(err)
	}
	res, info, err2 := utils.DecodeItem[OrderResult](raw)
	if err2 != nil {
		t.Fatal(err2)
	}
	od := exg.parseOrderResult(res, info)
	if od.Status != banexg.OdStatusFilled || od.Type != banexg.OdTypeMarket || od.Average != 47430 || od.Cost != 10 ||
		od.Fee == nil || od.Fee.Currency != "BTC" || od.Fee.Cost != 1.1e-7 || len(od.Trades) != 1 || od.Trades[0].Maker {
		t.Fatalf("order %+v fee %+v", od, od.Fee)
	}
}

// Error bodies seen on the testnet.
func TestMapError_RealBodies(t *testing.T) {
	cases := []struct {
		body string
		want int
	}{
		{`{"jsonrpc":"2.0","error":{"message":"other_reject invalid_reduce_only_order","code":11030},"testnet":true}`, errs.CodeReduceOnlyRejected},
		{`{"jsonrpc":"2.0","error":{"message":"Invalid params","data":{"reason":"must be a multiple of contract size","param":"amount"},"code":-32602}}`, errs.CodePrecisionViolation},
		{`{"jsonrpc":"2.0","error":{"message":"Invalid params","data":{"reason":"must conform to tick size","param":"price"},"code":-32602}}`, errs.CodePrecisionViolation},
		{`{"jsonrpc":"2.0","error":{"message":"Invalid params","data":{"reason":"trigger is required","param":"trigger"},"code":-32602}}`, errs.CodeParamInvalid},
		{`{"jsonrpc":"2.0","error":{"message":"not_enough_funds","code":10009}}`, errs.CodeInsufficientFunds},
		{`{"jsonrpc":"2.0","error":{"message":"not_enough_funds_in_currency","code":10039}}`, errs.CodeInsufficientFunds},
		{`{"jsonrpc":"2.0","error":{"message":"order_not_found","code":10004}}`, errs.CodeOrderNotFound},
		{`{"jsonrpc":"2.0","error":{"message":"other_reject rate_throttle: Rate throttle","code":11030}}`, errs.CodeRateLimit},
		{`{"jsonrpc":"2.0","error":{"message":"other_reject connection_not_ready","code":11030}}`, errs.CodeSystemBusy},
		{`{"jsonrpc":"2.0","error":{"message":"price_too_high","data":{"reason":"48859.5"},"code":10007}}`, errs.CodeOrderRejected},
		{`{"jsonrpc":"2.0","error":{"message":"post_only_not_allowed","code":11055}}`, errs.CodeParamInvalid},
	}
	for _, c := range cases {
		if err := mapError(nil, 400, c.body); err == nil || err.Code != c.want {
			t.Errorf("%s -> %v, want code %d", c.body, err, c.want)
		}
	}
}

// Stop/take orders must carry a trigger source (Deribit rejects them otherwise); the native param overrides the default.
func TestCreateOrder_TriggerDefault(t *testing.T) {
	var queries []url.Values
	var lock sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/buy") || strings.HasSuffix(r.URL.Path, "/sell") {
			lock.Lock()
			queries = append(queries, r.URL.Query())
			lock.Unlock()
		}
		file := "testdata/order_market_buy.json"
		if strings.HasSuffix(r.URL.Path, "get_instruments") {
			file = "testdata/instruments.json"
		}
		raw, _ := os.ReadFile(file)
		fmt.Fprintf(w, `{"jsonrpc":"2.0","result":%s}`, raw)
	}))
	defer srv.Close()
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "id", banexg.OptApiSecret: "secret",
		banexg.OptHosts: map[string]interface{}{HostRest: srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	loadMarkets(t, exg)
	for _, params := range []map[string]interface{}{
		{banexg.ParamStopLossPrice: 45000.0},
		{banexg.ParamTakeProfitPrice: 45000.0, banexg.ParamTriggerBy: "mark"},
		nil,
	} {
		if _, err = exg.CreateOrder("BTC/USD:BTC", banexg.OdTypeLimit, banexg.OdSideSell, 10, 44000, params); err != nil {
			t.Fatal(err)
		}
	}
	if len(queries) != 3 || queries[0].Get("trigger") != "last_price" || queries[0].Get("type") != "stop_limit" ||
		queries[1].Get("trigger") != "mark_price" || queries[1].Get("type") != "take_limit" || queries[2].Has("trigger") {
		t.Fatalf("queries: %v", queries)
	}
}
