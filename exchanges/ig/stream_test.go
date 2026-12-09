package ig

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/gorilla/websocket"
)

func TestDecodeFields(t *testing.T) {
	// first update carries everything, later ones are deltas
	cur, ch, err := decodeFields(nil, "11217.8|11218.6|10:00:00|TRADEABLE", 4)
	if err != nil || cur[0] != "11217.8" || cur[3] != "TRADEABLE" || !ch[0] || !ch[3] {
		t.Fatalf("%v %v %v", cur, ch, err)
	}
	cur2, ch2, err := decodeFields(cur, "11218.0|^3", 4)
	if err != nil || cur2[0] != "11218.0" || cur2[1] != "11218.6" || cur2[3] != "TRADEABLE" || !ch2[0] || ch2[1] || ch2[3] {
		t.Fatalf("^N: %v %v %v", cur2, ch2, err)
	}
	cur3, ch3, _ := decodeFields(cur2, "||#|$", 4)
	if cur3[0] != "11218.0" || cur3[2] != "" || cur3[3] != "" || ch3[0] || ch3[1] || !ch3[2] || !ch3[3] {
		t.Fatalf("empty/#/$: %v %v", cur3, ch3)
	}
	cur4, _, err := decodeFields(nil, "a%7Cb%25|%23x||", 4)
	if err != nil || cur4[0] != "a|b%" || cur4[1] != "#x" {
		t.Fatalf("percent: %q %v", cur4, err)
	}
	if _, _, err = decodeFields(nil, "1|2|3", 2); err == nil {
		t.Fatal("too many fields must fail")
	}
	if _, _, err = decodeFields(nil, "^x", 2); err == nil {
		t.Fatal("bad ^N must fail")
	}
	if cur[0] != "11217.8" {
		t.Fatal("the previous state must not be modified")
	}
}

// fakeLS is a Lightstreamer server speaking the subset of TLCP the adapter uses.
type fakeLS struct {
	mu       sync.Mutex
	want     int // control requests per session after which the script runs
	sessions int
	creates  []url.Values
	controls []url.Values
	script   func(sess int, send func(string), subs map[string]string)
}

func newFakeLS(t *testing.T, script func(sess int, send func(string), subs map[string]string)) (*fakeLS, string) {
	t.Helper()
	fl := &fakeLS{script: script}
	up := websocket.Upgrader{Subprotocols: []string{tlcpProto}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		fl.mu.Lock()
		fl.sessions++
		sess := fl.sessions
		fl.mu.Unlock()
		var wmu sync.Mutex
		send := func(s string) {
			wmu.Lock()
			defer wmu.Unlock()
			_ = ws.WriteMessage(websocket.TextMessage, []byte(s))
		}
		subs := map[string]string{}
		for {
			_, msg, err := ws.ReadMessage()
			if err != nil {
				return
			}
			name, form, _ := strings.Cut(string(msg), "\r\n")
			vals, _ := url.ParseQuery(form)
			switch name {
			case "wsok":
				send("WSOK\r\n")
			case "create_session":
				fl.mu.Lock()
				fl.creates = append(fl.creates, vals)
				fl.mu.Unlock()
				send("CONOK,S1,50000,5000,*\r\nSERVNAME,test\r\nCLIENTIP,127.0.0.1\r\nCONS,unlimited\r\n")
			case "control":
				fl.mu.Lock()
				fl.controls = append(fl.controls, vals)
				fl.mu.Unlock()
				id := vals.Get("LS_subId")
				subs[id] = vals.Get("LS_group")
				send("REQOK," + vals.Get("LS_reqId") + "\r\nSUBOK," + id + ",1," + "4\r\n")
				if len(subs) == fl.expectSubs() {
					go fl.script(sess, send, subs)
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	return fl, srv.URL
}

// expectSubs is the number of control requests after which the script starts (set by the test through script reads).
func (f *fakeLS) expectSubs() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.want
}

func recv[T any](t *testing.T, ch chan T) T {
	t.Helper()
	return banexgtest.Recv(t, ch, 10*time.Second)
}

func TestStream_OrderBookAndReconnect(t *testing.T) {
	fl, lsURL := newFakeLS(t, nil)
	fl.want = 1
	fl.script = func(sess int, send func(string), subs map[string]string) {
		if sess == 1 {
			// the pushed book is one shared object per symbol: give the reader time to check each update
			send("U,1,1,11217.8|11218.6|10:00:00|TRADEABLE\r\n")
			time.Sleep(100 * time.Millisecond)
			send("U,1,1,11218.0|^3\r\n")
			time.Sleep(100 * time.Millisecond)
			send("LOOP,0\r\n") // the server asks for a new session: the conn must reconnect and resubscribe
			return
		}
		send("U,1,1,11219.0|11219.8|10:00:05|TRADEABLE\r\n")
	}
	exg, st := newStub(t, nil, nil)
	st.lsURL = lsURL
	ch, err := exg.WatchOrderBooks([]string{"EUR/USD"}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	b1 := recv(t, ch)
	bid, bsz := b1.Bids.Level(0)
	ask, _ := b1.Asks.Level(0)
	if b1.Symbol != "EUR/USD" || bid != 1.12178 || ask != 1.12186 || bsz != 0 { // IG has no size: unknown, not the minimum deal size
		t.Fatalf("book1 %v %v %v %v", b1.Symbol, bid, ask, bsz)
	}
	b2 := recv(t, ch)
	if bid, _ = b2.Bids.Level(0); bid != 1.1218 {
		t.Fatalf("delta bid %v", bid)
	}
	if ask, _ = b2.Asks.Level(0); ask != 1.12186 {
		t.Fatalf("unchanged ask must be kept: %v", ask)
	}
	b3 := recv(t, ch)
	if bid, _ = b3.Bids.Level(0); bid != 1.1219 {
		t.Fatalf("after reconnect %v", bid)
	}
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if fl.sessions != 2 || len(fl.creates) != 2 {
		t.Fatalf("sessions %d", fl.sessions)
	}
	c := fl.creates[0]
	if c.Get("LS_user") != "ABC12" || c.Get("LS_password") != "CST-cst-1|XST-xst-1" {
		t.Fatalf("create_session %v", c)
	}
	ctl := fl.controls[0]
	if ctl.Get("LS_op") != "add" || ctl.Get("LS_mode") != "MERGE" || ctl.Get("LS_group") != "MARKET:CS.D.EURUSD.CFD.IP" ||
		ctl.Get("LS_schema") != marketSchema || ctl.Get("LS_snapshot") != "true" {
		t.Fatalf("control %v", ctl)
	}
	if got := len(fl.controls); got != 2 {
		t.Fatalf("resubscribed after reconnect: %d controls", got)
	}
}

func TestStream_MyTrades(t *testing.T) {
	fl, lsURL := newFakeLS(t, nil)
	fl.want = 1
	fl.script = func(sess int, send func(string), subs map[string]string) {
		open := `{"dealId":"DIAAAAA1","dealReference":"R1","direction":"BUY","epic":"CS.D.EURUSD.CFD.IP","status":"OPEN","dealStatus":"ACCEPTED","level":1.07123,"size":2.0,"timestamp":"2024-05-06T09:15:00.000"}`
		upd := `{"dealId":"DIAAAAA1","direction":"BUY","epic":"CS.D.EURUSD.CFD.IP","status":"UPDATED","dealStatus":"ACCEPTED","level":1.07123,"size":2.0}`
		closed := `{"dealId":"DIAAAAA1","dealReference":"R2","direction":"BUY","epic":"CS.D.EURUSD.CFD.IP","status":"DELETED","dealStatus":"ACCEPTED","level":1.0733,"size":2.0,"timestamp":"2024-05-06T10:00:00"}`
		// CONFIRMS | OPU | WOU: empty fields are unchanged, # is null; only the OPU changes each time
		send("U,1,1,#|" + open + "|#\r\n")
		send("U,1,1,|" + upd + "|\r\n")
		send("U,1,1,|" + closed + "|\r\n")
		send("U,1,1,{\"dealStatus\":\"ACCEPTED\"}||\r\n") // a confirmation alone is not a fill
	}
	exg, st := newStub(t, nil, nil)
	st.lsURL = lsURL
	ch, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	o := recv(t, ch)
	if o.Side != banexg.OdSideBuy || o.Amount != 2 || o.Price != 1.07123 || o.Symbol != "EUR/USD" || o.Order != "DIAAAAA1" || o.ClientID != "R1" ||
		o.ReduceOnly || o.Timestamp != time.Date(2024, 5, 6, 9, 15, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("open fill %+v", o)
	}
	c := recv(t, ch) // the UPDATED event in between yields nothing
	if c.Side != banexg.OdSideSell || c.Price != 1.0733 || !c.ReduceOnly || c.ID != "DIAAAAA1:DELETED" {
		t.Fatalf("close fill %+v", c)
	}
	select {
	case extra := <-ch:
		t.Fatalf("unexpected trade %+v", extra)
	case <-time.After(300 * time.Millisecond):
	}
	fl.mu.Lock()
	defer fl.mu.Unlock()
	ctl := fl.controls[0]
	if ctl.Get("LS_mode") != "DISTINCT" || ctl.Get("LS_group") != "TRADE:ABC12" || ctl.Get("LS_schema") != tradeSchema {
		t.Fatalf("control %v", ctl)
	}
}

func TestStream_BadCredentialsGiveUp(t *testing.T) {
	up := websocket.Upgrader{Subprotocols: []string{tlcpProto}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			_, msg, err := ws.ReadMessage()
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(string(msg), "wsok"):
				_ = ws.WriteMessage(websocket.TextMessage, []byte("WSOK\r\n"))
			case strings.HasPrefix(string(msg), "create_session"):
				_ = ws.WriteMessage(websocket.TextMessage, []byte("CONERR,1,Wrong credentials\r\n"))
			}
		}
	}))
	t.Cleanup(srv.Close)
	exg, st := newStub(t, nil, nil)
	st.lsURL = srv.URL
	conn, err := exg.dialStream(nil, "", "", "default", nil)
	if err != nil {
		t.Fatal(err)
	}
	sc := conn.(*streamConn)
	sc.wait = time.Millisecond
	if _, err = sc.ReadMsg(); err == nil || !sc.dead.Load() {
		t.Fatalf("a rejected session must end the conn: %v", err)
	}
	if n := len(st.find("POST", "/session")); n != maxConErrs {
		t.Fatalf("each retry logs in again: %d", n)
	}
	if _, err = conn.NextWriter(); err == nil {
		t.Fatal("the conn is read only")
	}
}
