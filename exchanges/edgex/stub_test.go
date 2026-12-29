package edgex

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/gorilla/websocket"
)

const sym = "BTC/USDC:USDC"

type recorded struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Raw    string
	Body   map[string]interface{}
}

// stub is an in-process edgeX: REST with canned responses and one websocket endpoint per path.
type stub struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	reqs   []recorded
	rsp    map[string]string // path -> response body
	wsReq  chan map[string]interface{}
	wsPush map[string]chan []byte // "public"/"private" -> frames for the current connection
	wsHead chan http.Header
	wsURL  chan string
	pongs  chan string
}

func ok(data string) string { return `{"code":"SUCCESS","data":` + data + `}` }

func newStub(t *testing.T) (*Edgex, *stub) {
	t.Helper()
	meta, err := os.ReadFile("testdata/metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	s := &stub{t: t, rsp: map[string]string{"/api/v2/public/meta/getMetaData": string(meta)},
		wsReq: make(chan map[string]interface{}, 64), wsHead: make(chan http.Header, 4), wsURL: make(chan string, 4), pongs: make(chan string, 8),
		wsPush: map[string]chan []byte{"public": make(chan []byte, 32), "private": make(chan []byte, 32)}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/", s.rest)
	mux.HandleFunc("/api/v1/public/ws", s.ws("public"))
	mux.HandleFunc("/api/v1/private/ws", s.ws("private"))
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	opts := map[string]interface{}{
		banexg.OptApiKey: "test-key", banexg.OptApiSecret: "test-secret", banexg.OptPassword: "test-pass", banexg.OptUID: "543429922991899150",
		OptSignerKey:    "d61cf02e44a1134dda4e754fbd3ef26a4e7c3a925dd2f20153c4188b7320c4e2",
		banexg.OptHosts: map[string]interface{}{HostRest: s.srv.URL, HostWs: "ws" + strings.TrimPrefix(s.srv.URL, "http")},
	}
	exg, xerr := New(opts)
	if xerr != nil {
		t.Fatal(xerr)
	}
	exg.ExgInfo.Name = "Edgex-stub-" + t.Name() // markets are cached globally by exchange name
	exg.RateLimit = 1
	metaByHost.Delete(exg.GetHost(HostRest))
	t.Cleanup(func() { _ = exg.Close() })
	return exg, s
}

func (s *stub) rest(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]interface{}
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	s.reqs = append(s.reqs, recorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), string(raw), body})
	out, found := s.rsp[r.URL.Path]
	s.mu.Unlock()
	if !found {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"code":"RESOURCE_NOT_FOUND","msg":"nope"}`)
		return
	}
	_, _ = io.WriteString(w, out)
}

func (s *stub) set(path, body string) {
	s.mu.Lock()
	s.rsp[path] = body
	s.mu.Unlock()
}

func (s *stub) reqsOf(path string) []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res []recorded
	for _, r := range s.reqs {
		if r.Path == path {
			res = append(res, r)
		}
	}
	return res
}

func (s *stub) ws(kind string) http.HandlerFunc {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	return func(w http.ResponseWriter, r *http.Request) {
		s.wsHead <- r.Header.Clone()
		s.wsURL <- r.URL.RawQuery
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, []byte(`{"type":"connected","sid":"x"}`))
		_ = c.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","time":"1773833240000"}`))
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				_, data, err := c.ReadMessage()
				if err != nil {
					return
				}
				var m map[string]interface{}
				_ = json.Unmarshal(data, &m)
				if m["type"] == "pong" {
					s.pongs <- m["time"].(string)
					continue
				}
				s.wsReq <- m
			}
		}()
		for {
			select {
			case <-done:
				return
			case b := <-s.wsPush[kind]:
				_ = c.WriteMessage(websocket.TextMessage, b)
			}
		}
	}
}

func recv[T any](t *testing.T, ch chan T) T {
	t.Helper()
	return banexgtest.Recv(t, ch)
}

func TestMarkets(t *testing.T) {
	exg, _ := newStub(t)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	m, err := exg.GetMarket(sym)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "30000001" || !m.Linear || !m.Active || m.Precision.Price != 0.1 || m.Precision.Amount != 0.001 || m.Limits.Amount.Min != 0.001 || m.Taker != 0.00045 || m.Maker != 0.0004 {
		t.Fatalf("market %+v", m)
	}
	if spy, err := exg.GetMarket("SPY/USDC:USDC"); err != nil || spy.Asset != banexg.AssetStock {
		t.Fatalf("stock market %+v %v", spy, err)
	}
	if eur, err := exg.GetMarket("EUR/USDC:USDC"); err != nil || eur.Asset != banexg.AssetForex {
		t.Fatalf("fx market %+v %v", eur, err)
	}
}

func TestPublicRest(t *testing.T) {
	exg, s := newStub(t)
	s.set("/api/v2/public/quote/getTicker", ok(`[{"contractId":"30000001","lastPrice":"47000.5","open":"46000","high":"48000","low":"45000","size":"10","value":"470000","priceChange":"1000.5","priceChangePercent":"0.02","markPrice":"47001","indexPrice":"47002","oraclePrice":"47003","openInterest":"5","endTime":"1796709900000"}]`))
	tk, err := exg.FetchTicker(sym, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Last != 47000.5 || tk.Percentage != 2 || tk.BaseVolume != 10 || tk.Vwap != 47000 || tk.MarkPrice != 47001 || tk.TimeStamp != 1796709900000 {
		t.Fatalf("ticker %+v", tk)
	}
	if tk.PreviousClose != tk.Open || tk.PreviousClose <= 0 || math.Abs(tk.Change-(tk.Last-tk.PreviousClose)) > 1e-6 {
		t.Fatalf("change must be Last-PreviousClose: %+v", tk)
	}
	if rq := s.reqsOf("/api/v2/public/quote/getTicker"); rq[0].Query != "contractId=30000001" || rq[0].Header.Get("X-Edgex-Signature") != "" {
		t.Fatalf("ticker request %+v", rq[0])
	}
	s.set("/api/v2/public/quote/getDepth", ok(`[{"contractId":"30000001","level":15,"depthType":"SNAPSHOT","startVersion":"1","endVersion":"7","asks":[{"price":"101","size":"2"},{"price":"102","size":"3"}],"bids":[{"price":"100","size":"1"}]}]`))
	ob, err := exg.FetchOrderBook(sym, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ob.Asks.Price) != 1 || ob.Asks.Price[0] != 101 || ob.Bids.Size[0] != 1 || ob.Nonce != 7 || ob.TimeStamp <= 0 || !ob.LocalStamp {
		t.Fatalf("book %+v %+v", ob, ob.Asks)
	}
	// no time in the envelope: the receive time, marked as local
	if !ob.LocalStamp || ob.TimeStamp <= 0 {
		t.Fatalf("stamp %d local %v", ob.TimeStamp, ob.LocalStamp)
	}
	// the envelope recorded from the venue (getDepth of BTCUSDC, 2026-12-23)
	s.set("/api/v2/public/quote/getDepth", `{"code":"SUCCESS","data":[{"asks":[{"price":"47083.2","size":"1.786"}],"bids":[{"price":"47082.5","size":"1.435"}],"contractId":"30000001","contractName":"BTCUSDC","depthType":"SNAPSHOT","endVersion":"3809622361","level":15,"startVersion":"3809622360"}],"errorParam":null,"msg":null,"requestTime":"1798057234997","responseTime":"1798057234998","traceId":""}`)
	if stamped, err := exg.FetchOrderBook(sym, 15, nil); err != nil || stamped.TimeStamp != 1798057234998 || stamped.LocalStamp {
		t.Fatalf("venue stamp: %+v %v", stamped, err)
	}
	if rq := s.reqsOf("/api/v2/public/quote/getDepth"); !strings.Contains(rq[0].Query, "level=15") {
		t.Fatalf("depth query %s", rq[0].Query)
	}
	s.set("/api/v2/public/quote/getKline", ok(`{"dataList":[{"contractId":"30000001","klineTime":"1796709960000","open":"2","high":"3","low":"1","close":"2.5","size":"5","value":"10","trades":"4"},{"contractId":"30000001","klineTime":"1796709900000","open":"1","high":"2","low":"1","close":"2","size":"6","value":"11","trades":"5"}],"nextPageOffsetData":""}`))
	ks, err := exg.FetchOHLCV(sym, "1m", 1796709900000, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ks) != 2 || ks[0].Time != 1796709900000 || ks[1].Close != 2.5 || ks[0].TradeNum != 5 {
		t.Fatalf("klines %+v", ks)
	}
	q := s.reqsOf("/api/v2/public/quote/getKline")[0].Query
	for _, want := range []string{"klineType=MINUTE_1", "priceType=LAST_PRICE", "filterBeginKlineTimeInclusive=1796709900000", "filterEndKlineTimeExclusive=1796710020000"} {
		if !strings.Contains(q, want) {
			t.Fatalf("kline query %s lacks %s", q, want)
		}
	}
	s.set("/api/v2/public/funding/getLatestFundingRate", ok(`[{"contractId":"30000001","fundingTime":"1796702400000","fundingRate":"0.00005","markPrice":"47001","indexPrice":"47002","fundingRateIntervalMin":"240"}]`))
	fr, err := exg.FetchFundingRate(sym, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fr.FundingRate != 0.00005 || fr.Interval != "4h" || fr.NextFundingTimestamp != 1796702400000+240*60000 {
		t.Fatalf("funding %+v", fr)
	}
	s.set("/api/v2/public/funding/getFundingRatePage", ok(`{"dataList":[{"contractId":"30000001","fundingTime":"1796702400000","fundingRate":"0.00006"},{"contractId":"30000001","fundingTime":"1796688000000","fundingRate":"0.00005"}],"nextPageOffsetData":""}`))
	fh, err := exg.FetchFundingRateHistory(sym, 1796000000000, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(fh) != 2 || fh[0].Timestamp != 1796688000000 || fh[1].FundingRate != 0.00006 {
		t.Fatalf("funding history %+v", fh)
	}
}

func TestPrivateRest(t *testing.T) {
	exg, s := newStub(t)
	s.set("/api/v2/private/account/getAccountAsset", ok(`{"collateralList":[{"coinId":"1000","amount":"100"}],
		"positionList":[{"contractId":"30000001","openSize":"-0.5","openValue":"-23500","updatedTime":"1796709900000"},{"contractId":"30000002","openSize":"0","openValue":"0"}],
		"positionAssetList":[{"contractId":"30000001","positionValue":"-23400","maxLeverage":"50","initialMarginRequirement":"468","avgEntryPrice":"47000","liquidatePrice":"60000","unrealizePnl":"100"}],
		"collateralAssetModelList":[{"coinId":"1000","totalEquity":"200","availableAmount":"150"}]}`))
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := bal.Assets["USDC"]; a == nil || a.Total != 200 || a.Free != 150 || a.Used != 50 || a.UPol != 100 {
		t.Fatalf("balance %+v", bal.Assets["USDC"])
	}
	rq := s.reqsOf("/api/v2/private/account/getAccountAsset")[0]
	ts := rq.Header.Get("X-Edgex-Timestamp")
	if rq.Query != "accountId=543429922991899150" || rq.Header.Get("X-Edgex-Signature") != hmacSig("test-secret", ts, "GET", "/api/v2/private/account/getAccountAsset", "accountId=543429922991899150") ||
		rq.Header.Get("X-Edgex-Api-Key") != "test-key" || rq.Header.Get("X-Edgex-Passphrase") != "test-pass" {
		t.Fatalf("private get request %+v", rq)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pos) != 1 || pos[0].Side != banexg.PosSideShort || pos[0].Contracts != 0.5 || pos[0].Symbol != sym || pos[0].EntryPrice != 47000 || pos[0].Notional != 23400 || pos[0].Leverage != 50 || pos[0].LiquidationPrice != 60000 {
		t.Fatalf("positions %+v", pos)
	}

	// limit order: the body carries the L2 signature and is signed with the flattened body
	s.set("/api/v2/private/order/createOrder", ok(`{"orderId":"777"}`))
	od, err := exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, 0.0123, 47000.54, map[string]interface{}{
		banexg.ParamClientOrderId: "demo-order-001", banexg.ParamGoodTillDate: int64(1893456000000)})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "777" || od.Amount != 0.012 || od.Price != 47000.5 || od.Status != banexg.OdStatusOpen {
		t.Fatalf("order %+v", od)
	}
	co := s.reqsOf("/api/v2/private/order/createOrder")[0]
	b := co.Body
	if b["price"] != "47000.5" || b["size"] != "0.012" || b["side"] != "BUY" || b["type"] != "LIMIT" || b["timeInForce"] != "GOOD_TIL_CANCEL" ||
		b["l2Value"] != "564.006" || b["l2LimitFee"] != "1" || b["l2Nonce"] != "1496226471" || b["reduceOnly"] != false {
		t.Fatalf("create body %v", b)
	}
	if !strings.HasPrefix(b["l2Signature"].(string), "0x274fb86d") { // the SDK vector of demo-order-001
		t.Fatalf("l2Signature %v", b["l2Signature"])
	}
	if co.Header.Get("X-Edgex-Signature") != hmacSig("test-secret", co.Header.Get("X-Edgex-Timestamp"), "POST", "/api/v2/private/order/createOrder", flatValue(b)) {
		t.Fatal("create order hmac mismatch")
	}

	// market order: IOC, price 0, worst price bound from the oracle price
	s.set("/api/v2/public/quote/getTicker", ok(`[{"contractId":"30000001","lastPrice":"47000","oraclePrice":"47574.55"}]`))
	if _, err = exg.CreateOrder(sym, banexg.OdTypeMarket, banexg.OdSideBuy, 0.002, 0, map[string]interface{}{banexg.ParamClientOrderId: "demo-order-002", banexg.ParamGoodTillDate: int64(1893456000000)}); err != nil {
		t.Fatal(err)
	}
	mb := s.reqsOf("/api/v2/private/order/createOrder")[1].Body
	if mb["price"] != "0" || mb["type"] != "MARKET" || mb["timeInForce"] != "IMMEDIATE_OR_CANCEL" || mb["l2Value"] != "951.491" || !strings.HasPrefix(mb["l2Signature"].(string), "0x180b9048") {
		t.Fatalf("market body %v", mb)
	}

	// trigger orders and bad tif are refused before any request
	if _, err = exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, 0.01, 47000, map[string]interface{}{banexg.ParamTriggerPrice: 46000.0}); err == nil {
		t.Fatal("trigger order must be refused")
	}
	if n := len(s.reqsOf("/api/v2/private/order/createOrder")); n != 2 {
		t.Fatalf("refused orders were sent: %d", n)
	}

	s.set("/api/v2/private/order/cancelOrderById", ok(`{"cancelResultMap":{}}`))
	if _, err = exg.CancelOrder("777", sym, nil); err != nil {
		t.Fatal(err)
	}
	if cb := s.reqsOf("/api/v2/private/order/cancelOrderById")[0].Body; cb["accountId"] != "543429922991899150" || len(cb["orderIdList"].([]interface{})) != 1 {
		t.Fatalf("cancel body %v", cb)
	}

	s.set("/api/v2/private/order/getOrderById", ok(`[{"id":"777","contractId":"30000001","side":"BUY","price":"47000.5","size":"0.012","clientOrderId":"c1","type":"LIMIT","timeInForce":"GOOD_TIL_CANCEL","status":"CANCELED","cumFillSize":"0.004","cumFillValue":"188","cumFillFee":"0.08","createdTime":"1796709900000","updatedTime":"1796709910000"}]`))
	fo, err := exg.FetchOrder(sym, "777", nil)
	if err != nil {
		t.Fatal(err)
	}
	if fo.Status != banexg.OdStatusCanceled || fo.Filled != 0.004 || fo.Average != 47000 || fo.Remaining != 0.008 || fo.Fee.Cost != 0.08 || fo.Timestamp != 1796709900000 {
		t.Fatalf("fetch order %+v", fo)
	}
	s.set("/api/v2/private/order/getActiveOrderPage", ok(`{"dataList":[{"id":"9","contractId":"30000001","side":"SELL","price":"50000","size":"1","type":"LIMIT","timeInForce":"POST_ONLY","status":"OPEN","createdTime":"1796709900000"}],"nextPageOffsetData":""}`))
	oo, err := exg.FetchOpenOrders(sym, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(oo) != 1 || oo[0].Type != banexg.OdTypeLimit || !oo[0].PostOnly || oo[0].Status != banexg.OdStatusOpen || oo[0].Side != banexg.OdSideSell {
		t.Fatalf("open orders %+v", oo)
	}
	s.set("/api/v2/private/order/getHistoryOrderFillTransactionPage", ok(`{"dataList":[{"id":"f2","orderId":"9","contractId":"30000001","orderSide":"SELL","fillSize":"0.1","fillValue":"4700","fillFee":"1.9","fillPrice":"47000","direction":"MAKER","matchTime":"1796709920000"},{"id":"f1","orderId":"8","contractId":"30000001","orderSide":"BUY","fillSize":"0.2","fillValue":"9400","fillFee":"4.2","fillPrice":"47000","direction":"TAKER","matchTime":"1796709910000"}],"nextPageOffsetData":""}`))
	mt, err := exg.FetchMyTrades(sym, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(mt) != 2 || mt[0].ID != "f1" || mt[1].ID != "f2" || !mt[1].Maker || mt[0].Maker || mt[1].Side != banexg.OdSideSell || mt[1].Fee.Cost != 1.9 {
		t.Fatalf("my trades %+v", mt)
	}
	if mt[0].PosSide != banexg.PosSideBoth {
		t.Fatalf("one-way fill must report posSide both: %+v", mt[0])
	}
}

func TestErrorsAndSignerKey(t *testing.T) {
	exg, s := newStub(t)
	s.set("/api/v2/private/account/getAccountAsset", `{"code":"INVALID_API_KEY","msg":"bad key"}`)
	if _, err := exg.FetchBalance(nil); err == nil || err.Code != -1 && !strings.Contains(err.Short(), "key") {
		t.Fatalf("expected an api key error, got %v", err)
	}
	// without the signer key orders cannot be placed
	opts := map[string]interface{}{
		banexg.OptApiKey: "k", banexg.OptApiSecret: "s", banexg.OptPassword: "p", banexg.OptUID: "1",
		banexg.OptHosts: map[string]interface{}{HostRest: s.srv.URL, HostWs: "ws" + strings.TrimPrefix(s.srv.URL, "http")},
	}
	nk, xerr := New(opts)
	if xerr != nil {
		t.Fatal(xerr)
	}
	nk.ExgInfo.Name = "Edgex-stub-nokey"
	if _, err := nk.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, 0.01, 47000, nil); err == nil || !strings.Contains(err.Short(), OptSignerKey) {
		t.Fatalf("expected a missing signer key error, got %v", err)
	}
}

func TestStatusMapping(t *testing.T) {
	for in, want := range map[string]string{"PENDING": "open", "OPEN": "open", "UNTRIGGERED": "open", "FILLED": "filled", "CANCELED": "canceled",
		"CANCELING": "canceling", "CANCELED_BY_EXPIRE": "canceled", "REJECTED": "rejected", "EXPIRED": "expired"} {
		if got := mapStatus(in, 0); got != want {
			t.Errorf("%s -> %s want %s", in, got, want)
		}
	}
	if mapStatus("OPEN", 0.1) != banexg.OdStatusPartFilled {
		t.Error("open with fills must be part_filled")
	}
}

func TestWsPublic(t *testing.T) {
	exg, s := newStub(t)
	books, err := exg.WatchOrderBooks([]string{sym}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := recv(t, s.wsReq)
	if req["type"] != "subscribe" || req["channel"] != "depth.30000001.15" {
		t.Fatalf("subscribe %v", req)
	}
	if got := recv(t, s.pongs); got != "1773833240000" { // the server ping is answered by the connection
		t.Fatalf("pong time %s", got)
	}
	push := func(depthType, start, end, asks, bids string) {
		s.wsPush["public"] <- []byte(`{"type":"quote-event","channel":"depth.30000001.15","content":{"dataType":"` + strings.ToLower(depthType) + `","data":[{"contractId":"30000001","level":15,"depthType":"` + depthType +
			`","startVersion":"` + start + `","endVersion":"` + end + `","asks":[` + asks + `],"bids":[` + bids + `]}]}}`)
	}
	push("SNAPSHOT", "1", "5", `{"price":"101","size":"2"},{"price":"102","size":"3"}`, `{"price":"100","size":"1"},{"price":"99","size":"4"}`)
	ob := recv(t, books)
	if ob.Symbol != sym || ob.Nonce != 5 || len(ob.Asks.Price) != 2 || ob.Bids.Price[0] != 100 {
		t.Fatalf("snapshot %+v", ob)
	}
	push("CHANGED", "5", "6", `{"price":"101","size":"0"},{"price":"103","size":"1"}`, `{"price":"100","size":"2"}`)
	ob = recv(t, books)
	if ob.Nonce != 6 || len(ob.Asks.Price) != 2 || ob.Asks.Price[0] != 102 || ob.Asks.Price[1] != 103 || ob.Bids.Size[0] != 2 {
		t.Fatalf("delta %+v asks %+v bids %+v", ob, ob.Asks, ob.Bids)
	}
	// a gap drops the book and asks for a new snapshot
	push("CHANGED", "9", "10", `{"price":"104","size":"1"}`, ``)
	if r := recv(t, s.wsReq); r["type"] != "unsubscribe" {
		t.Fatalf("expected unsubscribe, got %v", r)
	}
	if r := recv(t, s.wsReq); r["type"] != "subscribe" || r["channel"] != "depth.30000001.15" {
		t.Fatalf("expected resubscribe, got %v", r)
	}
	select {
	case ob = <-books:
		t.Fatalf("a gapped delta must not be published: %+v", ob)
	case <-time.After(200 * time.Millisecond):
	}
	push("SNAPSHOT", "20", "21", `{"price":"110","size":"1"}`, `{"price":"109","size":"1"}`)
	if ob = recv(t, books); ob.Nonce != 21 || ob.Asks.Price[0] != 110 || len(ob.Asks.Price) != 1 {
		t.Fatalf("snapshot after gap %+v", ob)
	}

	trades, err := exg.WatchTrades([]string{sym}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := recv(t, s.wsReq); r["channel"] != "trades.30000001" {
		t.Fatalf("trade subscribe %v", r)
	}
	s.wsPush["public"] <- []byte(`{"type":"quote-event","channel":"trades.30000001","content":{"dataType":"Snapshot","data":[{"contractId":"30000001","price":"1","size":"1","time":"1","ticketId":"old"}]}}`)
	s.wsPush["public"] <- []byte(`{"type":"quote-event","channel":"trades.30000001","content":{"dataType":"changed","data":[{"contractId":"30000001","price":"47530.3","size":"0.009","time":"1796709953551","ticketId":"t1","isBuyerMaker":false}]}}`)
	if tr := recv(t, trades); tr.ID != "t1" || tr.Side != banexg.OdSideBuy || tr.Price != 47530.3 || tr.Amount != 0.009 || tr.Timestamp != 1796709953551 || tr.Symbol != sym {
		t.Fatalf("trade %+v", tr)
	}
	klines, err := exg.WatchOHLCVs([][2]string{{sym, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := recv(t, s.wsReq); r["channel"] != "kline.LAST_PRICE.30000001.MINUTE_1" {
		t.Fatalf("kline subscribe %v", r)
	}
	s.wsPush["public"] <- []byte(`{"type":"quote-event","channel":"kline.LAST_PRICE.30000001.MINUTE_1","content":{"dataType":"changed","data":[{"contractId":"30000001","klineTime":"1796709900000","klineType":"MINUTE_1","open":"1","high":"3","low":"0.5","close":"2","size":"7","value":"9","trades":"3"}]}}`)
	if k := recv(t, klines); k.Symbol != sym || k.TimeFrame != "1m" || k.Time != 1796709900000 || k.Close != 2 || k.TradeNum != 3 {
		t.Fatalf("kline %+v", k)
	}
	if err = exg.UnWatchTrades([]string{sym}, nil); err != nil {
		t.Fatal(err)
	}
	if r := recv(t, s.wsReq); r["type"] != "unsubscribe" || r["channel"] != "trades.30000001" {
		t.Fatalf("unsubscribe %v", r)
	}
}

func TestWsPrivate(t *testing.T) {
	exg, s := newStub(t)
	s.set("/api/v2/public/quote/getTicker", ok(`[]`))
	fills, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	positions, err := exg.WatchPositions(nil)
	if err != nil {
		t.Fatal(err)
	}
	h, q := recv(t, s.wsHead), recv(t, s.wsURL)
	if !strings.HasPrefix(q, "accountId=543429922991899150&timestamp=") || h.Get("X-Edgex-Api-Key") != "test-key" {
		t.Fatalf("handshake %s %v", q, h)
	}
	if h.Get("X-Edgex-Signature") != hmacSig("test-secret", h.Get("X-Edgex-Timestamp"), "GET", privPath, q) {
		t.Fatal("private handshake signature mismatch")
	}
	select {
	case r := <-s.wsReq:
		t.Fatalf("private stream must not subscribe: %v", r)
	case <-time.After(200 * time.Millisecond):
	}
	s.wsPush["private"] <- []byte(`{"type":"trade-event","content":{"event":"Snapshot","data":{"order":[{"id":"1","contractId":"30000001","side":"BUY"}],"position":[{"contractId":"30000001","openSize":"1","openValue":"47000"}]}}}`)
	s.wsPush["private"] <- []byte(`{"type":"trade-event","content":{"event":"ORDER_UPDATE","data":{"order":[{"id":"9","contractId":"30000001","side":"SELL","status":"FILLED"}],
		"orderFillTransaction":[{"id":"f1","orderId":"9","fillSize":"0.02","fillValue":"940","fillFee":"0.4","fillPrice":"47000","direction":"TAKER","matchTime":"1796709920000"}],
		"position":[{"contractId":"30000001","openSize":"-0.02","openValue":"-940","updatedTime":"1796709920001"}]}}}`)
	f := recv(t, fills)
	if f.ID != "f1" || f.Symbol != sym || f.Side != banexg.OdSideSell || f.Amount != 0.02 || f.Maker || f.Order != "9" || f.Fee.Cost != 0.4 {
		t.Fatalf("ws fill %+v", f)
	}
	pos := recv(t, positions)
	if len(pos) != 1 || pos[0].Side != banexg.PosSideShort || pos[0].Contracts != 0.02 || pos[0].Symbol != sym {
		t.Fatalf("ws position %+v", pos)
	}
	s.wsPush["private"] <- []byte(`{"type":"trade-event","content":{"event":"ORDER_UPDATE","data":{"position":[{"contractId":"30000001","openSize":"0","openValue":"0"}]}}}`)
	if flat := recv(t, positions); len(flat) != 1 || flat[0].Contracts != 0 || flat[0].Symbol != sym {
		t.Fatalf("closed position %+v", flat)
	}
}
