package cryptocom

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
	"github.com/gorilla/websocket"
)

func TestChannelOf(t *testing.T) {
	cases := map[string]string{
		banexg.WsKey(keyBook, "BTCUSD-PERP", "10"): "book.BTCUSD-PERP.10",
		banexg.WsKey(keyTrade, "BTC_USDT"):         "trade.BTC_USDT",
		banexg.WsKey(keyCandle, "BTC_USDT", "1h"):  "candlestick.1h.BTC_USDT",
		banexg.WsKey(keyMark, "BTCUSD-PERP"):       "mark.BTCUSD-PERP",
		banexg.WsKey(keyMyTrade):                   "user.trade",
		banexg.WsKey(keyMyTrade, "BTCUSD-PERP"):    "user.trade.BTCUSD-PERP",
		banexg.WsKey(keyBalance):                   "user.balance",
	}
	for key, want := range cases {
		if got := channelOf(key); got != want {
			t.Errorf("%s got %s want %s", key, got, want)
		}
	}
	for limit, want := range map[int]int{0: 50, 1: 10, 10: 10, 11: 50, 500: 50} {
		if got := bookDepth(limit); got != want {
			t.Errorf("bookDepth(%d)=%d want %d", limit, got, want)
		}
	}
}

func TestSubscribeMsgs(t *testing.T) {
	exg := newTestExg(t)
	var keys []string
	for i := 0; i < 120; i++ {
		keys = append(keys, banexg.WsKey(keyTrade, "T"+utils.FmtFloat(float64(i))))
	}
	keys = append(keys, banexg.WsKey(keyBook, "BTCUSD-PERP", "10"))
	msgs := exg.subscribeMsgs(wsMethodSub, keys)
	if len(msgs) != 4 { // 3 batches of trade channels + 1 book request
		t.Fatalf("requests %d", len(msgs))
	}
	book := msgs[3]["params"].(map[string]interface{})
	if book["book_subscription_type"] != "SNAPSHOT_AND_UPDATE" || book["book_update_frequency"] != wsBookFreqMs {
		t.Fatalf("book params %v", book)
	}
	if first := msgs[0]["params"].(map[string]interface{}); len(first["channels"].([]string)) != wsSubBatch || first["book_subscription_type"] != nil {
		t.Fatalf("trade params %v", first)
	}
	un := exg.subscribeMsgs(wsMethodUnsub, keys[len(keys)-1:])
	if p := un[0]["params"].(map[string]interface{}); p["book_update_frequency"] != nil || un[0]["method"] != "unsubscribe" {
		t.Fatalf("unsubscribe %v", un[0])
	}
}

const (
	snapMsg  = `{"id":-1,"method":"subscribe","code":0,"result":{"instrument_name":"BTCUSD-PERP","subscription":"book.BTCUSD-PERP.10","channel":"book","depth":10,"data":[{"asks":[["101","4","1"],["102","2","1"]],"bids":[["100","5","1"],["99","3","1"]],"t":1,"tt":1,"u":402149479077280,"cs":-452431252}]}}`
	deltaMsg = `{"id":-1,"method":"subscribe","code":0,"result":{"instrument_name":"BTCUSD-PERP","subscription":"book.BTCUSD-PERP.10","channel":"book.update","depth":10,"data":[{"update":{"asks":[],"bids":[["100","7","2"],["99","0","0"]]},"t":2,"tt":2,"u":402149479201472,"pu":402149479077280,"cs":-1547630818}]}}`
)

func TestApplyBook_Continuity(t *testing.T) {
	exg := newTestExg(t)
	ms := loadMarkets(t, exg)
	m := ms["BTCUSD-PERP"]
	var snap, delta wsMsg
	if err := json.Unmarshal([]byte(snapMsg), &snap); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(deltaMsg), &delta); err != nil {
		t.Fatal(err)
	}
	var snaps []*BookRsp
	_ = json.Unmarshal(snap.Result.Data, &snaps)
	var deltas []*wsBookDelta
	_ = json.Unmarshal(delta.Result.Data, &deltas)
	book, ok := exg.applyBook(m, snaps[0], nil, 5, 10)
	if !ok || book.Nonce != 402149479077280 || book.Limit != 5 {
		t.Fatalf("snapshot %+v", book)
	}
	if p, s := book.Bids.Level(0); p != 100 || s != 5 {
		t.Fatalf("best bid %v/%v", p, s)
	}
	book, ok = exg.applyBook(m, nil, deltas[0], 5, 10)
	if !ok || book.Nonce != 402149479201472 {
		t.Fatalf("delta %+v", book)
	}
	if p, s := book.Bids.Level(0); p != 100 || s != 7 {
		t.Fatalf("best bid after delta %v/%v", p, s)
	}
	if p, _ := book.Bids.Level(1); p != 0 {
		t.Fatalf("removed level must be gone, got %v", p)
	}
	deltas[0].Prev = 7 // gap
	if _, ok = exg.applyBook(m, nil, deltas[0], 5, 10); ok || exg.OrderBooks[m.Symbol] != nil {
		t.Fatal("a gapped delta must drop the book")
	}
	if _, ok = exg.applyBook(m, nil, deltas[0], 5, 10); ok {
		t.Fatal("a delta without a book must be rejected")
	}
}

// fakeWs speaks the subset of the Crypto.com market data protocol the adapter uses and records the requests.
type fakeWs struct {
	*httptest.Server
	mu       sync.Mutex
	requests []map[string]interface{}
	bookSubs int
}

func (f *fakeWs) subscribedBooks() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bookSubs
}

func (f *fakeWs) sawMethod(method string) map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.requests {
		if r["method"] == method {
			return r
		}
	}
	return nil
}

func newFakeWs(t *testing.T) *fakeWs {
	f := &fakeWs{}
	up := websocket.Upgrader{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		send := func(s string) { _ = c.WriteMessage(websocket.TextMessage, []byte(s)) }
		for {
			_, raw, err := c.ReadMessage()
			if err != nil {
				return
			}
			var req map[string]interface{}
			_ = json.Unmarshal(raw, &req)
			f.mu.Lock()
			f.requests = append(f.requests, req)
			f.mu.Unlock()
			if req["method"] != "subscribe" {
				continue
			}
			id := utils.FmtFloat(req["id"].(float64))
			p := req["params"].(map[string]interface{})
			for _, ch := range p["channels"].([]interface{}) {
				switch name := ch.(string); {
				case strings.HasPrefix(name, "book."):
					f.mu.Lock()
					f.bookSubs++
					n := f.bookSubs
					f.mu.Unlock()
					send(`{"id":` + id + `,"method":"subscribe","code":0,"channel":"` + name + `"}`)
					send(snapMsg)
					if n == 1 {
						send(deltaMsg)
						// a delta that does not continue the sequence
						send(strings.Replace(deltaMsg, `"pu":402149479077280`, `"pu":5`, 1))
					}
				case strings.HasPrefix(name, "trade."):
					// the initial history carries the request id and must not reach the caller
					send(`{"id":` + id + `,"method":"subscribe","code":0,"result":{"instrument_name":"BTCUSD-PERP","subscription":"trade.BTCUSD-PERP","channel":"trade","data":[{"d":"1","t":1,"p":"1","q":"1","s":"SELL","i":"BTCUSD-PERP"}]}}`)
					send(`{"id":-1,"method":"subscribe","code":0,"result":{"instrument_name":"BTCUSD-PERP","subscription":"trade.BTCUSD-PERP","channel":"trade","data":[{"d":"2","t":1796706463514,"p":"47204.5","q":"0.0001","s":"BUY","i":"BTCUSD-PERP","m":"46"}]}}`)
				case strings.HasPrefix(name, "mark."):
					send(`{"id":` + id + `,"method":"subscribe","code":0,"result":{"instrument_name":"BTCUSD-PERP","subscription":"mark.BTCUSD-PERP","channel":"mark","data":[{"v":"47197.6","t":1796706462000}]}}`)
				case strings.HasPrefix(name, "candlestick."):
					send(`{"id":-1,"method":"subscribe","code":0,"result":{"instrument_name":"BTCUSD-PERP","subscription":"candlestick.1h.BTCUSD-PERP","channel":"candlestick","interval":"1h","data":[{"o":"1","h":"3","l":"0.5","c":"2","v":"9","t":1796706000000,"ut":1796706463514}]}}`)
				}
			}
			if f.sawMethod("public/respond-heartbeat") == nil {
				send(`{"id":424242,"method":"public/heartbeat","code":0}`)
			}
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func TestWs_MarketStreams(t *testing.T) {
	fs, ws := newFakeServer(t), newFakeWs(t)
	exg := newExgFor(t, fs)
	exg.SetOnHost(func(n string) string {
		switch n {
		case HostRest:
			return fs.URL
		case HostWsMarket:
			return "ws" + strings.TrimPrefix(ws.URL, "http")
		}
		return ""
	})
	defer exg.Close()
	sym := "BTC/USD:USD"
	books, err := exg.WatchOrderBooks([]string{sym}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{sym}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{sym}, nil)
	if err != nil {
		t.Fatal(err)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{sym, "1h"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.WatchMarkPrices([]string{"BTC/USDT"}, nil); err == nil {
		t.Fatal("spot has no mark price")
	}
	timeout := time.After(15 * time.Second)
	var gotTrade, gotMark, gotCandle bool
	for !(gotTrade && gotMark && gotCandle && ws.subscribedBooks() >= 2) {
		select {
		case b := <-books:
			bp, _ := b.Bids.Level(0)
			ap, _ := b.Asks.Level(0)
			if bp <= 0 || ap <= bp {
				t.Fatalf("bad book %v / %v", bp, ap)
			}
		case tr := <-trades:
			if tr.ID != "2" || tr.Side != "buy" || tr.Symbol != sym || tr.Price != 47204.5 || tr.Amount != 0.0001 {
				t.Fatalf("trade %+v (the id-1 history row must be skipped)", tr)
			}
			gotTrade = true
		case m := <-marks:
			if m[sym] != 47197.6 {
				t.Fatalf("mark %v", m)
			}
			gotMark = true
		case c := <-candles:
			if c.Symbol != sym || c.TimeFrame != "1h" || c.Close != 2 || c.Time != 1796706000000 {
				t.Fatalf("candle %+v", c)
			}
			gotCandle = true
		case <-timeout:
			t.Fatalf("timeout: trade=%v mark=%v candle=%v bookSubs=%d", gotTrade, gotMark, gotCandle, ws.subscribedBooks())
		}
	}
	// the gap triggered an unsubscribe and a fresh subscription
	deadline := time.Now().Add(5 * time.Second)
	for ws.sawMethod("unsubscribe") == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if ws.sawMethod("unsubscribe") == nil {
		t.Fatal("book gap must resubscribe")
	}
	hb := ws.sawMethod("public/respond-heartbeat")
	deadline = time.Now().Add(5 * time.Second)
	for hb == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		hb = ws.sawMethod("public/respond-heartbeat")
	}
	if hb == nil || hb["id"] != float64(424242) {
		t.Fatalf("heartbeat reply %v", hb)
	}
	sub := ws.sawMethod("subscribe")
	if sub == nil || sub["nonce"] == nil || sub["id"] == nil {
		t.Fatalf("subscribe request %v", sub)
	}
	var book *banexg.OrderBook
	for deadline = time.Now().Add(5 * time.Second); book == nil && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		exg.OdBookLock.Lock()
		book = exg.OrderBooks[sym]
		exg.OdBookLock.Unlock()
	}
	if book == nil {
		t.Fatal("book missing after resync")
	}
}
