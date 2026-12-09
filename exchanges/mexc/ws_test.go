package mexc

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"google.golang.org/protobuf/encoding/protowire"
)

func recordedSpotFrames(t *testing.T) [][]byte {
	t.Helper()
	var res [][]byte
	for _, line := range strings.Fields(readTestdata(t, "spot_frames.txt")) {
		raw, err := base64.StdEncoding.DecodeString(line)
		if err != nil {
			t.Fatal(err)
		}
		res = append(res, raw)
	}
	return res
}

func recordedFutPushes(t *testing.T) []string {
	t.Helper()
	var res []string
	for _, line := range strings.Split(strings.TrimSpace(readTestdata(t, "fut_frames.jsonl")), "\n") {
		if strings.Contains(line, `"channel":"push.`) {
			res = append(res, line)
		}
	}
	return res
}

func TestSpotFramesDecode(t *testing.T) {
	counts := map[int]int{}
	var lastTo int64
	for _, raw := range recordedSpotFrames(t) {
		f, err := decodeSpotFrame(raw)
		if err != nil || f.Symbol != "BTCUSDT" || !strings.HasPrefix(f.Channel, "spot@public.") {
			t.Fatalf("frame: %v %+v", err, f)
		}
		counts[f.Body]++
		switch f.Body {
		case pbBodyAggreDepth:
			from, _ := strconv.ParseInt(f.FromVersion, 10, 64)
			to, _ := strconv.ParseInt(f.ToVersion, 10, 64)
			if from == 0 || to < from || lastTo > 0 && from != lastTo+1 { // versions are continuous
				t.Fatalf("depth versions %d-%d after %d", from, to, lastTo)
			}
			lastTo = to
			if f.SendTime == 0 || len(f.Asks)+len(f.Bids) == 0 || pbLevels(f.Bids)[0][0] <= 0 {
				t.Fatalf("depth: %+v", f)
			}
		case pbBodyLimitDepth:
			if len(f.Asks) != 5 || len(f.Bids) != 5 || f.ToVersion == "" || lastSegment(f.Channel) != "5" {
				t.Fatalf("limit depth: %+v", f)
			}
		case pbBodyAggreDeals:
			d := f.Deals[0]
			if len(f.Deals) == 0 || utils.StrToFloat(d.Price) <= 0 || utils.StrToFloat(d.Qty) <= 0 || d.Time == 0 || d.ID == "" || d.TradeType < 1 || d.TradeType > 2 {
				t.Fatalf("deals: %+v", f.Deals)
			}
		case pbBodyKline:
			k := f.Kline
			if k.Interval != "Min1" || k.End-k.Start != 60 || utils.StrToFloat(k.High) < utils.StrToFloat(k.Low) || utils.StrToFloat(k.Amt) <= 0 {
				t.Fatalf("kline: %+v", k)
			}
		}
	}
	for _, body := range []int{pbBodyAggreDepth, pbBodyLimitDepth, pbBodyAggreDeals, pbBodyKline} {
		if counts[body] == 0 {
			t.Fatalf("no frame of body %d: %v", body, counts)
		}
	}
}

// The incremental book built from the recorded pushes and the REST snapshot must equal the snapshot-depth channel
// at the same version.
func TestSpotBookSyncMatchesLimitDepth(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{"GET /api/v3/depth": {200, readTestdata(t, "spot_depth_snapshot.json")}})
	m, _ := exg.GetMarket("BTC/USDT")
	var deltas []*spotFrame
	limits := map[int64]*spotFrame{}
	for _, raw := range recordedSpotFrames(t) {
		f, _ := decodeSpotFrame(raw)
		v, _ := strconv.ParseInt(f.ToVersion, 10, 64)
		if f.Body == pbBodyAggreDepth {
			deltas = append(deltas, f)
		} else if f.Body == pbBodyLimitDepth {
			limits[v] = f
		}
	}
	snapVer := int64(0)
	var snap struct{ LastUpdateId int64 }
	_ = json.Unmarshal([]byte(readTestdata(t, "spot_depth_snapshot.json")), &snap)
	snapVer = snap.LastUpdateId
	// the last push whose version has a snapshot-depth twin after the snapshot version
	cut := -1
	for i, f := range deltas {
		if to, _ := strconv.ParseInt(f.ToVersion, 10, 64); to > snapVer && limits[to] != nil {
			cut = i
		}
	}
	if cut < 0 {
		t.Fatal("recording has no snapshot-depth frame aligned with a depth push")
	}
	exg.addBook(m, "out", 0)
	for _, f := range deltas[:cut+1] {
		exg.onSpotDepth(&banexg.WsClient{}, f)
	}
	want := limits[mustInt(deltas[cut].ToVersion)]
	deadline := time.Now().Add(5 * time.Second)
	for {
		exg.bookLock.Lock()
		book := exg.books[m.Symbol].book
		exg.bookLock.Unlock()
		if book != nil && book.Nonce == mustInt(want.ToVersion) {
			for i := 0; i < 5; i++ {
				if book.Asks.Price[i] != utils.StrToFloat(want.Asks[i].Price) || book.Asks.Size[i] != utils.StrToFloat(want.Asks[i].Qty) ||
					book.Bids.Price[i] != utils.StrToFloat(want.Bids[i].Price) || book.Bids.Size[i] != utils.StrToFloat(want.Bids[i].Qty) {
					t.Fatalf("level %d differs: ask %v/%v bid %v/%v want %+v %+v", i, book.Asks.Price[i], book.Asks.Size[i],
						book.Bids.Price[i], book.Bids.Size[i], want.Asks[i], want.Bids[i])
				}
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("book not synced: %+v", book)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func mustInt(s string) int64 {
	v, _ := strconv.ParseInt(s, 10, 64)
	return v
}

func TestBookDeltaContinuity(t *testing.T) {
	exg, _ := stubServer(t, nil)
	m, _ := exg.GetMarket("BTC/USDT")
	exg.addBook(m, "out", 0)
	st := exg.books[m.Symbol]
	st.fetching = true // no REST snapshot in this test
	snap := toBook(m, 1, 10, [][2]float64{{101, 1}, {102, 1}}, [][2]float64{{99, 1}}, 0)
	snap.Asks.Depth, snap.Bids.Depth = 100, 100
	// pushes buffered before the snapshot: [8,9] is contained, [10,12] reaches past it
	exg.onBookDelta(m.Symbol, bookDelta{from: 8, to: 9, asks: [][2]float64{{101, 5}}})
	exg.onBookDelta(m.Symbol, bookDelta{from: 10, to: 12, asks: [][2]float64{{101, 0}}})
	if !exg.installSnapshot(st, snap) || snap.Nonce != 12 || snap.Asks.Price[0] != 102 {
		t.Fatalf("install: %+v %+v", snap, snap.Asks)
	}
	exg.onBookDelta(m.Symbol, bookDelta{from: 13, to: 13, bids: [][2]float64{{99.5, 2}}})
	exg.onBookDelta(m.Symbol, bookDelta{from: 5, to: 6, bids: [][2]float64{{50, 1}}}) // stale
	if snap.Nonce != 13 || snap.Bids.Price[0] != 99.5 || len(snap.Bids.Price) != 2 {
		t.Fatalf("after pushes: %+v %+v", snap, snap.Bids)
	}
	st.fetching = true
	exg.onBookDelta(m.Symbol, bookDelta{from: 20, to: 20}) // gap: the book is dropped and refetched
	if st.book != nil || len(st.buf) != 1 {
		t.Fatalf("gap not detected: %+v", st)
	}
	// a snapshot older than the buffered push is rejected
	old := toBook(m, 1, 5, nil, nil, 0)
	if exg.installSnapshot(st, old) {
		t.Fatal("stale snapshot accepted")
	}
}

type wsTestServer struct {
	*banexgtest.WsStub
	mu   sync.Mutex
	hand map[*banexgtest.WsConn]*http.Request
}

// requests returns the received requests normalized to sorted JSON keys.
func (s *wsTestServer) requests() []string {
	res := s.Msgs()
	for i, r := range res {
		var v interface{}
		if json.Unmarshal([]byte(r), &v) == nil {
			b, _ := json.Marshal(v)
			res[i] = string(b)
		}
	}
	return res
}

// newWsServer serves a websocket; onReq answers each request of a client with frames ([]byte binary, string text).
func newWsServer(t *testing.T, onReq func(r *http.Request, req string) []interface{}) *wsTestServer {
	t.Helper()
	s := &wsTestServer{hand: map[*banexgtest.WsConn]*http.Request{}}
	s.WsStub = banexgtest.NewWs(t, func(c *banexgtest.WsConn, msg []byte) {
		s.mu.Lock()
		r := s.hand[c]
		s.mu.Unlock()
		for _, frame := range onReq(r, string(msg)) {
			switch v := frame.(type) {
			case []byte:
				_ = c.Binary(v)
			case string:
				_ = c.Text(v)
			}
		}
	})
	s.OnConnect = func(c *banexgtest.WsConn, r *http.Request) {
		s.mu.Lock()
		s.hand[c] = r
		s.mu.Unlock()
	}
	return s
}

// expectReqs waits until the server has received all wanted request fragments.
func (s *wsTestServer) expectReqs(t *testing.T, wants ...string) {
	t.Helper()
	var got string
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		got = strings.Join(s.requests(), "\n")
		missing := false
		for _, w := range wants {
			missing = missing || !strings.Contains(got, w)
		}
		if !missing {
			return
		}
	}
	t.Fatalf("missing requests %v in\n%s", wants, got)
}

func recv[T any](t *testing.T, ch chan T, what string) T {
	t.Helper()
	return banexgtest.Recv(t, ch)
}

func spotFrameReplay(t *testing.T) func(r *http.Request, req string) []interface{} {
	frames := recordedSpotFrames(t)
	return func(_ *http.Request, req string) []interface{} {
		if !strings.Contains(req, `"SUBSCRIPTION"`) {
			return nil
		}
		res := []interface{}{`{"id":0,"code":0,"msg":"ok"}`}
		for _, f := range frames {
			res = append(res, f)
		}
		return res
	}
}

func TestSpotPublicStreams(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{"GET /api/v3/depth": {200, readTestdata(t, "spot_depth_snapshot.json")}})
	t.Cleanup(func() { _ = exg.Close() })
	srv := newWsServer(t, spotFrameReplay(t))
	exg.Hosts.Prod[HostWsSpot] = srv.URL
	trades, err := exg.WatchTrades([]string{"BTC/USDT"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tr := recv(t, trades, "trade"); tr.Symbol != "BTC/USDT" || tr.Price <= 0 || tr.Amount <= 0 || tr.Cost != tr.Price*tr.Amount ||
		tr.ID == "" || (tr.Side != "buy" && tr.Side != "sell") {
		t.Fatalf("trade: %+v", tr)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{"BTC/USDT", "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if k := recv(t, candles, "kline"); k.Symbol != "BTC/USDT" || k.TimeFrame != "1m" || k.Time%60000 != 0 || k.High < k.Low || k.Quote <= 0 {
		t.Fatalf("kline: %+v", k)
	}
	snapBooks, err := exg.WatchOrderBooks([]string{"BTC/USDT"}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := recv(t, snapBooks, "snapshot book"); b.Symbol != "BTC/USDT" || len(b.Asks.Price) != 5 || b.Bids.Price[0] >= b.Asks.Price[0] {
		t.Fatalf("book: %+v", b)
	}
	srv.expectReqs(t,
		`{"method":"SUBSCRIPTION","params":["spot@public.aggre.deals.v3.api.pb@100ms@BTCUSDT"]}`,
		`{"method":"SUBSCRIPTION","params":["spot@public.kline.v3.api.pb@BTCUSDT@Min1"]}`,
		`{"method":"SUBSCRIPTION","params":["spot@public.limit.depth.v3.api.pb@BTCUSDT@5"]}`)
	if err = exg.UnWatchTrades([]string{"BTC/USDT"}, nil); err != nil {
		t.Fatal(err)
	}
	if err = exg.UnWatchOHLCVs([][2]string{{"BTC/USDT", "1m"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err = exg.UnWatchOrderBooks([]string{"BTC/USDT"}, nil); err != nil {
		t.Fatal(err)
	}
	srv.expectReqs(t, `"UNSUBSCRIPTION","params":["spot@public.aggre.deals.v3.api.pb@100ms@BTCUSDT"]`,
		`"UNSUBSCRIPTION","params":["spot@public.kline.v3.api.pb@BTCUSDT@Min1"]`,
		`"UNSUBSCRIPTION","params":["spot@public.limit.depth.v3.api.pb@BTCUSDT@5"]`)
}

func TestSpotIncrementalBookStream(t *testing.T) {
	exg, _ := stubServer(t, banexgtest.Routes{"GET /api/v3/depth": {200, readTestdata(t, "spot_depth_snapshot.json")}})
	t.Cleanup(func() { _ = exg.Close() })
	exg.Hosts.Prod[HostWsSpot] = newWsServer(t, spotFrameReplay(t)).URL
	books, err := exg.WatchOrderBooks([]string{"BTC/USDT"}, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	var lastTo int64
	for _, raw := range recordedSpotFrames(t) {
		if f, _ := decodeSpotFrame(raw); f.Body == pbBodyAggreDepth {
			lastTo = mustInt(f.ToVersion)
		}
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case b := <-books:
			if b.Nonce == lastTo {
				if len(b.Asks.Price) > 100 || b.Bids.Price[0] >= b.Asks.Price[0] {
					t.Fatalf("book: %v %v", b.Asks.Price, b.Bids.Price)
				}
				return
			}
		case <-deadline:
			t.Fatalf("book never reached version %d", lastTo)
		}
	}
}

func TestSpotSubscriptionCap(t *testing.T) {
	exg, _ := stubServer(t, nil)
	t.Cleanup(func() { _ = exg.Close() })
	exg.Hosts.Prod[HostWsSpot] = newWsServer(t, func(*http.Request, string) []interface{} { return nil }).URL
	client, err := exg.wsClient(banexg.MarketSpot, "")
	if err != nil {
		t.Fatal(err)
	}
	maxConns := exg.WsMaxConns
	keys := make([]string, wsSpotMaxSubs*maxConns+1)
	for i := range keys {
		keys[i] = banexg.WsKey(kindDeals, "SYM"+strconv.Itoa(i))
	}
	if err = exg.subscribe(client, keys[:wsSpotMaxSubs]); err != nil {
		t.Fatal(err)
	}
	if err = exg.subscribe(client, keys[:wsSpotMaxSubs]); err != nil { // already subscribed keys do not count twice
		t.Fatal(err)
	}
	// one more key opens a second connection; no connection ever carries more than 30
	if err = exg.subscribe(client, keys[:wsSpotMaxSubs+1]); err != nil {
		t.Fatal(err)
	}
	conns, lock := client.LockConns()
	n := len(conns)
	lock.Unlock()
	if n != 2 {
		t.Fatalf("want 2 connections, got %d", n)
	}
	// filling every connection is fine, one key more is refused
	if err = exg.subscribe(client, keys[:wsSpotMaxSubs*maxConns]); err != nil {
		t.Fatal(err)
	}
	for id, st := range client.GetConnSubStats(0) {
		if len(st.Stamps) > wsSpotMaxSubs {
			t.Fatalf("conn %d carries %d subscriptions", id, len(st.Stamps))
		}
	}
	if err = exg.subscribe(client, keys); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("cap not enforced: %v", err)
	}
}

func futFrameReplay(t *testing.T) func(r *http.Request, req string) []interface{} {
	pushes := recordedFutPushes(t)
	return func(_ *http.Request, req string) []interface{} {
		if !strings.Contains(req, `"method":"sub.`) {
			return nil
		}
		res := []interface{}{`{"channel":"rs.sub.x","data":"success","ts":1}`}
		for _, p := range pushes {
			res = append(res, p)
		}
		return res
	}
}

func TestFuturesPublicStreams(t *testing.T) {
	exg, _ := stubServer(t, nil)
	t.Cleanup(func() { _ = exg.Close() })
	srv := newWsServer(t, futFrameReplay(t))
	exg.Hosts.Prod[HostWsFut] = srv.URL
	trades, err := exg.WatchTrades([]string{"BTC/USDT:USDT"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tr := recv(t, trades, "trade"); tr.Symbol != "BTC/USDT:USDT" || tr.Price <= 0 || tr.ID == "" || tr.Amount < 0.0001 ||
		tr.Cost != tr.Amount*tr.Price {
		t.Fatalf("trade: %+v", tr)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{"BTC/USDT:USDT", "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if k := recv(t, candles, "kline"); k.TimeFrame != "1m" || k.Time%60000 != 0 || k.Volume <= 0 || k.Quote <= 0 || k.High < k.Low {
		t.Fatalf("kline: %+v", k)
	}
	marks, err := exg.WatchMarkPrices([]string{"BTC/USDT:USDT"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := recv(t, marks, "mark price"); p["BTC/USDT:USDT"] <= 0 || exg.MarkPrices["linear"]["BTC/USDT:USDT"] <= 0 {
		t.Fatalf("mark: %v", p)
	}
	srv.expectReqs(t, `{"method":"sub.deal","param":{"symbol":"BTC_USDT"}}`,
		`{"method":"sub.kline","param":{"interval":"Min1","symbol":"BTC_USDT"}}`, `{"method":"sub.fair.price","param":{"symbol":"BTC_USDT"}}`)
	if err = exg.UnWatchTrades([]string{"BTC/USDT:USDT"}, nil); err != nil {
		t.Fatal(err)
	}
	srv.expectReqs(t, `{"method":"unsub.deal","param":{"symbol":"BTC_USDT"}}`)
	if _, err = exg.WatchMarkPrices([]string{"BTC/USDT"}, nil); err == nil {
		t.Fatal("spot mark price must be rejected")
	}
	if _, err = exg.WatchTrades([]string{"BTC/USDT", "BTC/USDT:USDT"}, nil); err == nil {
		t.Fatal("mixed spot and contract symbols must be rejected")
	}
}

// Contract depth: the snapshot channel replaces the book, pushes are applied on top of the REST snapshot.
func TestFuturesBooks(t *testing.T) {
	snapshot := `{"success":true,"code":0,"data":{"asks":[[101,10,1],[102,20,1]],"bids":[[99,10,1],[98,20,1]],"version":5,"timestamp":1}}`
	exg, _ := stubServer(t, banexgtest.Routes{"GET /api/v1/contract/depth/BTC_USDT": {200, snapshot}})
	t.Cleanup(func() { _ = exg.Close() })
	srv := newWsServer(t, func(_ *http.Request, req string) []interface{} {
		switch {
		case strings.Contains(req, "sub.depth.full"):
			return []interface{}{`{"symbol":"BTC_USDT","channel":"push.depth.full","ts":1,"data":{"cts":2,"asks":[[101,10,1]],"bids":[[99,5,1]],"version":9}}`}
		case strings.Contains(req, `"sub.depth"`):
			return []interface{}{
				`{"symbol":"BTC_USDT","channel":"push.depth","ts":1,"data":{"cts":2,"asks":[[101,0,0]],"bids":[],"begin":4,"end":4,"version":4}}`, // contained
				`{"symbol":"BTC_USDT","channel":"push.depth","ts":1,"data":{"cts":3,"asks":[[101,0,0]],"bids":[[99,7,2]],"begin":6,"end":7,"version":7}}`,
				`{"symbol":"BTC_USDT","channel":"push.depth","ts":1,"data":{"cts":4,"asks":[[100.5,3,1]],"bids":[],"begin":8,"end":8,"version":8}}`,
			}
		}
		return nil
	})
	exg.Hosts.Prod[HostWsFut] = srv.URL
	snaps, err := exg.WatchOrderBooks([]string{"BTC/USDT:USDT"}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := recv(t, snaps, "snapshot book"); b.Nonce != 9 || len(b.Asks.Price) != 1 || b.Bids.Size[0] != 5*0.0001 {
		t.Fatalf("snapshot book: %+v %+v", b, b.Bids)
	}
	if err = exg.UnWatchOrderBooks([]string{"BTC/USDT:USDT"}, nil); err != nil {
		t.Fatal(err)
	}
	books, err := exg.WatchOrderBooks([]string{"BTC/USDT:USDT"}, 200, nil)
	if err != nil {
		t.Fatal(err)
	}
	for {
		b := recv(t, books, "incremental book")
		if b.Nonce == 8 {
			if b.Asks.Price[0] != 100.5 || b.Asks.Price[1] != 102 || b.Bids.Size[0] != 7*0.0001 {
				t.Fatalf("book: %v %v %v", b.Asks.Price, b.Bids.Price, b.Bids.Size)
			}
			return
		}
	}
}

func pbStr(num protowire.Number, s string) []byte {
	return protowire.AppendString(protowire.AppendTag(nil, num, protowire.BytesType), s)
}

func pbInt(num protowire.Number, v int64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, num, protowire.VarintType), uint64(v))
}

func pbMsg(parts ...[]byte) []byte {
	var res []byte
	for _, p := range parts {
		res = append(res, p...)
	}
	return res
}

func pbWrapper(channel, symbol string, body protowire.Number, msg []byte) []byte {
	return pbMsg(pbStr(pbWrapperChannel, channel), pbStr(pbWrapperSymbol, symbol), pbInt(pbWrapperSend, 1700000000000),
		protowire.AppendBytes(protowire.AppendTag(nil, body, protowire.BytesType), msg))
}

// Frames of the private streams are built from the proto definitions (they cannot be recorded without keys).
func TestSpotPrivateStreams(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /api/v3/userDataStream": {200, `{"listenKey":"lk123"}`},
		"PUT /api/v3/userDataStream":  {200, `{"listenKey":"lk123"}`},
		"GET /api/v3/account":         {200, `{"balances":[{"asset":"USDT","free":"10","locked":"0"},{"asset":"BTC","free":"1","locked":"0"}]}`},
	})
	t.Cleanup(func() { _ = exg.Close() })
	deal := pbWrapper("spot@private.deals.v3.api.pb", "BTCUSDT", pbBodyMyDeal, pbMsg(pbStr(1, "47000.5"), pbStr(2, "0.002"), pbStr(3, "94.001"),
		pbInt(4, 2), pbInt(5, 1), pbStr(7, "tid1"), pbStr(8, "cid1"), pbStr(9, "oid1"), pbStr(10, "0.0001"), pbStr(11, "USDT"), pbInt(12, 1700000000123)))
	account := pbWrapper("spot@private.account.v3.api.pb", "", pbBodyAccount, pbMsg(pbStr(1, "USDT"), pbStr(3, "6.5"), pbStr(5, "3.5"), pbInt(8, 1700000000456)))
	var listenKeyQuery string
	var mu sync.Mutex
	srv := newWsServer(t, func(r *http.Request, req string) []interface{} {
		mu.Lock()
		listenKeyQuery = r.URL.Query().Get("listenKey")
		mu.Unlock()
		if !strings.Contains(req, `"SUBSCRIPTION"`) {
			return nil
		}
		return []interface{}{deal, account}
	})
	exg.Hosts.Prod[HostWsSpot] = srv.URL
	myTrades, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	balances, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	tr := recv(t, myTrades, "my trade")
	if tr.ID != "tid1" || tr.Symbol != "BTC/USDT" || tr.Side != "sell" || tr.Amount != 0.002 || tr.Price != 47000.5 || tr.Cost != 94.001 ||
		tr.Order != "oid1" || tr.ClientID != "cid1" || !tr.Maker || tr.Fee == nil || tr.Fee.Cost != 0.0001 || tr.Fee.Currency != "USDT" || tr.Timestamp != 1700000000123 {
		t.Fatalf("my trade: %+v %+v", tr, tr.Fee)
	}
	var bal *banexg.Balances
	for bal = recv(t, balances, "balance"); bal.Assets["USDT"].Free != 6.5; bal = recv(t, balances, "balance") {
	}
	if a := bal.Assets["USDT"]; a.Used != 3.5 || a.Total != 10 || bal.Assets["BTC"].Free != 1 {
		t.Fatalf("balance: %+v %+v", a, bal.Assets["BTC"])
	}
	mu.Lock()
	defer mu.Unlock()
	if listenKeyQuery != "lk123" {
		t.Fatalf("listenKey in url: %q", listenKeyQuery)
	}
	for _, r := range *reqs {
		if r.Method == "POST" && r.Path == "/api/v3/userDataStream" && r.Header.Get("X-MEXC-APIKEY") != "mx0key" {
			t.Fatalf("listen key request not signed: %+v", r)
		}
	}
}

func TestListenKeyKeepAliveAndClose(t *testing.T) {
	exg, reqs := stubServer(t, banexgtest.Routes{
		"POST /api/v3/userDataStream":   {200, `{"listenKey":"lk123"}`},
		"PUT /api/v3/userDataStream":    {200, `{"listenKey":"lk123"}`},
		"DELETE /api/v3/userDataStream": {200, `{"listenKey":"lk123"}`},
	})
	if k, err := exg.getListenKey("default"); err != nil || k != "lk123" {
		t.Fatalf("%v %s", err, k)
	}
	exg.keepListenKeys() // fresh key: nothing to do
	exg.listenKeys["default"].stamp -= listenKeyRefresh.Milliseconds() + 1
	exg.keepListenKeys()
	if put := lastReq(t, reqs, "PUT"); !strings.Contains(put.Query, "listenKey=lk123") || !strings.Contains(put.Query, "signature=") {
		t.Fatalf("keep alive: %+v", put)
	}
	exg.dropListenKey("default")
	if del := lastReq(t, reqs, "DELETE"); !strings.Contains(del.Query, "listenKey=lk123") || exg.listenKeys["default"] != nil {
		t.Fatalf("delete: %+v", del)
	}
}

// Contract private pushes follow the documented shapes (https://www.mexc.com/api-docs/futures/websocket-api); they
// are not recorded from a live account. The server pushes right after the login, so every case uses a fresh exchange
// (a second watcher on the same connection reuses the login and only sees later pushes).
func futPrivateExg(t *testing.T) (*MEXC, func() map[string]interface{}) {
	exg, _ := stubServer(t, banexgtest.Routes{
		"GET /api/v1/private/account/assets":          {200, `{"success":true,"code":0,"data":[{"currency":"USDT","positionMargin":3,"frozenBalance":1,"availableBalance":32.8,"equity":37,"unrealized":0.2}]}`},
		"GET /api/v1/private/position/open_positions": {200, `{"success":true,"code":0,"data":[]}`},
	})
	t.Cleanup(func() { _ = exg.Close() })
	push := []interface{}{
		`{"channel":"rs.login","data":"success","ts":1}`,
		`{"channel":"push.personal.order.deal","ts":1,"data":{"category":1,"fee":0.0006,"feeCurrency":"USDT","id":"d1","isTaker":false,"orderId":"o1","positionMode":1,"price":47000.5,"profit":0,"side":3,"symbol":"BTC_USDT","timestamp":1700000000123,"vol":30}}`,
		`{"channel":"push.personal.asset","ts":1700000000999,"data":{"availableBalance":40,"bonus":0,"currency":"USDT","frozenBalance":2,"positionMargin":3}}`,
		`{"channel":"push.personal.position","ts":1,"data":{"positionId":77,"symbol":"BTC_USDT","holdVol":5,"positionType":2,"openType":2,"state":1,"holdAvgPrice":47000,"liquidatePrice":50000,"im":3,"leverage":10,"updateTime":1700000000555}}`,
		`{"channel":"push.personal.position","ts":2,"data":{"positionId":77,"symbol":"BTC_USDT","holdVol":0,"positionType":2,"openType":2,"state":3,"holdAvgPrice":47000,"leverage":10,"updateTime":1700000000666}}`,
	}
	var login map[string]interface{}
	var mu sync.Mutex
	srv := newWsServer(t, func(_ *http.Request, req string) []interface{} {
		if !strings.Contains(req, `"login"`) {
			return nil
		}
		mu.Lock()
		_ = json.Unmarshal([]byte(req), &login)
		mu.Unlock()
		return push
	})
	exg.Hosts.Prod[HostWsFut] = srv.URL
	return exg, func() map[string]interface{} {
		mu.Lock()
		defer mu.Unlock()
		return login
	}
}

func TestFuturesPrivateMyTrades(t *testing.T) {
	exg, login := futPrivateExg(t)
	myTrades, err := exg.WatchMyTrades(map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	tr := recv(t, myTrades, "my trade")
	if tr.ID != "d1" || tr.Symbol != "BTC/USDT:USDT" || tr.Side != "sell" || tr.Amount != 30*0.0001 || tr.Order != "o1" || !tr.Maker ||
		tr.Fee == nil || tr.Fee.Cost != 0.0006 || tr.Timestamp != 1700000000123 {
		t.Fatalf("my trade: %+v", tr)
	}
	lg := login()
	param, _ := lg["param"].(map[string]interface{})
	ts, _ := param["reqTime"].(string)
	want, _ := hmacHex("secret", "mx0key"+ts)
	if lg["method"] != "login" || param["apiKey"] != "mx0key" || param["signature"] != want || ts == "" {
		t.Fatalf("login request: %v", lg)
	}
}

func TestFuturesPrivateBalance(t *testing.T) {
	exg, _ := futPrivateExg(t)
	balances, err := exg.WatchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	first := recv(t, balances, "initial balance")
	if first.Assets["USDT"].Free != 32.8 || first.Assets["USDT"].Total != 37 {
		t.Fatalf("initial balance: %+v", first.Assets["USDT"])
	}
	bal := recv(t, balances, "balance")
	if a := bal.Assets["USDT"]; a.Free != 40 || a.Used != 5 || a.Total != 45 {
		t.Fatalf("balance: %+v", a)
	}
}

func TestFuturesPrivatePositions(t *testing.T) {
	exg, _ := futPrivateExg(t)
	positions, err := exg.WatchPositions(nil)
	if err != nil {
		t.Fatal(err)
	}
	open := recv(t, positions, "position")
	if p := open[0]; p.Symbol != "BTC/USDT:USDT" || p.Side != banexg.PosSideShort || p.Contracts != 0.0005 || p.ContractSize != 0.0001 || p.EntryPrice != 47000 || p.Leverage != 10 {
		t.Fatalf("position: %+v", p)
	}
	if closed := recv(t, positions, "closed position"); closed[0].Contracts != 0 {
		t.Fatalf("closed position: %+v", closed[0])
	}
	acc, _ := exg.GetAccount("")
	acc.LockPos.Lock()
	left := len(acc.MarPositions[banexg.MarketLinear])
	acc.LockPos.Unlock()
	if left != 0 {
		t.Fatalf("closed position kept in the account cache: %d", left)
	}
	if _, err = exg.WatchPositions(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}); err == nil {
		t.Fatal("spot positions must be rejected")
	}
}

func countReqs(reqs *[]recorded, method string) int {
	n := 0
	for _, r := range *reqs {
		if r.Method == method {
			n++
		}
	}
	return n
}

// TestRefreshWsURLUsesValidListenKey: every dial of the private spot stream keeps the known key alive, and
// replaces a key the server no longer accepts.
func TestRefreshWsURLUsesValidListenKey(t *testing.T) {
	put := banexgtest.Reply{Status: 200, Body: `{"listenKey":"lk123"}`}
	for _, tc := range []struct {
		name  string
		put   banexgtest.Reply
		posts int
	}{{"alive", put, 1}, {"expired", banexgtest.Reply{Status: 400, Body: `{"code":700002,"msg":"listenKey invalid"}`}, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			exg, reqs := stubServer(t, banexgtest.Routes{
				"POST /api/v3/userDataStream": {200, `{"listenKey":"lk123"}`},
				"PUT /api/v3/userDataStream":  tc.put,
			})
			for i := 0; i < 2; i++ { // the first dial creates the key, the second one is a reconnect
				url, err := exg.refreshWsURL("wss://ws.example/ws", banexg.MarketSpot, "default")
				if err != nil || url != "wss://ws.example/ws?listenKey=lk123" {
					t.Fatalf("dial %d: %q %v", i, url, err)
				}
			}
			if posts := countReqs(reqs, "POST"); posts != tc.posts || countReqs(reqs, "PUT") != 1 {
				t.Fatalf("POST %d PUT %d, want %d and 1", posts, countReqs(reqs, "PUT"), tc.posts)
			}
		})
	}
	if url, _ := (&MEXC{}).refreshWsURL("wss://ws.example/ws", banexg.MarketSpot, ""); url != "wss://ws.example/ws" {
		t.Fatalf("public stream url changed: %s", url)
	}
}
