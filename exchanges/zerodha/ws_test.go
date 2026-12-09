package zerodha

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
)

// wsStub is a Kite ticker: it records what the client sends and pushes frames on demand.
type wsStub struct {
	*banexgtest.WsStub
	recv  chan map[string]interface{}
	query chan string
}

func newWsStub(t *testing.T) *wsStub {
	t.Helper()
	s := &wsStub{recv: make(chan map[string]interface{}, 50), query: make(chan string, 10)}
	s.WsStub = banexgtest.NewWs(t, func(c *banexgtest.WsConn, data []byte) {
		var msg map[string]interface{}
		if json.Unmarshal(data, &msg) == nil {
			s.recv <- msg
		}
	})
	s.OnConnect = func(c *banexgtest.WsConn, r *http.Request) { s.query <- r.URL.RawQuery }
	return s
}

func (s *wsStub) sendBinary(t *testing.T, data []byte) {
	t.Helper()
	if err := s.Conn(t).Binary(data); err != nil {
		t.Fatal(err)
	}
}

func (s *wsStub) sendText(t *testing.T, text string) { t.Helper(); s.Send(t, text) }

func (s *wsStub) next(t *testing.T) map[string]interface{} {
	t.Helper()
	return banexgtest.Recv(t, s.recv)
}

func wsExchange(t *testing.T) (*Zerodha, *wsStub) {
	t.Helper()
	s := stubServer(t, nil, nil)
	ws := newWsStub(t)
	s.exg.Hosts.Prod[HostWs] = ws.URL
	t.Cleanup(func() { s.exg.Close() })
	return s.exg, ws
}

func recvTimeout[T any](t *testing.T, ch chan T) T { t.Helper(); return banexgtest.Recv(t, ch) }

func noPush[T any](t *testing.T, ch chan T) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("unexpected push: %+v", v)
	case <-time.After(100 * time.Millisecond):
	}
}

// expectSubscribe reads the subscribe and mode messages of the given tokens.
func expectSubscribe(t *testing.T, ws *wsStub, tokens ...float64) {
	t.Helper()
	sub, mode := ws.next(t), ws.next(t)
	vals := func(v interface{}) []interface{} { return v.([]interface{}) }
	if sub["a"] != "subscribe" || len(vals(sub["v"])) != len(tokens) {
		t.Fatalf("subscribe: %v", sub)
	}
	for i, tok := range tokens {
		if vals(sub["v"])[i] != tok {
			t.Fatalf("subscribe tokens: %v, want %v", sub["v"], tokens)
		}
	}
	if mode["a"] != "mode" || vals(mode["v"])[0] != "full" || len(vals(vals(mode["v"])[1])) != len(tokens) {
		t.Fatalf("mode: %v", mode)
	}
}

// fullPacket builds a full mode packet for a token with one bid and one ask level.
func fullPacket(token uint32, bidPx, bidQty, askPx, askQty uint32) []byte {
	b := make([]byte, lenFull)
	copy(b, ints(token, 100000))
	copy(b[60:], ints(1625461887)) // exchange timestamp
	put := func(at int, px, qty uint32) { copy(b[at:], ints(qty, px)); b[at+9] = 1 }
	put(depthPos, bidPx, bidQty)
	put(depthPos+5*depthSize, askPx, askQty)
	return b
}

func TestWatchOrderBooks(t *testing.T) {
	exg, ws := wsExchange(t)
	books, err := exg.WatchOrderBooks([]string{"INFY.NS", "NIFTY/INR:INR-261229"}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	expectSubscribe(t, ws, 408065, 15072002)
	if q := <-ws.query; !strings.Contains(q, "api_key=key") || !strings.Contains(q, "access_token=tok") {
		t.Fatalf("connect query %q", q)
	}
	ws.sendBinary(t, []byte{0}) // heartbeat
	ws.sendText(t, `{"type":"error","data":"Invalid token"}`)
	ws.sendText(t, `{"type":"message","data":"hello"}`)
	noPush(t, books)
	// the official full packet of INFY, then a derivative packet whose quantities are lots (65 shares)
	ws.sendBinary(t, frameOf(sdkPacket(t, "ticker_full.packet")))
	ob := recvTimeout(t, books)
	if ob.Symbol != "INFY.NS" || ob.TimeStamp != 1625461887000 {
		t.Fatalf("book %s %d", ob.Symbol, ob.TimeStamp)
	}
	if p, q := ob.Bids.Level(0); p != 1573.4 || q != 5 {
		t.Fatalf("bid0 %v %v", p, q)
	}
	if p, q := ob.Bids.Level(4); p != 1572.85 || q != 50 {
		t.Fatalf("bid4 %v %v", p, q)
	}
	if p, q := ob.Asks.Level(0); p != 1573.7 || q != 172 {
		t.Fatalf("ask0 %v %v", p, q)
	}
	if p, _ := ob.Asks.Level(5); p != 0 {
		t.Fatal("only 5 levels")
	}
	ws.sendBinary(t, frameOf(fullPacket(15072002, 2499990, 130, 2500010, 195), sdkPacket(t, "ticker_quote.packet")))
	fut := recvTimeout(t, books)
	if fut.Symbol != "NIFTY/INR:INR-261229" {
		t.Fatalf("symbol %s", fut.Symbol)
	}
	if p, q := fut.Bids.Level(0); p != 24999.9 || q != 2 {
		t.Fatalf("future bid %v %v", p, q)
	}
	if p, q := fut.Asks.Level(0); p != 25000.1 || q != 3 {
		t.Fatalf("future ask %v %v", p, q)
	}
	noPush(t, books) // the quote mode packet of the same frame has no depth
	// a book already handed out is never modified by later pushes
	ws.sendBinary(t, frameOf(fullPacket(408065, 150000, 7, 150100, 8)))
	next := recvTimeout(t, books)
	if p, _ := next.Bids.Level(0); p != 1500 {
		t.Fatalf("next bid %v", p)
	}
	if p, _ := ob.Bids.Level(0); p != 1573.4 {
		t.Fatalf("an earlier book changed: %v", p)
	}
}

func TestUnWatchOrderBooks(t *testing.T) {
	exg, ws := wsExchange(t)
	if _, err := exg.WatchOrderBooks([]string{"INFY.NS", "SBIN.NS"}, 0, nil); err != nil {
		t.Fatal(err)
	}
	expectSubscribe(t, ws, 408065, 779521)
	if err := exg.UnWatchOrderBooks([]string{"INFY.NS"}, nil); err != nil {
		t.Fatal(err)
	}
	msg := ws.next(t)
	if msg["a"] != "unsubscribe" || len(msg["v"].([]interface{})) != 1 || msg["v"].([]interface{})[0] != 408065.0 {
		t.Fatalf("unsubscribe: %v", msg)
	}
}

func TestWsReconnectResubscribes(t *testing.T) {
	exg, ws := wsExchange(t)
	books, err := exg.WatchOrderBooks([]string{"INFY.NS"}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	expectSubscribe(t, ws, 408065)
	ws.Drop(t)
	deadline := time.After(15 * time.Second)
	for {
		select {
		case msg := <-ws.recv:
			if msg["a"] != "subscribe" || msg["v"].([]interface{})[0] != 408065.0 {
				t.Fatalf("resubscribe: %v", msg)
			}
			if mode := ws.next(t); mode["a"] != "mode" || mode["v"].([]interface{})[0] != "full" {
				t.Fatalf("mode after reconnect: %v", mode)
			}
			if ws.Conns() < 2 {
				t.Fatal("subscribed again on the old connection")
			}
			ws.sendBinary(t, frameOf(fullPacket(408065, 150000, 7, 150100, 8)))
			if ob := recvTimeout(t, books); ob.Symbol != "INFY.NS" {
				t.Fatalf("book after reconnect: %+v", ob)
			}
			return
		case <-deadline:
			t.Fatal("no resubscription after the reconnect")
		}
	}
}

func orderPush(id, status, exchange, symbol string, qty, filled int, avg float64) string {
	b, _ := json.Marshal(map[string]interface{}{"type": "order", "data": map[string]interface{}{
		"order_id": id, "status": status, "exchange": exchange, "tradingsymbol": symbol, "transaction_type": "BUY", "order_type": "LIMIT",
		"quantity": qty, "filled_quantity": filled, "average_price": avg, "price": 100, "order_timestamp": "2026-12-08 10:15:30",
		"exchange_timestamp": "2026-12-08 10:15:31", "variety": "regular", "validity": "DAY", "product": "CNC", "checksum": "secret-derived",
	}})
	return string(b)
}

func TestWatchMyTrades(t *testing.T) {
	exg, ws := wsExchange(t)
	trades, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	<-ws.query
	ws.sendText(t, orderPush("1", "OPEN", "NSE", "INFY", 10, 0, 0))
	noPush(t, trades)
	ws.sendText(t, orderPush("1", "OPEN", "NSE", "INFY", 10, 4, 100.5))
	a := recvTimeout(t, trades)
	if a.Symbol != "INFY.NS" || a.Order != "1" || a.Amount != 4 || a.Price != 100.5 || a.Filled != 4 || a.Side != "buy" || a.State != banexg.OdStatusPartFilled {
		t.Fatalf("partial fill %+v", a)
	}
	if want := time.Date(2026, 12, 8, 10, 15, 31, 0, kolkata).UnixMilli(); a.Timestamp != want {
		t.Fatalf("timestamp %d, want %d", a.Timestamp, want)
	}
	if _, leaked := a.Info.Map()["checksum"]; leaked {
		t.Fatal("the postback checksum (derived from the api secret) must not reach callers")
	}
	ws.sendText(t, orderPush("1", "COMPLETE", "NSE", "INFY", 10, 10, 100.9))
	b := recvTimeout(t, trades)
	if b.Amount != 6 || b.Filled != 10 || b.State != banexg.OdStatusFilled || b.Price < 101.16 || b.Price > 101.17 {
		t.Fatalf("final fill %+v", b) // (10*100.9 - 4*100.5) / 6 = 101.1666..
	}
	// derivative: 130 shares are 2 lots of 65
	ws.sendText(t, orderPush("2", "COMPLETE", "NFO", "NIFTY26DECFUT", 130, 130, 25000))
	c := recvTimeout(t, trades)
	if c.Symbol != "NIFTY/INR:INR-261229" || c.Amount != 2 || c.Filled != 2 || c.Price != 25000 {
		t.Fatalf("future fill %+v", c)
	}
}

func TestDecodeFrame(t *testing.T) {
	exg, _ := wsExchange(t)
	dec := decodeFrame(exg)
	if msg, err := dec(nil, []byte{0}); msg != nil || err != nil {
		t.Fatalf("heartbeat: %v %v", msg, err)
	}
	if exg.lastFrame.Load() == 0 {
		t.Fatal("a heartbeat must refresh the liveness stamp")
	}
	if msg, err := dec(nil, frameOf(ints(1, 2))); err != nil || msg == nil || msg.Event != evTicks {
		t.Fatalf("binary: %v %v", msg, err)
	}
	if msg, err := dec(nil, []byte(`{"type":"order","data":{"order_id":"1"}}`)); err != nil || msg == nil || msg.Event != evOrder || msg.Text != `{"order_id":"1"}` {
		t.Fatalf("order: %v %v", msg, err)
	}
	for _, text := range []string{`{"type":"error","data":"x"}`, `{"type":"message","data":"x"}`, `{"type":"other"}`} {
		if msg, err := dec(nil, []byte(text)); msg != nil || err != nil {
			t.Fatalf("%s: %v %v", text, msg, err)
		}
	}
	if _, err := dec(nil, []byte(`{bad json`)); err == nil {
		t.Fatal("bad json must fail")
	}
}

// the postback has distinct keys only; make sure no key of the order JSON is matched by a differently cased field
func TestOrderPostbackSdkMock(t *testing.T) {
	exg, _ := wsExchange(t)
	row, info, err := decodeOrder(testdata(t, "postback.json"))
	if err != nil {
		t.Fatal(err)
	}
	od := exg.parseOrder(row, info)
	if od.ID != "220303000308932" || od.Status != banexg.OdStatusFilled || od.Symbol != "SBIN.NS" || od.Filled != 1 || od.Average != 470 || od.Type != "market" {
		t.Fatalf("postback order %+v", od)
	}
	if want := time.Date(2022, 3, 3, 9, 24, 25, 0, kolkata).UnixMilli(); od.Timestamp != want {
		t.Fatalf("timestamp %d", od.Timestamp)
	}
}
