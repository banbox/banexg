package paradex

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/gorilla/websocket"
)

const testPriv = "0x139fe4d6f02e666e86a6f58e65060f115cd3c185bd9e98bd829636931458f79"
const testAddr = "0x1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcd"

type recorded struct {
	Method, Path, Query string
	Header              http.Header
	Body                map[string]interface{}
}

// stub is an in-process Paradex: REST with canned answers and a websocket that speaks SBE.
type stub struct {
	t     *testing.T
	srv   *httptest.Server
	mu    sync.Mutex
	reqs  []recorded
	rsp   map[string]func() (int, string) // "METHOD /path" -> response
	wsReq chan map[string]interface{}     // json-rpc requests received
	wsOut chan *websocket.PreparedMessage // frames pushed to the connection
	wsURL chan string
}

func fakeJWT(exp time.Time) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(fmt.Sprintf(`{"exp":%d}`, exp.Unix()))) + ".sig"
}

var testdata = banexgtest.Fixture

func newStub(t *testing.T) (*Paradex, *stub) {
	t.Helper()
	s := &stub{t: t, rsp: map[string]func() (int, string){}, wsReq: make(chan map[string]interface{}, 64),
		wsOut: make(chan *websocket.PreparedMessage, 16), wsURL: make(chan string, 4)}
	ok := func(body string) func() (int, string) { return func() (int, string) { return 200, body } }
	s.rsp["GET /v1/system/config"] = ok(`{"starknet_chain_id":"PRIVATE_SN_PARACLEAR_MAINNET"}`)
	s.rsp["POST /v1/auth/"] = ok(`{"jwt_token":"` + fakeJWT(time.Now().Add(5*time.Minute)) + `"}`)
	s.rsp["GET /v1/markets"] = ok(testdata(t, "markets.json"))
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/", s.rest)
	upgrader := websocket.Upgrader{}
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		s.wsURL <- r.URL.RawQuery
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		go func() {
			for m := range s.wsOut {
				if c.WritePreparedMessage(m) != nil {
					return
				}
			}
		}()
		for {
			var req map[string]interface{}
			if err := c.ReadJSON(&req); err != nil {
				return
			}
			s.wsReq <- req
		}
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	opts := map[string]interface{}{
		banexg.OptApiSecret: testPriv, banexg.OptUID: testAddr,
		banexg.OptHosts: map[string]interface{}{HostApi: s.srv.URL + "/v1", HostWs: "ws" + strings.TrimPrefix(s.srv.URL, "http") + "/ws"},
	}
	exg, xerr := New(opts)
	if xerr != nil {
		t.Fatal(xerr)
	}
	exg.ExgInfo.Name = "Paradex-stub-" + t.Name() // markets are cached globally by exchange name
	exg.RateLimit = 1
	t.Cleanup(func() { _ = exg.Close() })
	return exg, s
}

func (s *stub) rest(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	rec := recorded{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone()}
	if len(data) > 0 {
		_ = json.Unmarshal(data, &rec.Body)
	}
	s.mu.Lock()
	s.reqs = append(s.reqs, rec)
	key := r.Method + " " + r.URL.Path
	fn := s.rsp[key]
	if fn == nil {
		for k, f := range s.rsp { // prefix routes such as "POST /v1/auth/"
			if strings.HasSuffix(k, "/") && strings.HasPrefix(key, k) {
				fn = f
			}
		}
	}
	s.mu.Unlock()
	if fn == nil {
		http.Error(w, `{"error":"NOT_FOUND","message":"no route `+key+`"}`, 404)
		return
	}
	code, body := fn()
	w.WriteHeader(code)
	_, _ = w.Write([]byte(body))
}

func (s *stub) find(method, path string) *recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.reqs) - 1; i >= 0; i-- {
		if s.reqs[i].Method == method && s.reqs[i].Path == path {
			return &s.reqs[i]
		}
	}
	return nil
}

func TestMarkets(t *testing.T) {
	exg, s := newStub(t)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	m, err := exg.GetMarket("ETH/USD:USDC")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "ETH-USD-PERP" || !m.Linear || !m.Swap || m.Settle != "USDC" || m.Precision.Price <= 0 || m.Precision.Amount <= 0 ||
		m.Limits.Leverage.Max < 2 || !m.Active {
		t.Fatalf("bad market %+v %+v", m, m.Precision)
	}
	if q := s.find("GET", "/v1/markets").Query; q != "asset_kind=PERP" {
		t.Fatalf("markets must be filtered to perps, got %q", q)
	}
}

func TestMarketData(t *testing.T) {
	exg, s := newStub(t)
	s.rsp["GET /v1/markets/summary"] = func() (int, string) { return 200, testdata(t, "summary_eth.json") }
	s.rsp["GET /v1/markets/klines"] = func() (int, string) { return 200, testdata(t, "klines.json") }
	s.rsp["GET /v1/orderbook/ETH-USD-PERP"] = func() (int, string) { return 200, testdata(t, "book.json") }
	s.rsp["GET /v1/funding/data"] = func() (int, string) { return 200, testdata(t, "funding.json") }
	const sym = "ETH/USD:USDC"
	tk, err := exg.FetchTicker(sym, nil)
	if err != nil || tk.Last <= 0 || tk.Ask < tk.Bid || tk.MarkPrice <= 0 || tk.QuoteVolume <= 0 {
		t.Fatalf("ticker %v %+v", err, tk)
	}
	if tk.PreviousClose != tk.Open || math.Abs(tk.Change-(tk.Last-tk.PreviousClose)) > 1e-6 {
		t.Fatalf("change must be Last-PreviousClose: %+v", tk)
	}
	ks, err := exg.FetchOHLCV(sym, "1h", 1796702400000, 10, nil)
	if err != nil || len(ks) != 2 {
		t.Fatalf("klines %v %v", err, ks)
	}
	for _, k := range ks {
		if k.Low > k.Open || k.Low > k.Close || k.High < k.Open || k.High < k.Close || k.Volume <= 0 || k.Quote <= 0 {
			t.Fatalf("bad kline %+v", k)
		}
	}
	ob, err := exg.FetchOrderBook(sym, 2, nil)
	if err != nil || len(ob.Asks.Price) == 0 || ob.Bids.Price[0] <= 0 {
		t.Fatalf("book %v %+v", err, ob)
	}
	rates, err := exg.FetchFundingRateHistory(sym, 0, 3, nil)
	if err != nil || len(rates) == 0 {
		t.Fatalf("funding %v %v", err, rates)
	}
	for i := 1; i < len(rates); i++ {
		if rates[i].Timestamp < rates[i-1].Timestamp {
			t.Fatal("funding history must be ascending")
		}
	}
}

const orderJSON = `{"id":"1681462103","client_id":"c1","market":"ETH-USD-PERP","side":"BUY","type":"LIMIT","status":"OPEN",
"instruction":"GTC","size":"0.5","remaining_size":"0.5","price":"1000.5","avg_fill_price":"","created_at":1700000000000,"last_updated_at":1700000000001,"flags":[]}`

func TestCreateCancelOrder(t *testing.T) {
	exg, s := newStub(t)
	s.rsp["POST /v1/orders"] = func() (int, string) { return 201, orderJSON }
	s.rsp["DELETE /v1/orders/1681462103"] = func() (int, string) { return 204, "" }
	s.rsp["GET /v1/orders/1681462103"] = func() (int, string) { return 200, orderJSON }
	exg.Options[banexg.OptNoTrade] = false
	od, err := exg.CreateOrder("ETH/USD:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.5, 1000.5,
		map[string]interface{}{banexg.ParamClientOrderId: "c1", banexg.ParamPostOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "1681462103" || od.Status != banexg.OdStatusOpen || od.Price != 1000.5 {
		t.Fatalf("order %+v", od)
	}
	rec := s.find("POST", "/v1/orders")
	if rec.Body["market"] != "ETH-USD-PERP" || rec.Body["side"] != "BUY" || rec.Body["type"] != "LIMIT" ||
		rec.Body["size"] != "0.5" || rec.Body["price"] != "1000.5" || rec.Body["instruction"] != "POST_ONLY" || rec.Body["client_id"] != "c1" {
		t.Fatalf("body %v", rec.Body)
	}
	if !strings.HasPrefix(rec.Header.Get("Authorization"), "Bearer ") {
		t.Fatalf("missing token: %v", rec.Header)
	}
	sig, _ := rec.Body["signature"].(string)
	if !strings.HasPrefix(sig, `["`) || rec.Body["signature_timestamp"] == nil {
		t.Fatalf("unsigned order: %v", rec.Body)
	}
	// the exact signature of the body fields is checked against the vectors in TestOrderVectors: re-derive it
	ts := int64(rec.Body["signature_timestamp"].(float64))
	td, _ := orderTypedData("PRIVATE_SN_PARACLEAR_MAINNET", &orderSign{Market: "ETH-USD-PERP", Side: "BUY", Type: "LIMIT",
		Size: "0.5", Price: "1000.5", Timestamp: ts})
	want, _ := signTyped(td, bigHex(t, testAddr), bigHex(t, testPriv))
	if sig != want {
		t.Fatalf("signature %s want %s", sig, want)
	}
	if _, err = exg.CancelOrder("1681462103", "ETH/USD:USDC", nil); err != nil {
		t.Fatal(err)
	}
	got, err := exg.FetchOrder("ETH/USD:USDC", "1681462103", nil)
	if err != nil || got.ID != "1681462103" {
		t.Fatalf("fetch %v %+v", err, got)
	}
}

func TestOrderErrors(t *testing.T) {
	exg, s := newStub(t)
	exg.Options[banexg.OptNoTrade] = false
	s.rsp["POST /v1/orders"] = func() (int, string) {
		return 400, `{"error":"INVALID_ORDER_SIZE","message":"too small"}`
	}
	_, err := exg.CreateOrder("ETH/USD:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.5, 1000, nil)
	if err == nil || !strings.Contains(err.Message(), "INVALID_ORDER_SIZE") {
		t.Fatalf("want mapped error, got %v", err)
	}
	s.rsp["POST /v1/orders"] = func() (int, string) { return 502, `bad gateway` }
	_, err = exg.CreateOrder("ETH/USD:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.5, 1000, nil)
	if err == nil || err.Code != errs.CodeExecutionUnknown {
		t.Fatalf("5xx on an order must be unknown execution, got %v", err)
	}
	if _, err = exg.CreateOrder("ETH/USD:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.5, 1000.123456789, nil); err == nil {
		t.Fatal("too many decimals must be refused or rounded to the tick")
	}
}

func TestAccount(t *testing.T) {
	exg, s := newStub(t)
	s.rsp["GET /v1/balance"] = func() (int, string) {
		return 200, `{"results":[{"token":"USDC","size":"1000.5","last_updated_at":1}]}`
	}
	s.rsp["GET /v1/account"] = func() (int, string) {
		return 200, `{"account":"0x1","account_value":"1010","free_collateral":"800","initial_margin_requirement":"100","total_collateral":"1000.5","settlement_asset":"USDC","updated_at":2}`
	}
	s.rsp["GET /v1/positions"] = func() (int, string) {
		return 200, `{"results":[{"id":"p1","market":"ETH-USD-PERP","side":"SHORT","status":"OPEN","size":"-2","average_entry_price":"1500","cost":"-3000","unrealized_pnl":"10","leverage":"5","liquidation_price":"1900","last_updated_at":3},
{"id":"p2","market":"BTC-USD-PERP","side":"LONG","status":"CLOSED","size":"0","last_updated_at":3}]}`
	}
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := bal.Assets["USDC"]
	if a == nil || a.Free != 800 || a.Used != 100 || a.Total != 1000.5 || a.UPol != 9.5 {
		t.Fatalf("balance %+v", a)
	}
	ps, err := exg.FetchPositions(nil, nil)
	if err != nil || len(ps) != 1 {
		t.Fatalf("positions %v %v", err, ps)
	}
	p := ps[0]
	if p.Side != banexg.PosSideShort || p.Contracts != 2 || p.EntryPrice != 1500 || p.Leverage != 5 || p.Notional != 3000 {
		t.Fatalf("position %+v", p)
	}
}

// ---- SBE frames and the websocket ----

type frame struct{ b []byte }

func (f *frame) u8(v int)    { f.b = append(f.b, byte(v)) }
func (f *frame) i64(v int64) { f.b = binary.LittleEndian.AppendUint64(f.b, uint64(v)) }
func (f *frame) u16(v int)   { f.b = binary.LittleEndian.AppendUint16(f.b, uint16(v)) }
func (f *frame) str(s string) {
	f.u8(len(s))
	f.b = append(f.b, s...)
}
func (f *frame) pad(n int) { f.b = append(f.b, make([]byte, n)...) }

func header(block, tpl int) *frame {
	f := &frame{}
	f.u16(block)
	f.u16(tpl)
	f.u16(1)
	f.u16(3)
	return f
}

func fx(v float64) int64 { return int64(v * 1e8) }

func tradeFrame(market, id string, price, size float64) []byte {
	f := header(50, tplTrade)
	f.i64(0)
	f.i64(0)
	f.i64(7)
	f.u8(1) // BUY
	f.i64(fx(price))
	f.i64(fx(size))
	f.i64(1700000000123000) // microseconds
	f.u8(1)
	f.str(market)
	f.str(id)
	return f.b
}

func bookFrame(market string, bids, asks [][2]float64) []byte {
	f := header(16, tplBook)
	f.i64(1700000000456000)
	f.i64(99)
	for _, side := range [][][2]float64{bids, asks} {
		f.u16(16)
		f.u16(len(side))
		for _, l := range side {
			f.i64(fx(l[0]))
			f.i64(fx(l[1]))
		}
	}
	f.str(market)
	return f.b
}

func TestSbeDecode(t *testing.T) {
	msg, err := decodeWsFrame(nil, tradeFrame("ETH-USD-PERP", "1234567890123456789012345678", 1500.5, 0.25))
	if err != nil {
		t.Fatal(err)
	}
	var env wsMsg
	if e := json.Unmarshal([]byte(msg.Text), &env); e != nil || env.Params.Channel != "trades.ETH-USD-PERP" {
		t.Fatalf("%v %s", e, msg.Text)
	}
	var tr Trade
	_ = json.Unmarshal(env.Params.Data, &tr)
	if tr.ID != "1234567890123456789012345678" || tr.Side != "BUY" || tr.Price != 1500.5 || tr.Size != 0.25 || tr.CreatedAt != 1700000000123 {
		t.Fatalf("trade %+v", tr)
	}
	// a truncated frame is an error, JSON text passes through untouched
	if _, err = decodeWsFrame(nil, tradeFrame("ETH-USD-PERP", "1", 1, 1)[:62]); err == nil {
		t.Fatal("truncated frame must fail")
	}
	txt, err := decodeWsFrame(nil, []byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	if err != nil || !strings.HasPrefix(txt.Text, "{") {
		t.Fatalf("json passthrough %v %v", err, txt)
	}
}

func recvReq(t *testing.T, s *stub) map[string]interface{} {
	t.Helper()
	select {
	case r := <-s.wsReq:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("no ws request")
		return nil
	}
}

func push(t *testing.T, s *stub, binary bool, data []byte) {
	t.Helper()
	typ := websocket.TextMessage
	if binary {
		typ = websocket.BinaryMessage
	}
	pm, err := websocket.NewPreparedMessage(typ, data)
	if err != nil {
		t.Fatal(err)
	}
	s.wsOut <- pm
}

func TestWatchPublic(t *testing.T) {
	exg, s := newStub(t)
	const sym = "ETH/USD:USDC"
	books, err := exg.WatchOrderBooks([]string{sym}, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if q := <-s.wsURL; q != "sbeSchemaId=1&sbeSchemaVersion=3" {
		t.Fatalf("ws query %q", q)
	}
	sub := recvReq(t, s)
	if ch := sub["params"].(map[string]interface{})["channel"]; sub["method"] != "subscribe" || ch != "order_book.ETH-USD-PERP.snapshot@15@100ms" {
		t.Fatalf("sub %v", sub)
	}
	trades, err := exg.WatchTrades([]string{sym}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ch := recvReq(t, s)["params"].(map[string]interface{})["channel"]; ch != "trades.ETH-USD-PERP" {
		t.Fatalf("trade sub %v", ch)
	}
	push(t, s, true, bookFrame("ETH-USD-PERP", [][2]float64{{1500, 1}, {1499, 2}, {1498, 3}}, [][2]float64{{1501, 1}, {1502, 2}}))
	push(t, s, true, tradeFrame("ETH-USD-PERP", "28digitid", 1500.5, 0.25))
	select {
	case ob := <-books:
		if ob.Symbol != sym || len(ob.Bids.Price) != 2 || ob.Bids.Price[0] != 1500 || ob.Asks.Price[0] != 1501 || ob.TimeStamp != 1700000000456 {
			t.Fatalf("book %+v", ob)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no book")
	}
	select {
	case tr := <-trades:
		if tr.Symbol != sym || tr.Price != 1500.5 || tr.Amount != 0.25 || tr.Side != banexg.OdSideBuy || tr.ID != "28digitid" {
			t.Fatalf("trade %+v", tr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no trade")
	}
	if err = exg.UnWatchTrades([]string{sym}, nil); err != nil {
		t.Fatal(err)
	}
	if r := recvReq(t, s); r["method"] != "unsubscribe" {
		t.Fatalf("unsub %v", r)
	}
}

func TestWatchPrivate(t *testing.T) {
	exg, s := newStub(t)
	fills, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := recvReq(t, s); r["method"] != "auth" || r["params"].(map[string]interface{})["bearer"] == "" {
		t.Fatalf("first request must sign in: %v", r)
	}
	if ch := recvReq(t, s)["params"].(map[string]interface{})["channel"]; ch != "fills.ALL" {
		t.Fatalf("fills sub %v", ch)
	}
	positions, err := exg.WatchPositions(nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		recvReq(t, s) // auth + positions subscription
	}
	push(t, s, false, []byte(`{"jsonrpc":"2.0","method":"subscription","params":{"channel":"fills.ALL","data":{"id":"f1","order_id":"o1","market":"ETH-USD-PERP","side":"SELL","liquidity":"MAKER","size":"0.5","price":"1500","fee":"0.01","fee_currency":"USDC","created_at":1700000000000}}}`))
	push(t, s, false, []byte(`{"jsonrpc":"2.0","method":"subscription","params":{"channel":"positions","data":{"market":"ETH-USD-PERP","status":"CLOSED","size":"0","last_updated_at":5}}}`))
	select {
	case f := <-fills:
		if f.ID != "f1" || f.Symbol != "ETH/USD:USDC" || f.Side != banexg.OdSideSell || !f.Maker || f.Amount != 0.5 || f.Order != "o1" {
			t.Fatalf("fill %+v", f)
		}
		if f.PosSide != banexg.PosSideBoth {
			t.Fatalf("one-way fill must report posSide both: %+v", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no fill")
	}
	select {
	case ps := <-positions:
		if len(ps) != 1 || ps[0].Contracts != 0 || ps[0].Symbol != "ETH/USD:USDC" {
			t.Fatalf("positions %+v", ps)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no position")
	}
}
