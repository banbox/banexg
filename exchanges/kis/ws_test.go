package kis

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
)

const (
	testKey = "0123456789abcdef0123456789abcdef" // 32 byte AES-256 key
	testIv  = "abcdef0123456789"
)

func encrypt(t *testing.T, plain string) string {
	t.Helper()
	block, err := aes.NewCipher([]byte(testKey))
	if err != nil {
		t.Fatal(err)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	data := append([]byte(plain), []byte(strings.Repeat(string(rune(pad)), pad))...)
	out := make([]byte, len(data))
	cipher.NewCBCEncrypter(block, []byte(testIv)).CryptBlocks(out, data)
	return base64.StdEncoding.EncodeToString(out)
}

func fields(size int, kv map[int]string) string {
	f := make([]string, size)
	for i, v := range kv {
		f[i] = v
	}
	return strings.Join(f, "^")
}

func tradeRec(code, hour, price, vol, accVol, side string) string {
	return fields(46, map[int]string{tpCode: code, tpHour: hour, tpPrice: price, tpVol: vol, tpAccVol: accVol, tpSide: side, tpDate: "20261208"})
}

func bookRec(code string) string {
	kv := map[int]string{bkCode: code, bkHour: "101530"}
	for i := 0; i < bookDepth; i++ {
		kv[bkAsk+i], kv[bkBid+i], kv[bkAskQty+i], kv[bkBidQty+i] = "0", "0", "0", "0"
	}
	kv[bkAsk], kv[bkAsk+1], kv[bkAskQty], kv[bkAskQty+1] = "71600", "71700", "100", "200"
	kv[bkBid], kv[bkBidQty] = "71500", "150"
	return fields(63, kv)
}

func noticeRec(size int, order, fill, qty, price, orderQty string) string {
	return fields(size, map[int]string{0: "htsid", 1: "1234567801", ntOrder: order, ntSide: "02", ntCode: "005930", ntQty: qty,
		ntPrice: price, ntHour: "101530", ntReject: "0", ntFill: fill, ntOrderQty: orderQty})
}

// wsStub is a KIS websocket gateway: it records what the client sends and pushes frames on demand.
type wsStub struct {
	*banexgtest.WsStub
	recv chan map[string]interface{}
	raw  chan string
}

func newWsStub(t *testing.T) *wsStub {
	t.Helper()
	s := &wsStub{recv: make(chan map[string]interface{}, 50), raw: make(chan string, 50)}
	s.WsStub = banexgtest.NewWs(t, func(c *banexgtest.WsConn, data []byte) {
		s.raw <- string(data)
		var msg map[string]interface{}
		if json.Unmarshal(data, &msg) == nil && msg["body"] != nil { // keep alive echoes are not requests
			s.recv <- msg
		}
	})
	s.URL += "/tryitout"
	return s
}

func (s *wsStub) send(t *testing.T, text string) { t.Helper(); s.Send(t, text) }

func (s *wsStub) next(t *testing.T) map[string]interface{} {
	t.Helper()
	return banexgtest.Recv(t, s.recv)
}

func subscription(t *testing.T, msg map[string]interface{}) (trType, trID, trKey, approval string) {
	t.Helper()
	h, _ := msg["header"].(map[string]interface{})
	in, _ := msg["body"].(map[string]interface{})["input"].(map[string]interface{})
	return h["tr_type"].(string), in["tr_id"].(string), in["tr_key"].(string), h["approval_key"].(string)
}

func wsExchange(t *testing.T) (*Kis, *wsStub) {
	t.Helper()
	s := stubServer(t, nil, nil)
	ws := newWsStub(t)
	s.exg.Hosts.Prod[HostWs] = ws.URL
	t.Cleanup(func() { s.exg.Close() })
	return s.exg, ws
}

func recvTimeout[T any](t *testing.T, ch chan T) T { t.Helper(); return banexgtest.Recv(t, ch) }

func TestWatchTradesAndBooks(t *testing.T) {
	exg, ws := wsExchange(t)
	trades, err := exg.WatchTrades([]string{"005930.KS", "247540.KQ"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		trType, trID, key, approval := subscription(t, ws.next(t))
		if trType != "1" || trID != "H0STCNT0" || approval != "appr-1" {
			t.Fatalf("subscribe: %s %s %s", trType, trID, approval)
		}
		got[key] = true
	}
	if !got["005930"] || !got["247540"] {
		t.Fatalf("keys: %v", got)
	}
	ws.send(t, `{"header":{"tr_id":"H0STCNT0","tr_key":"005930","encrypt":"N"},"body":{"rt_cd":"0","msg_cd":"OPSP0000","msg1":"SUBSCRIBE SUCCESS"}}`)
	ws.send(t, "0|H0STCNT0|002|"+tradeRec("005930", "101530", "71500", "7", "1007", "1")+"^"+tradeRec("005930", "101531", "71400", "3", "1010", "5"))
	a, b := recvTimeout(t, trades), recvTimeout(t, trades)
	if a.Symbol != "005930.KS" || a.Price != 71500 || a.Amount != 7 || a.Cost != 7*71500 || a.ID != "1007" || a.Side != "buy" ||
		time.UnixMilli(a.Timestamp).In(seoul).Format("20060102 150405") != "20261208 101530" {
		t.Fatalf("trade a: %+v", a)
	}
	if b.Price != 71400 || b.Amount != 3 || b.Side != "sell" || b.ID != "1010" || b.Timestamp-a.Timestamp != 1000 {
		t.Fatalf("trade b: %+v", b)
	}
	// keep alive: the PINGPONG frame is echoed
	ping := `{"header":{"tr_id":"PINGPONG","datetime":"20261208101540"}}`
	ws.send(t, ping)
	for echoed := false; !echoed; {
		select {
		case raw := <-ws.raw:
			echoed = raw == ping
		case <-time.After(5 * time.Second):
			t.Fatal("PINGPONG was not echoed")
		}
	}
	// the order book of a stock on the same session
	books, err := exg.WatchOrderBooks([]string{"005930.KS"}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, trID, key, _ := subscription(t, ws.next(t)); trID != "H0STASP0" || key != "005930" {
		t.Fatalf("book subscribe: %s %s", trID, key)
	}
	ws.send(t, "0|H0STASP0|001|"+bookRec("005930"))
	ob := recvTimeout(t, books)
	if ob.Symbol != "005930.KS" || ob.Asks.Depth != 2 || ob.Bids.Depth != 1 {
		t.Fatalf("book: %+v", ob)
	}
	if p, q := ob.Asks.Level(1); p != 71700 || q != 200 {
		t.Fatalf("ask1: %v %v", p, q)
	}
	if p, q := ob.Bids.Level(0); p != 71500 || q != 150 {
		t.Fatalf("bid0: %v %v", p, q)
	}
	// unsubscribe
	if err = exg.UnWatchTrades([]string{"005930.KS"}, nil); err != nil {
		t.Fatal(err)
	}
	if trType, trID, key, _ := subscription(t, ws.next(t)); trType != "2" || trID != "H0STCNT0" || key != "005930" {
		t.Fatalf("unsubscribe: %s %s %s", trType, trID, key)
	}
}

func TestWatchMyTradesEncrypted(t *testing.T) {
	exg, ws := wsExchange(t)
	out, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	if trType, trID, key, _ := subscription(t, ws.next(t)); trType != "1" || trID != "H0STCNI0" || key != "htsid" {
		t.Fatalf("subscribe: %s %s %s", trType, trID, key)
	}
	ws.send(t, `{"header":{"tr_id":"H0STCNI0","tr_key":"htsid","encrypt":"Y"},"body":{"rt_cd":"0","msg_cd":"OPSP0000","msg1":"SUBSCRIBE SUCCESS","output":{"iv":"`+testIv+`","key":"`+testKey+`"}}}`)
	time.Sleep(50 * time.Millisecond)                                                               // the cipher key must be known before the first push
	ws.send(t, "1|H0STCNI0|001|"+encrypt(t, noticeRec(26, "0000117057", "1", "10", "71000", "10"))) // accepted: no fill
	ws.send(t, "1|H0STCNI0|001|"+encrypt(t, noticeRec(26, "0000117057", "2", "4", "71000", "10")))
	ws.send(t, "1|H0STCNI0|001|"+encrypt(t, noticeRec(23, "0000117057", "2", "6", "71100", "10"))) // the older 23 field layout
	a := recvTimeout(t, out)
	if a.Symbol != "005930.KS" || a.Side != "buy" || a.Amount != 4 || a.Price != 71000 || a.Order != "0000117057" || a.Filled != 4 ||
		a.State != banexg.OdStatusPartFilled || a.Cost != 4*71000 || a.ID != "0000117057:4" {
		t.Fatalf("first fill: %+v", a)
	}
	b := recvTimeout(t, out)
	if b.Amount != 6 || b.Price != 71100 || b.Filled != 10 || b.State != banexg.OdStatusFilled {
		t.Fatalf("second fill: %+v", b)
	}
	select {
	case extra := <-out:
		t.Fatalf("an accepted notice is not a fill: %+v", extra)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestWsReconnectResubscribes(t *testing.T) {
	exg, ws := wsExchange(t)
	trades, err := exg.WatchTrades([]string{"005930.KS"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws.next(t)
	ws.Drop(t)
	deadline := time.After(10 * time.Second)
	for {
		select {
		case msg := <-ws.recv:
			if trType, trID, key, approval := subscription(t, msg); trType != "1" || trID != "H0STCNT0" || key != "005930" || approval != "appr-1" {
				t.Fatalf("resubscribe: %s %s %s", trType, trID, key)
			}
			if ws.Conns() < 2 {
				t.Fatal("subscribed again on the old connection")
			}
			ws.send(t, "0|H0STCNT0|001|"+tradeRec("005930", "101600", "71500", "1", "2000", "1"))
			if tr := recvTimeout(t, trades); tr.ID != "2000" {
				t.Fatalf("trade after reconnect: %+v", tr)
			}
			return
		case <-deadline:
			t.Fatal("no resubscription after the reconnect")
		}
	}
}

func TestDecodeFrameErrors(t *testing.T) {
	exg, _ := wsExchange(t)
	if _, err := exg.decodeFrame(nil, []byte("1|H0STCNI0|001|AAAA")); err == nil {
		t.Fatal("encrypted frame without key must fail")
	}
	exg.wsKeys["H0STCNI0"] = wsCipher{key: testKey, iv: testIv}
	if _, err := exg.decodeFrame(nil, []byte("1|H0STCNI0|001|not base64!")); err == nil {
		t.Fatal("bad cipher text must fail")
	}
	msg, err := exg.decodeFrame(nil, []byte("1|H0STCNI0|001|"+encrypt(t, "a^b^c")))
	if err != nil || msg.Text != "a^b^c" || msg.Event != "H0STCNI0" || msg.Object["count"] != "001" {
		t.Fatalf("%v %+v", err, msg)
	}
	if _, err = records(&banexg.WsMsg{Text: "a^b^c", Object: map[string]string{"count": "2"}}, 1); err == nil {
		t.Fatal("fields that do not divide into the record count must fail")
	}
	if _, err = exg.decodeFrame(nil, []byte("{bad")); err == nil {
		t.Fatal("bad json must fail")
	}
	// a failed subscription is only logged
	if msg, err = exg.decodeFrame(nil, []byte(`{"header":{"tr_id":"H0STCNT0"},"body":{"rt_cd":"1","msg_cd":"OPSP8996","msg1":"ALREADY IN USE appkey"}}`)); msg != nil || err != nil {
		t.Fatalf("%v %v", msg, err)
	}
}

func TestWatchLimits(t *testing.T) {
	exg, _ := wsExchange(t)
	noKey, err := New(map[string]interface{}{banexg.OptApiKey: "k", banexg.OptApiSecret: "s", banexg.OptUID: "12345678-01", banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = noKey.WatchMyTrades(nil); err == nil || !strings.Contains(err.Error(), "HTS id") {
		t.Fatalf("hts id: %v", err)
	}
	if _, err = exg.WatchTrades([]string{"005930.KS"}, map[string]interface{}{ParamExchange: "bad"}); err == nil {
		t.Fatal("bad exchange")
	}
	if tr := map[string]string{"KRX": "H0STCNT0", "NXT": "H0NXCNT0", "SOR": "H0UNCNT0"}; true {
		for name, want := range tr {
			if venues[name].wsTrade != want {
				t.Errorf("%s: %s", name, venues[name].wsTrade)
			}
		}
	}
}
