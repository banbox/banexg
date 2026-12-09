package pacifica

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
	"github.com/banbox/banexg/utils"
)

type vectors struct {
	SeedHex    string `json:"seed_hex"`
	Pubkey     string `json:"pubkey"`
	KeypairB58 string `json:"keypair_b58"`
	Cases      []struct {
		Type         string                 `json:"type"`
		Payload      map[string]interface{} `json:"payload"`
		Timestamp    int64                  `json:"timestamp"`
		ExpiryWindow int64                  `json:"expiry_window"`
		Message      string                 `json:"message"`
		Signature    string                 `json:"signature"`
	} `json:"cases"`
}

func loadVectors(t *testing.T) *vectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/sign_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func TestSignVectors(t *testing.T) {
	v := loadVectors(t)
	seed, _ := hex.DecodeString(v.SeedHex)
	key := ed25519.NewKeyFromSeed(seed)
	if got := pubAddress(key); got != v.Pubkey {
		t.Fatalf("pubkey %s want %s", got, v.Pubkey)
	}
	fromPair, err := parseSecret(v.KeypairB58)
	if err != nil || !bytes.Equal(fromPair, key) {
		t.Fatalf("keypair parse %v", err)
	}
	fromSeed, err := parseSecret(onchain.Base58Encode(seed))
	if err != nil || !bytes.Equal(fromSeed, key) {
		t.Fatalf("seed parse %v", err)
	}
	if len(v.Cases) < 5 {
		t.Fatalf("only %d vectors", len(v.Cases))
	}
	for i, c := range v.Cases {
		msg, merr := signedMessage(c.Type, c.Timestamp, c.ExpiryWindow, c.Payload)
		if merr != nil || msg != c.Message {
			t.Errorf("case %d message\n got %s\nwant %s (%v)", i, msg, c.Message, merr)
		}
		sig, err := signPayload(key, c.Type, c.Timestamp, c.ExpiryWindow, c.Payload)
		if err != nil || sig != c.Signature {
			t.Errorf("case %d signature %s want %s (%v)", i, sig, c.Signature, err)
		}
	}
}

func TestParseSecretInvalid(t *testing.T) {
	for _, s := range []string{"", "0OIl", "2g", onchain.Base58Encode(make([]byte, 40))} {
		if _, err := parseSecret(s); err == nil {
			t.Errorf("secret %q must be rejected", s)
		}
	}
}

// The wire keys that differ only by case must not overwrite each other.
func TestCaseSensitiveKeys(t *testing.T) {
	c, _, err := utils.DecodeItem[candle]([]byte(`{"t":1000,"T":2000,"s":"BTC","i":"1m","o":"1","c":"2","h":"3","l":"0.5","v":"9","n":4}`))
	if err != nil || c.Start != 1000 || c.End != 2000 || c.Interval != "1m" || c.Trades != 4 || float64(c.Close) != 2 {
		t.Fatalf("candle %+v %v", c, err)
	}
	b, _, err := utils.DecodeItem[wsBBO]([]byte(`{"s":"BTC","i":7,"t":5,"b":"10","B":"1.5","a":"11","A":"2.5"}`))
	if err != nil || float64(b.Bid) != 10 || float64(b.BidAmt) != 1.5 || float64(b.Ask) != 11 || float64(b.AskAmt) != 2.5 || b.ID != 7 {
		t.Fatalf("bbo %+v %v", b, err)
	}
	o, _, err := utils.DecodeItem[wsOrder]([]byte(`{"i":1559665358,"I":"12345678-1234-1234-1234-123456789abc","s":"BTC","d":"bid","p":"89501","ip":"89500","a":"0.5","f":"0.2","oe":"make","os":"partially_filled","ot":"limit","r":false,"ct":1,"ut":2}`))
	if err != nil || o.ID != "1559665358" || o.ClientID != "12345678-1234-1234-1234-123456789abc" || float64(o.Filled) != 0.2 || float64(o.InitPrice) != 89500 {
		t.Fatalf("order %+v %v", o, err)
	}
	p, _, err := utils.DecodeItem[wsPosition]([]byte(`{"s":"BTC","d":"ask","a":"0.1","p":"100","m":"0","f":"0","i":true,"l":null,"t":3,"I":"8f14e45f-ceea-467a-9575-4a1c2b3d4e5f","li":9}`))
	if err != nil || !p.Isolated || p.PositionD != "8f14e45f-ceea-467a-9575-4a1c2b3d4e5f" || p.Side != "ask" {
		t.Fatalf("position %+v %v", p, err)
	}
	f, _, err := utils.DecodeItem[wsFill]([]byte(`{"h":5,"i":6,"I":null,"s":"BTC","p":"89477","o":"89505","a":"0.00036","te":"fulfill_taker","ts":"close_long","tc":"normal","f":"0.012885","n":"-0.022965","t":7}`))
	if err != nil || f.History != 5 || f.OrderID != "6" || float64(f.Entry) != 89505 || float64(f.Pnl) != -0.022965 || f.Event != "fulfill_taker" {
		t.Fatalf("fill %+v %v", f, err)
	}
	r, _, err := utils.DecodeItem[wsAccInfo]([]byte(`{"ae":"2000","as":"1500","aw":"1400","b":"2000","mu":"500","t":1,"sb":[{"s":"SOL","a":"1.5","aw":"1","pb":"0"}]}`))
	if err != nil || float64(r.Equity) != 2000 || float64(r.Withdraw) != 1400 || len(r.Spot) != 1 || float64(r.Spot[0].Withdraw) != 1 {
		t.Fatalf("acc info %+v %v", r, err)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   int
	}{
		{429, `{"error":"Too many requests"}`, errs.CodeRateLimit},
		{422, `{"success":false,"error":"insufficient","code":5}`, errs.CodeInsufficientFunds},
		{422, `{"success":false,"error":"nf","code":6}`, errs.CodeOrderNotFound},
		{422, `{"success":false,"error":"x","code":9999}`, errs.CodeExchangeError},
		{400, `{"error":"Invalid signature","error_id":"signature_invalid"}`, errs.CodeAccKeyError},
		{400, `{"error":"expired","error_id":"signature_expired"}`, errs.CodeExpired},
		{500, `{"error":"oops"}`, errs.CodeServerError},
	}
	for _, c := range cases {
		err := mapApiError(&banexg.Entry{}, c.status, c.body)
		if err == nil || err.Code != c.code {
			t.Errorf("%d %s => %v want %d", c.status, c.body, err, c.code)
		}
	}
	if err := mapApiError(&banexg.Entry{Risky: true}, 502, ""); err == nil || err.Code != errs.CodeExecutionUnknown {
		t.Errorf("risky 5xx => %v", err)
	}
	if err := mapBodyError(nil, 200, `{"success":false,"error":"bad","code":3}`); err == nil || err.Code != errs.CodeSymbolInvalid {
		t.Errorf("body error => %v", err)
	}
	if mapBodyError(nil, 200, `{"success":true}`) != nil || mapBodyError(nil, 200, `{"data":[]}`) != nil {
		t.Error("success bodies must not map to errors")
	}
}

func TestStatusMapping(t *testing.T) {
	for _, c := range [][3]string{
		{"open", "", banexg.OdStatusOpen}, {"partially_filled", "", banexg.OdStatusPartFilled}, {"filled", "", banexg.OdStatusFilled},
		{"cancelled", "cancel", banexg.OdStatusCanceled}, {"cancelled", "expired", banexg.OdStatusExpired}, {"rejected", "", banexg.OdStatusRejected},
	} {
		if got := mapStatus(c[0], c[1]); got != c[2] {
			t.Errorf("%v => %s", c, got)
		}
	}
	if fillSide("open_long") != "buy" || fillSide("close_short") != "buy" || fillSide("open_short") != "sell" || fillSide("close_long") != "sell" {
		t.Error("fill side mapping")
	}
}

func TestClientOrderID(t *testing.T) {
	e := &Pacifica{}
	for _, rnd := range []bool{false, true} {
		id := e.BuildClientOrderID("bot", 123456789, "", rnd)
		if !isUUID(id) || id[14] != '4' || id[19] != '8' {
			t.Fatalf("not a v4 uuid: %s", id)
		}
		if got := e.ParseClientOrderID("bot", id); got != 123456789 {
			t.Fatalf("parse %s = %d", id, got)
		}
		if got := e.ParseClientOrderID("other", id); got != 0 {
			t.Fatalf("other namespace parsed %d", got)
		}
	}
	if e.ParseClientOrderID("bot", "not-a-uuid") != 0 {
		t.Fatal("invalid id must parse to 0")
	}
}

const infoJSON = `{"success":true,"data":[
{"symbol":"BTC","tick_size":"1","min_tick":"1","max_tick":"1000000","lot_size":"0.00001","max_leverage":50,"isolated_only":false,"min_order_size":"10","max_order_size":"5000000","funding_rate":"0.0000125","next_funding_rate":"0.0000125","created_at":1748000000000,"instrument_type":"perp","base_asset":"BTC"},
{"symbol":"SOL-USDC","tick_size":"0.01","min_tick":"0.01","max_tick":"10000","lot_size":"0.01","max_leverage":1,"isolated_only":true,"min_order_size":"10","max_order_size":"100000","created_at":1748000000000,"instrument_type":"spot","base_asset":"SOL"}]}`

type fakeServer struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []*http.Request
	body []string
	resp map[string]string // path -> response
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{resp: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.reqs, f.body = append(f.reqs, r), append(f.body, string(b))
		out, ok := f.resp[r.URL.Path]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(404)
			out = `{"error":"not found"}`
		}
		if strings.HasPrefix(out, "422:") {
			w.WriteHeader(422)
			out = out[4:]
		}
		io.WriteString(w, out)
	}))
	t.Cleanup(f.srv.Close)
	f.resp["/info"] = infoJSON
	return f
}

func (f *fakeServer) last(t *testing.T) (*http.Request, string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reqs) == 0 {
		t.Fatal("no request")
	}
	return f.reqs[len(f.reqs)-1], f.body[len(f.body)-1]
}

func newTestExg(t *testing.T, f *fakeServer, extra map[string]interface{}) (*Pacifica, *vectors) {
	t.Helper()
	v := loadVectors(t)
	opts := map[string]interface{}{
		banexg.OptHosts: map[string]interface{}{HostRest: f.srv.URL, HostWs: "ws://127.0.0.1:1/ws"}, banexg.OptProxy: "no",
		banexg.OptApiKey: v.Pubkey, banexg.OptApiSecret: v.KeypairB58,
		banexg.OptMarketType: banexg.MarketLinear, banexg.OptContractType: banexg.MarketSwap,
	}
	for k, x := range extra {
		opts[k] = x
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	exg.EnableRateLimit = banexg.BoolFalse
	t.Cleanup(func() { exg.Close() })
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, v
}

func TestMarkets(t *testing.T) {
	exg, _ := newTestExg(t, newFake(t), map[string]interface{}{banexg.OptCareMarkets: []string{banexg.MarketSpot, banexg.MarketLinear}})
	m := exg.Markets["BTC/USDC:USDC"]
	if m == nil || !m.Swap || m.Settle != usdc || m.Limits.Leverage.Max != 50 || m.Precision.Price != 1 || m.Precision.Amount != 0.00001 || m.ID != "BTC" {
		t.Fatalf("perp %+v", m)
	}
	s := exg.Markets["SOL/USDC"]
	if s == nil || !s.Spot || s.ID != "SOL-USDC" {
		t.Fatalf("spot %+v", s)
	}
	if mm := maintMargin(m, 1000); mm != 10 {
		t.Fatalf("maint margin %v", mm)
	}
	if _, err := exg.CalcMaintMargin("SOL/USDC", 1000); err == nil {
		t.Fatal("spot has no maintenance margin")
	}
}

func TestSignedOrderRequest(t *testing.T) {
	f := newFake(t)
	f.resp["/orders/create"] = `{"success":true,"data":{"order_id":777}}`
	exg, v := newTestExg(t, f, nil)
	cloid := "12345678-1234-1234-1234-123456789abc"
	od, err := exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.1, 100000, map[string]interface{}{banexg.ParamClientOrderId: cloid})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "777" || od.ClientOrderID != cloid || od.Status != banexg.OdStatusOpen || od.Price != 100000 {
		t.Fatalf("order %+v", od)
	}
	req, body := f.last(t)
	if req.Method != "POST" || req.URL.Path != "/orders/create" || req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("request %s %s", req.Method, req.URL)
	}
	var m map[string]interface{}
	if jerr := json.Unmarshal([]byte(body), &m); jerr != nil {
		t.Fatal(jerr)
	}
	if m["account"] != v.Pubkey || m["symbol"] != "BTC" || m["side"] != "bid" || m["tif"] != "GTC" || m["price"] != "100000" || m["amount"] != "0.1" || m["client_order_id"] != cloid {
		t.Fatalf("body %s", body)
	}
	if _, ok := m["agent_wallet"]; ok {
		t.Fatal("the account signs itself: no agent_wallet")
	}
	ts, window := int64(m["timestamp"].(float64)), int64(m["expiry_window"].(float64))
	payload := map[string]interface{}{}
	for k, x := range m {
		switch k {
		case "account", "signature", "timestamp", "expiry_window":
		default:
			payload[k] = x
		}
	}
	seed, _ := hex.DecodeString(v.SeedHex)
	want, serr := signPayload(ed25519.NewKeyFromSeed(seed), "create_order", ts, window, payload)
	if serr != nil || m["signature"] != want {
		t.Fatalf("signature %v want %s (%v)", m["signature"], want, serr)
	}
	if _, err = exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.1, 100000, map[string]interface{}{banexg.ParamClientOrderId: "bad"}); err == nil {
		t.Fatal("non-UUID client id must be rejected")
	}
}

func TestAgentWalletAndReadOnly(t *testing.T) {
	f := newFake(t)
	f.resp["/orders/cancel"] = `{"success":true}`
	main := "BrZp5bidJ3WUvceSq7X78bhjTfZXeezzGvGEV4hAYKTa"
	exg, v := newTestExg(t, f, map[string]interface{}{banexg.OptApiKey: main})
	if _, err := exg.CancelOrder("42", "BTC/USDC:USDC", nil); err != nil {
		t.Fatal(err)
	}
	_, body := f.last(t)
	var m map[string]interface{}
	_ = json.Unmarshal([]byte(body), &m)
	if m["account"] != main || m["agent_wallet"] != v.Pubkey || m["order_id"] != float64(42) {
		t.Fatalf("agent body %s", body)
	}
	ro, _ := newTestExg(t, f, map[string]interface{}{banexg.OptApiSecret: ""})
	if _, err := ro.CancelOrder("42", "BTC/USDC:USDC", nil); err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("read-only account must not sign: %v", err)
	}
}

func TestBuildOrders(t *testing.T) {
	exg, _ := newTestExg(t, newFake(t), nil)
	m := exg.Markets["BTC/USDC:USDC"]
	mk, err := exg.buildOrder(m, banexg.OdTypeMarket, banexg.OdSideSell, 0.5, 0, map[string]interface{}{banexg.ParamReduceOnly: true, banexg.ParamSlippage: 0.01})
	if err != nil || mk.method != MethodCreateMarket || mk.payload["slippage_percent"] != "1" || mk.payload["reduce_only"] != true || mk.payload["side"] != "ask" {
		t.Fatalf("market %+v %v", mk, err)
	}
	po, err := exg.buildOrder(m, banexg.OdTypeLimit, banexg.OdSideBuy, 0.1, 99999.6, map[string]interface{}{banexg.ParamPostOnly: true})
	if err != nil || po.payload["tif"] != "ALO" || po.payload["price"] != "100000" {
		t.Fatalf("post only %+v %v", po, err)
	}
	st, err := exg.buildOrder(m, "stop_loss_market", banexg.OdSideSell, 0.1, 0, map[string]interface{}{banexg.ParamTriggerPrice: 90000.0})
	if err != nil || st.method != MethodCreateStop {
		t.Fatalf("stop %+v %v", st, err)
	}
	so := st.payload["stop_order"].(map[string]interface{})
	if so["stop_price"] != "90000" || so["amount"] != "0.1" || st.payload["amount"] != nil {
		t.Fatalf("stop payload %+v", st.payload)
	}
	if _, err = exg.buildOrder(m, banexg.OdTypeLimit, banexg.OdSideBuy, 0.1, 0, nil); err == nil {
		t.Fatal("limit without price")
	}
	if _, err = exg.buildOrder(m, banexg.OdTypeLimit, "hold", 0.1, 5, nil); err == nil {
		t.Fatal("bad side")
	}
	if _, err = exg.buildOrder(exg.Markets["SOL/USDC"], banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100, map[string]interface{}{banexg.ParamReduceOnly: true}); err == nil {
		t.Fatal("spot reduce only")
	}
}

func TestFetchBalanceAndPositions(t *testing.T) {
	f := newFake(t)
	f.resp["/account"] = `{"success":true,"data":{"balance":"2000","fee_level":0,"maker_fee":"0.00015","taker_fee":"0.0004","account_equity":"2100","available_to_spend":"1500","available_to_withdraw":"1400","spot_market_value":"100","total_margin_used":"500","updated_at":1700000000000,"spot_balances":[{"symbol":"SOL","amount":"1.5","available_to_withdraw":"1","pending_balance":"0"}]}}`
	f.resp["/account/settings"] = `{"success":true,"data":{"margin_settings":[{"symbol":"BTC","isolated":false,"leverage":10}]}}`
	f.resp["/positions"] = `{"success":true,"data":[{"symbol":"BTC","side":"ask","amount":"0.1","entry_price":"100000","margin":"0","funding":"0","isolated":false,"liquidation_price":"120000","created_at":1,"updated_at":2}]}`
	f.resp["/info/prices"] = `{"success":true,"data":[{"symbol":"BTC","mark":"99000","mid":"99001","oracle":"99002","funding":"0.0000125","next_funding":"0.00001","timestamp":5,"volume_24h":"100","yesterday_price":"98000"}]}`
	exg, v := newTestExg(t, f, nil)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := bal.Assets[usdc]
	if a == nil || a.Total != 2000 || a.Free != 1500 || a.Used != 500 {
		t.Fatalf("perp balance %+v", a)
	}
	req, _ := f.last(t)
	if req.URL.Query().Get("account") != v.Pubkey {
		t.Fatalf("account query %s", req.URL.RawQuery)
	}
	spot, err := exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || spot.Assets["SOL"] == nil || spot.Assets["SOL"].Total != 1.5 || spot.Assets["SOL"].Free != 1 {
		t.Fatalf("spot balance %+v %v", spot, err)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 1 {
		t.Fatalf("positions %v %v", pos, err)
	}
	p := pos[0]
	if p.Side != banexg.PosSideShort || p.Leverage != 10 || p.MarkPrice != 99000 || p.UnrealizedPnl != 100 || p.MaintMargin != 99 {
		t.Fatalf("position %+v", p)
	}
	tk, err := exg.FetchTicker("BTC/USDC:USDC", nil)
	if err != nil || tk.Last != 99001 || tk.MarkPrice != 99000 || tk.IndexPrice != 99002 || tk.Open != 98000 {
		t.Fatalf("ticker %+v %v", tk, err)
	}
	if tk.PreviousClose != tk.Open || tk.PreviousClose <= 0 || math.Abs(tk.Change-(tk.Last-tk.PreviousClose)) > 1e-6 {
		t.Fatalf("change must be Last-PreviousClose: %+v", tk)
	}
}

func TestOrderParsing(t *testing.T) {
	f := newFake(t)
	f.resp["/orders"] = `{"success":true,"data":[{"order_id":1,"client_order_id":null,"symbol":"BTC","side":"bid","price":"90000","initial_amount":"1","filled_amount":"0.25","cancelled_amount":"0","stop_price":null,"order_type":"limit","reduce_only":false,"created_at":10,"updated_at":20},{"order_id":2,"symbol":"BTC","side":"ask","price":"80000","initial_amount":"0.5","filled_amount":"0","stop_price":"81000","order_type":"stop_loss_limit","reduce_only":true,"created_at":11,"updated_at":21}]}`
	f.resp["/orders/history_by_id"] = `{"success":true,"data":[{"history_id":2,"order_id":9,"symbol":"BTC","side":"bid","price":"90000","initial_amount":"1","filled_amount":"1","event_type":"fulfill_limit","order_type":"limit","order_status":"filled","created_at":30},{"history_id":1,"order_id":9,"symbol":"BTC","side":"bid","price":"90000","initial_amount":"1","filled_amount":"0","event_type":"make","order_type":"limit","order_status":"open","created_at":20}]}`
	f.resp["/trades/history"] = `{"success":true,"has_more":false,"data":[{"history_id":5,"order_id":9,"symbol":"BTC","amount":"0.6","price":"90000","fee":"0.5","pnl":"0","event_type":"fulfill_maker","side":"open_long","created_at":31},{"history_id":4,"order_id":9,"symbol":"BTC","amount":"0.4","price":"89000","fee":"0.3","pnl":"0","event_type":"fulfill_taker","side":"open_long","created_at":30}]}`
	exg, _ := newTestExg(t, f, nil)
	open, err := exg.FetchOpenOrders("BTC/USDC:USDC", 0, 0, nil)
	if err != nil || len(open) != 2 {
		t.Fatalf("open %v %v", open, err)
	}
	if o := open[0]; o.Status != banexg.OdStatusPartFilled || o.Remaining != 0.75 || o.Side != banexg.OdSideBuy || o.ID != "1" {
		t.Fatalf("open[0] %+v", o)
	}
	if o := open[1]; o.StopLossPrice != 81000 || o.TriggerPrice != 81000 || !o.ReduceOnly || o.Type != banexg.OdTypeStopLimit {
		t.Fatalf("open[1] %+v", o)
	}
	od, err := exg.FetchOrder("BTC/USDC:USDC", "9", nil)
	if err != nil || od.Status != banexg.OdStatusFilled || od.Price != 90000 || od.Timestamp != 20 || od.Filled != 1 {
		t.Fatalf("order %+v %v", od, err)
	}
	if want := (0.6*90000 + 0.4*89000); od.Cost != want || od.Fee == nil || od.Fee.Cost != 0.8 {
		t.Fatalf("order fills %+v", od)
	}
	trades, err := exg.FetchMyTrades("BTC/USDC:USDC", 0, 10, nil)
	if err != nil || len(trades) != 2 || trades[0].ID != "4" || trades[1].Filled != 1 || !trades[1].Maker || trades[0].Side != banexg.OdSideBuy {
		t.Fatalf("trades %+v %v", trades, err)
	}
	if trades[0].PosSide != banexg.PosSideBoth {
		t.Fatalf("one-way fill must report posSide both: %+v", trades[0])
	}
}

func TestCreateOrderBusinessError(t *testing.T) {
	f := newFake(t)
	f.resp["/orders/create"] = `422:{"success":false,"error":"insufficient margin","code":28}`
	exg, _ := newTestExg(t, f, nil)
	_, err := exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100000, nil)
	if err == nil || err.Code != errs.CodeInsufficientMargin {
		t.Fatalf("err %v", err)
	}
}

func TestSubscription(t *testing.T) {
	cases := map[string]string{
		wsKey(WsBook, "BTC"):         `{"agg_level":1,"source":"book","symbol":"BTC"}`,
		wsKey(WsCandle, "BTC", "1m"): `{"interval":"1m","source":"candle","symbol":"BTC"}`,
		WsPrices:                     `{"source":"prices"}`,
		wsKey(WsAccOrders, "abc123"): `{"account":"abc123","source":"account_order_updates"}`,
		wsKey(WsTrades, "SOL-USDC"):  `{"source":"trades","symbol":"SOL-USDC"}`,
	}
	for key, want := range cases {
		raw, _ := json.Marshal(subscription(key))
		if string(raw) != want {
			t.Errorf("%s => %s want %s", key, raw, want)
		}
	}
}

func TestWsFillProgress(t *testing.T) {
	exg, _ := newTestExg(t, newFake(t), nil)
	if exg.parseWsOrderUpdate(&wsOrder{ID: "9", Symbol: "BTC", Side: "bid", Amount: 1, Status: "open", Event: "make"}) != nil {
		t.Fatal("live order update emits nothing")
	}
	first := exg.parseWsFill(&wsFill{OrderID: "9", Symbol: "BTC", Side: "open_long", Amount: 0.4, Price: 100, Event: "fulfill_maker", Time: 1})
	last := exg.parseWsFill(&wsFill{OrderID: "9", Symbol: "BTC", Side: "open_long", Amount: 0.6, Price: 100, Event: "fulfill_taker", Time: 2})
	if first.State != banexg.OdStatusPartFilled || first.Filled != 0.4 || last.State != banexg.OdStatusFilled || last.Filled != 1 || last.Maker {
		t.Fatalf("fills %+v %+v", first, last)
	}
	end := exg.parseWsOrderUpdate(&wsOrder{ID: "10", Symbol: "BTC", Side: "ask", Amount: 2, Filled: 0.5, Status: "cancelled", Event: "cancel", Updated: 5})
	if end == nil || end.State != banexg.OdStatusCanceled || end.Filled != 0.5 || end.Amount != 2 {
		t.Fatalf("end %+v", end)
	}
}
