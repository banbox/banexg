package extended

import (
	"encoding/json"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain/stark"
	"github.com/gorilla/websocket"
)

// Test key of the throwaway account (its public key is the l2Key served by the stub).
const (
	testPriv  = "0x1234567890abcdef1234567890abcdef1234567890abcdef1234567890abc"
	testPub   = "0x72a7e8731f78466cad846c763d4a60a864d4ae6861f6ef9dbb5545e3b331399"
	testVault = "100001"
	testKey   = "api-key-1"
)

type recorded struct {
	Method, Path, Query string
	Header              http.Header
	Body                map[string]interface{}
}

// wsFeed is one websocket stream path of the stub.
type wsFeed struct {
	out    chan string      // frames pushed to the (latest) connection
	opened chan http.Header // handshake headers of every connection
	mu     sync.Mutex
	stop   chan struct{} // ends the writer of the latest connection
	exited chan struct{} // closed once it has stopped taking frames
}

// take makes the caller the only writer of the feed: the previous connection's writer has stopped before it returns,
// so that a frame pushed after a reconnect is never taken by the dead connection.
func (f *wsFeed) take() (stop, exited chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stop != nil {
		close(f.stop)
		<-f.exited
	}
	f.stop, f.exited = make(chan struct{}), make(chan struct{})
	return f.stop, f.exited
}

// stub is an in-process Extended: REST with canned answers and websocket stream paths.
type stub struct {
	t    *testing.T
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []recorded
	rsp  map[string]func(r *recorded) (int, string) // "METHOD /path" -> response
	wss  map[string]*wsFeed
}

var testdata = banexgtest.Fixture

func (s *stub) feed(path string) *wsFeed {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.wss[path]
	if f == nil {
		f = &wsFeed{out: make(chan string, 64), opened: make(chan http.Header, 8)}
		s.wss[path] = f
	}
	return f
}

func (s *stub) static(body string) func(*recorded) (int, string) {
	return func(*recorded) (int, string) { return 200, body }
}

func newStub(t *testing.T, creds map[string]interface{}) (*Extended, *stub) {
	t.Helper()
	s := &stub{t: t, rsp: map[string]func(*recorded) (int, string){}, wss: map[string]*wsFeed{}}
	s.rsp["GET /api/v1/info/markets"] = func(r *recorded) (int, string) {
		body := testdata(t, "markets.json")
		name := strings.TrimPrefix(r.Query, "market=")
		if name == r.Query {
			return 200, body
		}
		var doc struct {
			Status string                   `json:"status"`
			Data   []map[string]interface{} `json:"data"`
		}
		_ = json.Unmarshal([]byte(body), &doc)
		var keep []map[string]interface{}
		for _, m := range doc.Data {
			if m["name"] == name {
				keep = append(keep, m)
			}
		}
		out, _ := json.Marshal(map[string]interface{}{"status": "OK", "data": keep})
		return 200, string(out)
	}
	s.rsp["GET /api/v1/info/starknet"] = s.static(`{"status":"OK","data":{"name":"Perpetuals","version":"v0","chainId":"SN_MAIN","revision":1}}`)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/", s.rest)
	upgrader := websocket.Upgrader{}
	mux.HandleFunc("/stream.extended.exchange/v1/", func(w http.ResponseWriter, r *http.Request) {
		f := s.feed(strings.TrimPrefix(r.URL.Path, "/stream.extended.exchange/v1/"))
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		stop, exited := f.take()
		defer close(exited)
		f.opened <- r.Header.Clone()
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				if _, _, err := c.ReadMessage(); err != nil {
					return
				}
			}
		}()
		for {
			select {
			case m := <-f.out:
				if m == "<drop>" {
					return
				}
				if c.WriteMessage(websocket.TextMessage, []byte(m)) != nil {
					return
				}
			case <-done:
				return
			case <-stop:
				return
			}
		}
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	opts := map[string]interface{}{
		banexg.OptHosts: map[string]interface{}{HostApi: s.srv.URL, HostWs: "ws" + strings.TrimPrefix(s.srv.URL, "http")},
	}
	if creds == nil {
		creds = map[string]interface{}{banexg.OptApiKey: testKey, banexg.OptApiSecret: testPriv, banexg.OptUID: testVault}
	}
	for k, v := range creds {
		opts[k] = v
	}
	exg, xerr := New(opts)
	if xerr != nil {
		t.Fatal(xerr)
	}
	exg.ExgInfo.Name = "Extended-stub-" + t.Name() // markets are cached globally by exchange name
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
	fn := s.rsp[r.Method+" "+r.URL.Path]
	s.mu.Unlock()
	if fn == nil {
		http.Error(w, `{"status":"ERROR","error":{"code":404,"message":"no route"}}`, 404)
		return
	}
	code, body := fn(&rec)
	w.WriteHeader(code)
	_, _ = w.Write([]byte(body))
}

func (s *stub) find(method, path string) *recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.reqs) - 1; i >= 0; i-- {
		if s.reqs[i].Method == method && s.reqs[i].Path == path {
			r := s.reqs[i]
			return &r
		}
	}
	return nil
}

func (s *stub) count(method, path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.reqs {
		if r.Method == method && r.Path == path {
			n++
		}
	}
	return n
}

func mustFind(t *testing.T, s *stub, method, path string) *recorded {
	t.Helper()
	r := s.find(method, path)
	if r == nil {
		t.Fatalf("no %s %s request", method, path)
	}
	return r
}

func TestMarkets(t *testing.T) {
	exg, s := newStub(t, nil)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	m, err := exg.GetMarket("BTC/USD:USD")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "BTC-USD" || !m.Linear || !m.Swap || m.Settle != "USD" || m.Precision.Price != 1 || m.Precision.Amount != 0.00001 ||
		m.Limits.Amount.Min != 0.0001 || m.Limits.Leverage.Max != 50 || !m.Active {
		t.Fatalf("bad market %+v %+v", m, m.Precision)
	}
	if l2, rfq, err := l2Of(m); err != nil || rfq || l2.SyntheticResolution != 1000000 || l2.SyntheticID != "0x4254432d3600000000000000000000" {
		t.Fatalf("l2 %v %+v %v", err, l2, rfq)
	}
	shop, err := exg.GetMarket("SHOP/USD:USD")
	if err != nil {
		t.Fatal(err)
	}
	if _, rfq, _ := l2Of(shop); !rfq {
		t.Fatal("SHOP-USD is an RFQ market")
	}
	if s.count("GET", "/api/v1/info/markets") != 1 {
		t.Fatal("markets must be loaded once")
	}
	if ua := mustFind(t, s, "GET", "/api/v1/info/markets").Header.Get("User-Agent"); ua != userAgent {
		t.Fatalf("User-Agent %q", ua)
	}
}

func TestMarketData(t *testing.T) {
	exg, s := newStub(t, nil)
	s.rsp["GET /api/v1/info/markets/BTC-USD/orderbook"] = s.static(testdata(t, "book.json"))
	s.rsp["GET /api/v1/info/candles/BTC-USD/trades"] = s.static(testdata(t, "candles.json"))
	s.rsp["GET /api/v1/info/BTC-USD/funding"] = s.static(testdata(t, "funding.json"))
	const sym = "BTC/USD:USD"
	tk, err := exg.FetchTicker(sym, nil)
	if err != nil || tk.Symbol != sym || tk.Last <= 0 || tk.Ask < tk.Bid || tk.MarkPrice <= 0 || tk.QuoteVolume <= 0 || tk.BaseVolume <= 0 {
		t.Fatalf("ticker %v %+v", err, tk)
	}
	if tk.PreviousClose != tk.Open || tk.PreviousClose <= 0 || math.Abs(tk.Change-(tk.Last-tk.PreviousClose)) > 1e-6 {
		t.Fatalf("change must be Last-PreviousClose: %+v", tk)
	}
	if q := mustFind(t, s, "GET", "/api/v1/info/markets").Query; q != "market=BTC-USD" {
		t.Fatalf("ticker must query the market, got %q", q)
	}
	all, err := exg.FetchTickers(nil, nil)
	if err != nil || len(all) != 3 { // ENA, BTC, ETH, SHOP minus none: all four markets are active
		if err != nil || len(all) != 4 {
			t.Fatalf("tickers %v %d", err, len(all))
		}
	}
	fr, err := exg.FetchFundingRate(sym, nil)
	if err != nil || fr.Interval != "1h" || fr.NextFundingTimestamp <= 0 || fr.MarkPrice <= 0 {
		t.Fatalf("funding %v %+v", err, fr)
	}
	ob, err := exg.FetchOrderBook(sym, 3, nil)
	bid, _ := ob.Bids.Level(0)
	ask, _ := ob.Asks.Level(0)
	if err != nil || len(ob.Bids.Price) != 3 || len(ob.Asks.Price) != 3 || bid <= 0 || bid >= ask {
		t.Fatalf("book %v %+v", err, ob)
	}
	ks, err := exg.FetchOHLCV(sym, "1m", 0, 3, nil)
	if err != nil || len(ks) != 3 || ks[0].Time >= ks[1].Time || ks[2].Close != 47548 || ks[0].Volume != 5.91348 && ks[0].Volume <= 0 {
		t.Fatalf("klines %v %+v", err, ks)
	}
	if q := mustFind(t, s, "GET", "/api/v1/info/candles/BTC-USD/trades").Query; !strings.Contains(q, "interval=PT1M") || !strings.Contains(q, "limit=3") {
		t.Fatalf("candle query %q", q)
	}
	hist, err := exg.FetchFundingRateHistory(sym, 1760000000000, 3, map[string]interface{}{banexg.ParamUntil: 1760100000000})
	if err != nil || len(hist) != 3 || hist[0].Timestamp >= hist[2].Timestamp || hist[0].FundingRate != 0.000013 {
		t.Fatalf("funding history %v %+v", err, hist)
	}
	if _, err = exg.FetchOHLCV(sym, "7m", 0, 3, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("bad timeframe: %v", err)
	}
}

func TestExactKeyDecode(t *testing.T) {
	// "t" / "P" are not members of the public trade object, but a payload that carries them must not overwrite T / p
	var tr Trade
	raw := `{"i":7,"m":"BTC-USD","S":"BUY","s":"junk","tT":"TRADE","T":1796709217019,"t":"junk","p":"100.5","P":"junk","q":"2","Q":"junk"}`
	if err := json.Unmarshal([]byte(raw), &tr); err != nil {
		t.Fatal(err)
	}
	if tr.Time != 1796709217019 || tr.Side != "BUY" || float64(tr.Price) != 100.5 || float64(tr.Qty) != 2 || tr.ID != "7" {
		t.Fatalf("case folded decode: %+v", tr)
	}
	var lv wsLevel
	if err := json.Unmarshal([]byte(`{"p":"5","P":"x","q":"-1","Q":"y","c":"0"}`), &lv); err != nil || lv.Price != 5 || lv.Qty != -1 || !lv.HasAbs || lv.Abs != 0 {
		t.Fatalf("level %v %+v", err, lv)
	}
	var c Candle
	if err := json.Unmarshal([]byte(`{"o":"1","O":"x","l":"0.5","h":"2","H":"x","c":"1.5","v":"3","V":"x","T":10,"t":"x"}`), &c); err != nil || c.Open != 1 || c.High != 2 || c.Volume != 3 || c.Time != 10 {
		t.Fatalf("candle %v %+v", err, c)
	}
}

func verifyBodySignature(t *testing.T, body map[string]interface{}, l2 *l2Config) {
	t.Helper()
	st := body["settlement"].(map[string]interface{})
	sig := st["signature"].(map[string]interface{})
	dbg := body["debuggingAmounts"].(map[string]interface{})
	num := func(v interface{}) *big.Int { n, _ := new(big.Int).SetString(v.(string), 10); return n }
	vault, _ := new(big.Int).SetString(st["collateralPosition"].(string), 10)
	expiry := int64(body["expiryEpochMillis"].(float64))
	nonce, _ := new(big.Int).SetString(body["nonce"].(string), 10)
	base, col := hexInt(t, l2.SyntheticID), hexInt(t, l2.CollateralID)
	s := &settlement{PositionID: vault.Int64(), BaseAsset: base, BaseAmount: num(dbg["syntheticAmount"]), QuoteAsset: col,
		QuoteAmount: num(dbg["collateralAmount"]), FeeAsset: col, FeeAmount: num(dbg["feeAmount"]), Expiration: (expiry+999)/1000 + settleBuffer, Salt: nonce.Int64()}
	pub := hexInt(t, st["starkKey"].(string))
	h := orderHash(&Domain{Name: "Perpetuals", Version: "v0", ChainID: "SN_MAIN", Revision: 1}, pub, s)
	if !stark.Verify(h, hexInt(t, sig["r"].(string)), hexInt(t, sig["s"].(string)), pub) {
		t.Fatalf("signature of %v does not verify", body["id"])
	}
	if body["id"] != h.String() && body["id"] != "my-id" {
		t.Fatalf("default order id must be the order hash, got %v", body["id"])
	}
	if n := nonce.Int64(); n < 1 || n > maxNonce {
		t.Fatalf("nonce %d out of range", n)
	}
}

func TestCreateLimitOrder(t *testing.T) {
	exg, s := newStub(t, nil)
	s.rsp["POST /api/v1/user/order"] = s.static(`{"status":"OK","data":{"id":1791389621914243072,"externalId":"ext-1"}}`)
	od, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, banexg.OdSideBuy, 0.123456, 47551.4, map[string]interface{}{banexg.ParamReduceOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "1791389621914243072" || od.ClientOrderID == "" || od.Status != banexg.OdStatusOpen || od.Amount != 0.12345 || od.Price != 47551 || !od.ReduceOnly ||
		od.Type != banexg.OdTypeLimit || od.TimeInForce != banexg.TimeInForceGTC {
		t.Fatalf("order %+v", od)
	}
	r := mustFind(t, s, "POST", "/api/v1/user/order")
	if r.Header.Get("X-Api-Key") != testKey || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("User-Agent") != userAgent {
		t.Fatalf("headers %v", r.Header)
	}
	b := r.Body
	if b["type"] != "LIMIT" || b["side"] != "BUY" || b["qty"] != "0.12345" || b["price"] != "47551" || b["timeInForce"] != "GTT" || b["reduceOnly"] != true ||
		b["postOnly"] != false || b["fee"] != defFee || b["selfTradeProtectionLevel"] != "ACCOUNT" || b["market"] != "BTC-USD" {
		t.Fatalf("body %v", b)
	}
	if _, has := b["cancelId"]; has {
		t.Fatal("no cancelId on a new order")
	}
	if exp := int64(b["expiryEpochMillis"].(float64)); exp < time.Now().Add(26*24*time.Hour).UnixMilli() || exp > time.Now().Add(28*24*time.Hour).UnixMilli() {
		t.Fatalf("default expiry %d", exp)
	}
	m, _ := exg.GetMarket("BTC/USD:USD")
	l2, _, _ := l2Of(m)
	verifyBodySignature(t, b, l2)
	if mustFind(t, s, "GET", "/api/v1/info/starknet") == nil || s.count("GET", "/api/v1/user/account/info") != 0 {
		t.Fatal("domain is read once, the vault comes from UID")
	}
	// post only, IOC and a client id
	if _, err = exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, banexg.OdSideSell, 0.5, 48000, map[string]interface{}{banexg.ParamClientOrderId: "my-id", banexg.ParamPostOnly: true}); err != nil {
		t.Fatal(err)
	}
	b = mustFind(t, s, "POST", "/api/v1/user/order").Body
	if b["postOnly"] != true || b["id"] != "my-id" || b["side"] != "SELL" {
		t.Fatalf("post only body %v", b)
	}
	if _, err = exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, banexg.OdSideSell, 0.5, 48000, map[string]interface{}{banexg.ParamTimeInForce: "FOK"}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("FOK must be rejected: %v", err)
	}
	if _, err = exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, banexg.OdSideSell, 0.00001, 48000, nil); err == nil || err.Code != errs.CodePrecisionViolation {
		t.Fatalf("below min size: %v", err)
	}
}

func TestCreateMarketAndConditional(t *testing.T) {
	exg, s := newStub(t, nil)
	s.rsp["POST /api/v1/user/order"] = s.static(`{"status":"OK","data":{"id":5,"externalId":"x"}}`)
	// BTC-USD stats: ask 47546 / bid 47545 (see testdata/markets.json); a buy is bounded by ask * 1.0075 rounded up
	m, _ := exg.LoadMarkets(false, nil)
	st := m["BTC/USD:USD"].Info.Map()["marketStats"].(map[string]interface{})
	ask, bid := st["askPrice"].(string), st["bidPrice"].(string)
	if _, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeMarket, banexg.OdSideBuy, 0.01, 0, nil); err != nil {
		t.Fatal(err)
	}
	b := mustFind(t, s, "POST", "/api/v1/user/order").Body
	want := boundPrice("BUY", decOf(parseF(t, ask)), defSlippage, 1).String()
	if b["type"] != "MARKET" || b["timeInForce"] != "IOC" || b["price"] != want {
		t.Fatalf("market buy body %v want price %s", b, want)
	}
	l2, _, _ := l2Of(m["BTC/USD:USD"])
	verifyBodySignature(t, b, l2)
	if _, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeMarket, banexg.OdSideSell, 0.01, 0, map[string]interface{}{banexg.ParamSlippage: 0.01}); err != nil {
		t.Fatal(err)
	}
	b = mustFind(t, s, "POST", "/api/v1/user/order").Body
	if want = boundPrice("SELL", decOf(parseF(t, bid)), 0.01, 1).String(); b["price"] != want {
		t.Fatalf("market sell price %v want %s", b["price"], want)
	}
	if _, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeMarket, banexg.OdSideSell, 0.01, 40000, nil); err != nil {
		t.Fatal(err)
	}
	if b = mustFind(t, s, "POST", "/api/v1/user/order").Body; b["price"] != "40000" {
		t.Fatalf("explicit worst price: %v", b["price"])
	}
	// stop loss of a long: a market execution reached downwards, reduce only, bounded below the trigger
	if _, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeStopMarket, banexg.OdSideSell, 0.5, 0, map[string]interface{}{banexg.ParamStopLossPrice: 45000.0}); err != nil {
		t.Fatal(err)
	}
	b = mustFind(t, s, "POST", "/api/v1/user/order").Body
	tg, _ := b["trigger"].(map[string]interface{})
	if b["type"] != "CONDITIONAL" || b["reduceOnly"] != true || b["timeInForce"] != "GTT" || tg["direction"] != "DOWN" || tg["triggerPrice"] != "45000" ||
		tg["executionPriceType"] != "MARKET" || tg["triggerPriceType"] != "LAST" || b["price"] != "44662" { // 45000 * 0.9925 = 44662.5 floored
		t.Fatalf("stop loss body %v", b)
	}
	verifyBodySignature(t, b, l2)
	// take profit limit of a short (buy): reached downwards
	if _, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeTakeProfitLimit, banexg.OdSideBuy, 0.5, 44000, map[string]interface{}{banexg.ParamTakeProfitPrice: 44100.0}); err != nil {
		t.Fatal(err)
	}
	b = mustFind(t, s, "POST", "/api/v1/user/order").Body
	tg, _ = b["trigger"].(map[string]interface{})
	if tg["direction"] != "DOWN" || tg["executionPriceType"] != "LIMIT" || b["price"] != "44000" || b["reduceOnly"] != true {
		t.Fatalf("take profit body %v", b)
	}
	if _, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeStopLimit, banexg.OdSideBuy, 0.5, 49000, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("stop without trigger: %v", err)
	}
}

func parseF(t *testing.T, s string) float64 {
	t.Helper()
	d, err := json.Number(s).Float64()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRfqMarketOrder(t *testing.T) {
	exg, s := newStub(t, nil)
	s.rsp["POST /api/v1/user/order/rfq"] = s.static(`{"status":"OK","data":{"id":9,"externalId":"r"}}`)
	if _, err := exg.CreateOrder("SHOP/USD:USD", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100, nil); err != nil {
		t.Fatal(err)
	}
	if s.count("POST", "/api/v1/user/order/rfq") != 1 || s.count("POST", "/api/v1/user/order") != 0 {
		t.Fatal("RFQ markets must use the rfq endpoint")
	}
	if _, err := exg.CreateOrder("SHOP/USD:USD", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100, map[string]interface{}{banexg.ParamPostOnly: true}); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("post only on RFQ: %v", err)
	}
}

func TestCancelAndEdit(t *testing.T) {
	exg, s := newStub(t, nil)
	s.rsp["DELETE /api/v1/user/order/123"] = s.static(`{"status":"OK"}`)
	s.rsp["DELETE /api/v1/user/order"] = s.static(`{"status":"OK"}`)
	od, err := exg.CancelOrder("123", "BTC/USD:USD", nil)
	if err != nil || od.Status != banexg.OdStatusCanceling || od.ID != "123" {
		t.Fatalf("cancel %v %+v", err, od)
	}
	if _, err = exg.CancelOrder("", "BTC/USD:USD", map[string]interface{}{banexg.ParamClientOrderId: "ext/9"}); err != nil {
		t.Fatal(err)
	}
	if q := mustFind(t, s, "DELETE", "/api/v1/user/order").Query; q != "externalId=ext%2F9" {
		t.Fatalf("cancel by external id query %q", q)
	}
	if _, err = exg.CancelOrder("", "BTC/USD:USD", nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("cancel without id: %v", err)
	}
	// edit: the replacement carries cancelId = external id of the old order, other fields keep their value
	s.rsp["GET /api/v1/user/orders/55"] = s.static(`{"status":"OK","data":{"id":55,"externalId":"old-ext","market":"BTC-USD","type":"LIMIT","side":"BUY","status":"NEW",
		"price":"47000","qty":"0.2","filledQty":"0","reduceOnly":true,"postOnly":true,"timeInForce":"GTT","createdTime":1796700000000,"updatedTime":1796700000000}}`)
	s.rsp["POST /api/v1/user/order"] = s.static(`{"status":"OK","data":{"id":56,"externalId":"new-ext"}}`)
	od, err = exg.EditOrder("BTC/USD:USD", "55", "", 0, 47100, nil)
	if err != nil || od.ID != "56" {
		t.Fatalf("edit %v %+v", err, od)
	}
	b := mustFind(t, s, "POST", "/api/v1/user/order").Body
	if b["cancelId"] != "old-ext" || b["price"] != "47100" || b["qty"] != "0.2" || b["postOnly"] != true || b["reduceOnly"] != true || b["side"] != "BUY" {
		t.Fatalf("edit body %v", b)
	}
}

func TestAccountReads(t *testing.T) {
	exg, s := newStub(t, nil)
	s.rsp["GET /api/v1/user/balance"] = s.static(`{"status":"OK","data":{"collateralName":"USDC","balance":"13500","status":"ACTIVE","equity":"13489.9",
		"availableForTrade":"1200","availableForWithdrawal":"100","unrealisedPnl":"-10.1","initialMargin":"160","updatedTime":1701563440000}}`)
	s.rsp["GET /api/v1/user/positions"] = s.static(`{"status":"OK","data":[{"id":1,"accountId":1,"market":"BTC-USD","status":"OPENED","side":"SHORT","leverage":"10",
		"size":"0.1","value":"4000","openPrice":"39000","markPrice":"40000","liquidationPrice":"48200","margin":"400","unrealisedPnl":"-100","createdAt":1701563440000,"updatedAt":1701563440001}]}`)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := bal.Assets["USDC"]
	if a == nil || a.Total != 13489.9 || a.Free != 1200 || a.Used != 12289.9 || a.UPol != -10.1 {
		t.Fatalf("balance %+v", bal.Assets)
	}
	pos, err := exg.FetchPositions([]string{"BTC/USD:USD"}, nil)
	if err != nil || len(pos) != 1 {
		t.Fatalf("positions %v %v", err, pos)
	}
	p := pos[0]
	if p.Symbol != "BTC/USD:USD" || p.Side != banexg.PosSideShort || p.Contracts != 0.1 || p.Notional != 4000 || p.Leverage != 10 || p.EntryPrice != 39000 ||
		p.LiquidationPrice != 48200 || p.UnrealizedPnl != -100 || p.InitialMargin != 400 || p.MarginMode != banexg.MarginCross {
		t.Fatalf("position %+v", p)
	}
	if q := mustFind(t, s, "GET", "/api/v1/user/positions").Query; q != "market=BTC-USD" {
		t.Fatalf("positions query %q", q)
	}
	// 404 means an empty balance
	s.rsp["GET /api/v1/user/balance"] = func(*recorded) (int, string) {
		return 404, `{"status":"ERROR","error":{"code":404,"message":"balance not found"}}`
	}
	if bal, err = exg.FetchBalance(nil); err != nil || bal.Assets["USDC"] == nil || bal.Assets["USDC"].Total != 0 {
		t.Fatalf("empty balance %v %+v", err, bal)
	}
}

func TestAccountResolution(t *testing.T) {
	// without UID the vault comes from the account info, whose l2Key must match the Secret
	exg, s := newStub(t, map[string]interface{}{banexg.OptApiKey: testKey, banexg.OptApiSecret: testPriv})
	s.rsp["GET /api/v1/user/account/info"] = s.static(`{"status":"OK","data":{"status":"ACTIVE","l2Key":"` + testPub + `","l2Vault":100001,"accountId":7}}`)
	s.rsp["POST /api/v1/user/order"] = s.static(`{"status":"OK","data":{"id":1,"externalId":"e"}}`)
	if _, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, banexg.OdSideBuy, 0.1, 47000, nil); err != nil {
		t.Fatal(err)
	}
	st := mustFind(t, s, "POST", "/api/v1/user/order").Body["settlement"].(map[string]interface{})
	if st["collateralPosition"] != testVault || st["starkKey"] != testPub {
		t.Fatalf("settlement %v", st)
	}
	if mustFind(t, s, "GET", "/api/v1/user/account/info").Header.Get("X-Api-Key") != testKey {
		t.Fatal("account info needs the api key")
	}
	exg2, s2 := newStub(t, map[string]interface{}{banexg.OptApiKey: testKey, banexg.OptApiSecret: "0x1234"})
	s2.rsp["GET /api/v1/user/account/info"] = s.static(`{"status":"OK","data":{"l2Key":"` + testPub + `","l2Vault":100001}}`)
	if _, err := exg2.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, banexg.OdSideBuy, 0.1, 47000, nil); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("key mismatch must fail: %v", err)
	}
	exg3, _ := newStub(t, map[string]interface{}{banexg.OptApiSecret: testPriv, banexg.OptUID: testVault})
	if _, err := exg3.FetchBalance(nil); err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("missing api key: %v", err)
	}
}

func TestOrderQueries(t *testing.T) {
	exg, s := newStub(t, nil)
	open := `{"status":"OK","data":[{"id":1775511783722512384,"accountId":3017,"externalId":"e1","market":"BTC-USD","type":"LIMIT","side":"BUY","status":"PARTIALLY_FILLED",
		"price":"47000","averagePrice":"46999.5","qty":"0.2","filledQty":"0.1","payedFee":"0.012","reduceOnly":false,"postOnly":true,"createdTime":1796700000000,"updatedTime":1796700001000,
		"timeInForce":"GTT","expireTime":1799000000000},
		{"id":2,"externalId":"e2","market":"BTC-USD","type":"CONDITIONAL","side":"SELL","status":"UNTRIGGERED","price":"44000","qty":"1","reduceOnly":true,"createdTime":1796700002000,
		"trigger":{"triggerPrice":"45000","triggerPriceType":"LAST","direction":"DOWN","executionPriceType":"MARKET"},"timeInForce":"GTT"}]}`
	s.rsp["GET /api/v1/user/orders"] = s.static(open)
	orders, err := exg.FetchOpenOrders("BTC/USD:USD", 0, 0, nil)
	if err != nil || len(orders) != 2 {
		t.Fatalf("open %v %d", err, len(orders))
	}
	o := orders[0]
	if o.ID != "1775511783722512384" || o.ClientOrderID != "e1" || o.Status != banexg.OdStatusPartFilled || o.Filled != 0.1 || o.Remaining != 0.1 || o.Average != 46999.5 ||
		!o.PostOnly || o.Type != banexg.OdTypeLimit || o.TimeInForce != banexg.TimeInForcePO || o.Fee == nil || o.Fee.Cost != 0.012 {
		t.Fatalf("order %+v", o)
	}
	if c := orders[1]; c.Status != banexg.OdStatusOpen || c.Type != banexg.OdTypeStopMarket || c.TriggerPrice != 45000 || !c.ReduceOnly {
		t.Fatalf("conditional %+v", c)
	}
	statuses := map[string]string{"NEW": banexg.OdStatusOpen, "UNTRIGGERED": banexg.OdStatusOpen, "PARTIALLY_FILLED": banexg.OdStatusPartFilled, "FILLED": banexg.OdStatusFilled,
		"CANCELLED": banexg.OdStatusCanceled, "EXPIRED": banexg.OdStatusExpired, "REJECTED": banexg.OdStatusRejected}
	for raw, want := range statuses {
		if got := exg.parseOrder(&Order{Status: raw, Market: "BTC-USD"}, nil).Status; got != want {
			t.Errorf("status %s -> %s, want %s", raw, got, want)
		}
	}
	// FetchOrder by external id answers a list, by id an object
	s.rsp["GET /api/v1/user/orders/external/e1"] = s.static(open)
	if od, err := exg.FetchOrder("", "", map[string]interface{}{banexg.ParamClientOrderId: "e1"}); err != nil || od.ClientOrderID != "e1" {
		t.Fatalf("by external id %v %+v", err, od)
	}
	s.rsp["GET /api/v1/user/orders/2"] = s.static(`{"status":"OK","data":{"id":2,"externalId":"e2","market":"BTC-USD","type":"MARKET","side":"SELL","status":"FILLED","qty":"1","filledQty":"1","averagePrice":"45000","timeInForce":"IOC"}}`)
	if od, err := exg.FetchOrder("", "2", nil); err != nil || od.Status != banexg.OdStatusFilled || od.Type != banexg.OdTypeMarket || od.Remaining != 0 || od.TimeInForce != banexg.TimeInForceIOC {
		t.Fatalf("by id %v %+v", err, od)
	}
	// history: newest first with cursor paging; since stops the walk
	page := func(ids ...string) string {
		rows := make([]string, len(ids))
		for i, id := range ids {
			rows[i] = `{"id":` + id + `,"market":"BTC-USD","type":"LIMIT","side":"BUY","status":"FILLED","qty":"1","filledQty":"1","createdTime":` + id + `}`
		}
		return `{"status":"OK","data":[` + strings.Join(rows, ",") + `],"pagination":{"cursor":` + ids[len(ids)-1] + `,"count":` + string(rune('0'+len(ids))) + `}}`
	}
	s.rsp["GET /api/v1/user/orders/history"] = func(r *recorded) (int, string) {
		if strings.Contains(r.Query, "cursor=2000") {
			return 200, page("1500", "1000")
		}
		return 200, page("3000", "2000")
	}
	hist, err := exg.FetchOrders("BTC/USD:USD", 0, 4, nil)
	if err != nil || len(hist) != 4 || hist[0].Timestamp != 1000 || hist[3].Timestamp != 3000 {
		t.Fatalf("history %v %+v", err, hist)
	}
	if q := mustFind(t, s, "GET", "/api/v1/user/orders/history").Query; !strings.Contains(q, "cursor=2000") || !strings.Contains(q, "market=BTC-USD") {
		t.Fatalf("history query %q", q)
	}
	hist, err = exg.FetchOrders("BTC/USD:USD", 1600, 10, nil)
	if err != nil || len(hist) != 2 || hist[0].Timestamp != 2000 {
		t.Fatalf("history since %v %+v", err, hist)
	}
}

func TestMyTrades(t *testing.T) {
	exg, s := newStub(t, nil)
	page := `{"status":"OK","data":[
		{"id":1784963886257016833,"accountId":3017,"market":"BTC-USD","orderId":9223372036854775808,"externalId":"ext-1","side":"SELL","price":"58853.4","qty":"0.09","value":"5296.8","fee":"1.32","tradeType":"TRADE","createdTime":1701563441000,"isTaker":true},
		{"id":1784963886257016832,"market":"BTC-USD","orderId":3,"side":"BUY","price":"58000","qty":"0.1","value":"5800","fee":"0","tradeType":"TRADE","createdTime":1701563440000,"isTaker":false}],
		"pagination":{"cursor":1784963886257016832,"count":2}}`
	s.rsp["GET /api/v1/user/trades"] = func(r *recorded) (int, string) {
		if strings.Contains(r.Query, "cursor=") {
			return 200, `{"status":"OK","data":[]}`
		}
		return 200, page
	}
	trs, err := exg.FetchMyTrades("BTC/USD:USD", 0, 0, nil)
	if err != nil || len(trs) != 2 {
		t.Fatalf("my trades %v %d", err, len(trs))
	}
	a, b := trs[0], trs[1]
	if a.Timestamp > b.Timestamp || a.Maker != true || a.Fee.IsMaker != true || b.Side != banexg.OdSideSell || b.Fee.Cost != 1.32 || b.Cost != 0.09*58853.4 ||
		b.Order != "9223372036854775808" || b.ClientID != "ext-1" || b.ID != "1784963886257016833" || a.Symbol != "BTC/USD:USD" {
		t.Fatalf("trades %+v %+v", a, b)
	}
	if a.PosSide != banexg.PosSideBoth {
		t.Fatalf("one-way fill must report posSide both: %+v", a)
	}
}

func TestErrors(t *testing.T) {
	exg, s := newStub(t, nil)
	post := func(code int, body string) *errs.Error {
		s.rsp["POST /api/v1/user/order"] = func(*recorded) (int, string) { return code, body }
		_, err := exg.CreateOrder("BTC/USD:USD", banexg.OdTypeLimit, banexg.OdSideBuy, 0.1, 47000, nil)
		return err
	}
	cases := []struct {
		status int
		body   string
		code   int
	}{
		{400, `{"status":"ERROR","error":{"code":1140,"message":"New order cost exceeds available balance","debugInfo":"x"}}`, errs.CodeInsufficientFunds},
		{400, `{"status":"ERROR","error":{"code":1101,"message":"Invalid Starknet signature"}}`, errs.CodeSignFail},
		{400, `{"status":"ERROR","error":{"code":1134,"message":"Duplicate Order"}}`, errs.CodeDuplicateRequest},
		{400, `{"status":"ERROR","error":{"code":1121,"message":"size increment"}}`, errs.CodePrecisionViolation},
		{401, `{"status":"ERROR","error":{"code":401,"message":"bad key"}}`, errs.CodeUnauthorized},
		{200, `{"status":"ERROR","error":{"code":1001,"message":"Market not found"}}`, errs.CodeSymbolInvalid},
		{500, `oops`, errs.CodeExecutionUnknown},
	}
	for _, c := range cases {
		if err := post(c.status, c.body); err == nil || err.Code != c.code {
			t.Errorf("status %d body %s: got %v, want code %d", c.status, c.body, err, c.code)
		}
	}
	if s.count("POST", "/api/v1/user/order") != len(cases) {
		t.Fatalf("trading requests must not be retried: %d", s.count("POST", "/api/v1/user/order"))
	}
}

func recv[T any](t *testing.T, ch chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timeout waiting for %s", what)
		panic("unreachable")
	}
}

func TestWatchOrderBook(t *testing.T) {
	exg, s := newStub(t, nil)
	f := s.feed("orderbooks/BTC-USD")
	books, err := exg.WatchOrderBooks([]string{"BTC/USD:USD"}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	hdr := recv(t, f.opened, "connect")
	if hdr.Get("User-Agent") != userAgent || hdr.Get("X-Api-Key") != "" {
		t.Fatalf("public handshake headers %v", hdr)
	}
	f.out <- `{"type":"SNAPSHOT","data":{"t":"SNAPSHOT","m":"BTC-USD","b":[{"q":"1","p":"100"},{"q":"2","p":"99"}],"a":[{"q":"3","p":"101"},{"q":"4","p":"102"}]},"ts":1000,"seq":1}`
	ob := recv(t, books, "snapshot")
	if p, q := ob.Bids.Level(0); p != 100 || q != 1 {
		t.Fatalf("snapshot bid %v %v", p, q)
	}
	// delta rows: q is the change, c the absolute size (0 removes the level)
	f.out <- `{"type":"DELTA","data":{"t":"DELTA","m":"BTC-USD","b":[{"q":"0.5","p":"100","c":"1.5"},{"q":"1","p":"98","c":"1"}],"a":[{"q":"-3","p":"101","c":"0"}],"d":"f"},"ts":1001,"seq":2}`
	ob2 := recv(t, books, "delta")
	if ob2 != ob {
		t.Fatal("the pushed book must be the same object")
	}
	if p, q := ob.Bids.Level(0); p != 100 || q != 1.5 {
		t.Fatalf("delta bid %v %v", p, q)
	}
	if p, q := ob.Bids.Level(2); p != 98 || q != 1 {
		t.Fatalf("new bid level %v %v", p, q)
	}
	if p, q := ob.Asks.Level(0); p != 102 || q != 4 {
		t.Fatalf("removed ask level: %v %v", p, q)
	}
	// a gap in the sequence restarts the stream: a new connection receives a new snapshot
	f.out <- `{"type":"DELTA","data":{"t":"DELTA","m":"BTC-USD","b":[{"q":"9","p":"100","c":"9"}],"a":[]},"ts":1002,"seq":9}`
	recv(t, f.opened, "reconnect after a gap")
	f.out <- `{"type":"SNAPSHOT","data":{"t":"SNAPSHOT","m":"BTC-USD","b":[{"q":"7","p":"90"}],"a":[{"q":"8","p":"91"}]},"ts":2000,"seq":1}`
	ob3 := recv(t, books, "snapshot after reconnect")
	if p, q := ob3.Bids.Level(0); p != 90 || q != 7 {
		t.Fatalf("resnapshot bid %v %v", p, q)
	}
	if p, _ := ob3.Bids.Level(1); p != 0 {
		t.Fatal("a snapshot replaces all levels")
	}
	if err = exg.UnWatchOrderBooks([]string{"BTC/USD:USD"}, nil); err != nil {
		t.Fatal(err)
	}
	// limit 1 uses the best bid/ask stream
	f1 := s.feed("orderbooks/ETH-USD")
	if _, err = exg.WatchOrderBooks([]string{"ETH/USD:USD"}, 1, nil); err != nil {
		t.Fatal(err)
	}
	recv(t, f1.opened, "depth stream connect")
}

func TestWatchTradesAndMarkPrice(t *testing.T) {
	exg, s := newStub(t, nil)
	f, fm := s.feed("publicTrades/BTC-USD"), s.feed("prices/mark/BTC-USD")
	trades, err := exg.WatchTrades([]string{"BTC/USD:USD"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{"BTC/USD:USD"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	recv(t, f.opened, "trades connect")
	recv(t, fm.opened, "mark connect")
	// the first message is the backfill: it only seeds the last trade id
	f.out <- `{"ts":1,"data":[{"i":100,"m":"BTC-USD","S":"SELL","tT":"TRADE","T":1796700000000,"p":"50","q":"1"},{"i":101,"m":"BTC-USD","S":"BUY","tT":"TRADE","T":1796700000001,"p":"51","q":"2"}],"seq":1}`
	f.out <- `{"ts":2,"data":[{"i":102,"m":"BTC-USD","S":"BUY","tT":"TRADE","T":1796700005000,"p":"52","q":"0.5"}],"seq":2}`
	tr := recv(t, trades, "trade")
	if tr.ID != "102" || tr.Side != banexg.OdSideBuy || tr.Price != 52 || tr.Amount != 0.5 || tr.Timestamp != 1796700005000 || tr.Symbol != "BTC/USD:USD" || tr.Cost != 26 {
		t.Fatalf("trade %+v", tr)
	}
	fm.out <- `{"type":"MP","data":{"m":"BTC-USD","p":"47496.2953","ts":0},"ts":1796710061600,"seq":1}`
	if mp := recv(t, marks, "mark price"); mp["BTC/USD:USD"] != 47496.2953 {
		t.Fatalf("mark %v", mp)
	}
	// after a dropped connection the trades missed meanwhile are pushed, the repeated ones are not
	f.out <- "<drop>"
	recv(t, f.opened, "reconnect")
	f.out <- `{"ts":3,"data":[{"i":102,"m":"BTC-USD","S":"BUY","tT":"TRADE","T":1796700005000,"p":"52","q":"0.5"},{"i":103,"m":"BTC-USD","S":"SELL","tT":"TRADE","T":1796700006000,"p":"53","q":"1"}],"seq":3}`
	if tr = recv(t, trades, "trade after reconnect"); tr.ID != "103" {
		t.Fatalf("trade after reconnect %+v", tr)
	}
}

func TestWatchAccount(t *testing.T) {
	exg, s := newStub(t, nil)
	f := s.feed("account")
	trades, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	bals, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	poss, err := exg.WatchPositions(nil)
	if err != nil {
		t.Fatal(err)
	}
	hdr := recv(t, f.opened, "connect")
	if hdr.Get("X-Api-Key") != testKey || hdr.Get("User-Agent") != userAgent {
		t.Fatalf("account handshake headers %v", hdr)
	}
	select {
	case <-f.opened:
		t.Fatal("the three watchers must share one connection")
	case <-time.After(300 * time.Millisecond):
	}
	f.out <- `{"type":"ORDER","data":{"orders":[{"id":1,"externalId":"x","market":"BTC-USD","status":"NEW"}]},"ts":1,"seq":1}`
	f.out <- `{"type":"BALANCE","data":{"balance":{"collateralName":"USDC","balance":"100","equity":"20","availableForTrade":"3","initialMargin":"0.14","unrealisedPnl":"1","updatedTime":1699976104901}},"ts":2,"seq":2}`
	f.out <- `{"type":"TRADE","data":{"trades":[{"id":1784963886257016832,"accountId":3017,"market":"BTC-USD","orderId":9,"externalOrderId":"ext-1","side":"BUY","price":"58853.4","qty":"0.09","value":"5296.8","fee":"1.3","tradeType":"TRADE","createdTime":1701563440000,"isTaker":true}]},"ts":3,"seq":3}`
	f.out <- `{"type":"POSITION","data":{"positions":[{"id":5,"market":"BTC-USD","side":"LONG","leverage":"5.0","size":"0.3","value":"12751.8","openPrice":"42508","markPrice":"42506","liquidationPrice":"1","margin":"637","unrealisedPnl":"100","updatedAt":1715886365748},
		{"id":6,"market":"ETH-USD","side":"LONG","size":"0","updatedAt":1715886365749}]},"ts":4,"seq":4}`
	bal := recv(t, bals, "balance")
	if a := bal.Assets["USDC"]; a == nil || a.Total != 20 || a.Free != 3 || a.Used != 17 || a.UPol != 1 {
		t.Fatalf("balance %+v", bal.Assets)
	}
	tr := recv(t, trades, "trade")
	if tr.ID != "1784963886257016832" || tr.Symbol != "BTC/USD:USD" || tr.Side != banexg.OdSideBuy || tr.Price != 58853.4 || tr.Amount != 0.09 || tr.ClientID != "ext-1" || tr.Maker || tr.Fee.Cost != 1.3 {
		t.Fatalf("my trade %+v", tr)
	}
	ps := recv(t, poss, "positions")
	if len(ps) != 2 || ps[0].Contracts != 0.3 || ps[0].Side != banexg.PosSideLong || ps[0].Leverage != 5 || ps[1].Contracts != 0 || ps[1].Symbol != "ETH/USD:USD" {
		t.Fatalf("positions %+v", ps)
	}
}
