package backpack

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

func fields(t *testing.T, name string) utils.Fields {
	t.Helper()
	f, err := utils.DecodeFields([]byte(testdata(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestWsOrderEvents(t *testing.T) {
	exg, _ := stubServer(t, nil)
	// the payload has "p"/"P", "q"/"Q", "i"/"I", "o"/"O", "e"/"E" ... keys that differ by case only
	fill := exg.myTradeOf(fields(t, "ws_order_fill.json"))
	if fill == nil || fill.ID != "9001" || fill.Order != "28" || fill.Symbol != "SOL/USDC:USDC" || fill.Side != banexg.OdSideBuy || fill.Type != "limit" ||
		fill.Amount != 0.4 || fill.Price != 150.5 || !fill.Maker || fill.Fee == nil || fill.Fee.Cost != 0.012 || fill.Fee.Currency != "USDC" ||
		fill.Filled != 0.4 || fill.ClientID != "77" || fill.State != banexg.OdStatusPartFilled || fill.Timestamp != 1694687692989 || abs(fill.Average-150.5) > 1e-9 {
		t.Fatalf("fill: %+v fee=%+v", fill, fill.Fee)
	}
	cancel := exg.myTradeOf(fields(t, "ws_order_cancelled.json"))
	if cancel == nil || cancel.State != banexg.OdStatusCanceled || cancel.Amount != 2 || cancel.Price != 160 || cancel.Filled != 0.5 || cancel.Order != "29" || cancel.Side != banexg.OdSideSell || cancel.Fee != nil {
		t.Fatalf("cancel: %+v", cancel)
	}
	accepted := fields(t, "ws_order_fill.json")
	accepted["e"] = json.RawMessage(`"orderAccepted"`)
	if exg.myTradeOf(accepted) != nil {
		t.Fatal("orderAccepted carries no fill")
	}
}

func TestWsPositionAndKline(t *testing.T) {
	exg, _ := stubServer(t, nil)
	p := parseWsPosition(exg, fields(t, "ws_position.json"))
	// "b" (break-even), "p" (realized pnl) and "Q" must not leak into entry price, unrealized pnl and quantity
	if p.Symbol != "SOL/USDC:USDC" || p.Side != banexg.PosSideShort || p.Contracts != 0.5 || p.EntryPrice != 150 || p.UnrealizedPnl != -1 || p.MarkPrice != 152 || p.Leverage != 50 || p.ID != "88" || p.TimeStamp != 1694687692989 {
		t.Fatalf("position: %+v", p)
	}
	k := fields(t, "ws_kline.json")
	if parseTime(k.Str("t")) != 1796637600000 || k.Num("c") != 150.5 || k.Num("o") != 150 || k.Num("n") != 7 {
		t.Fatalf("kline fields: t=%s T=%s", k.Str("t"), k.Str("T"))
	}
}

type wsStub struct{ *banexgtest.WsStub }

func (s *wsStub) messages() []map[string]interface{} {
	var res []map[string]interface{}
	for _, raw := range s.Msgs() {
		var msg map[string]interface{}
		if json.Unmarshal([]byte(raw), &msg) == nil {
			res = append(res, msg)
		}
	}
	return res
}

// newWsStub serves a websocket endpoint; every client message is acked and passed to onMsg, which may push
// stream events through send.
func newWsStub(t *testing.T, onMsg func(msg map[string]interface{}, send func(stream string, data interface{}))) *wsStub {
	t.Helper()
	return &wsStub{banexgtest.NewWs(t, func(c *banexgtest.WsConn, raw []byte) {
		var msg map[string]interface{}
		if json.Unmarshal(raw, &msg) != nil {
			return
		}
		_ = c.Text(`{"id":null,"error":null}`)
		onMsg(msg, func(stream string, data interface{}) {
			b, _ := json.Marshal(map[string]interface{}{"stream": stream, "data": data})
			_ = c.Text(string(b))
		})
	})}
}

func depthEv(first, last int64, asks, bids [][]string) map[string]interface{} {
	return map[string]interface{}{"e": "depth", "E": 1, "s": "SOL_USDC", "a": asks, "b": bids, "U": first, "u": last, "T": last * 1000}
}

func waitBook(t *testing.T, ch chan *banexg.OrderBook, nonce int64) *banexg.OrderBook {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case b := <-ch:
			if b.Nonce == nonce {
				return b
			}
		case <-timeout:
			t.Fatalf("no book with nonce %d", nonce)
		}
	}
}

func TestWsDepthSync(t *testing.T) {
	var snaps int
	var mu sync.Mutex
	snapshot := func(*recorded) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		snaps++
		if snaps == 1 {
			return 200, `{"asks":[["59.49","1"],["59.50","2"]],"bids":[["59.48","3"],["59.47","4"]],"lastUpdateId":"100","timestamp":100000}`
		}
		return 200, `{"asks":[["59.60","2"]],"bids":[["59.00","1"]],"lastUpdateId":"120","timestamp":120000}`
	}
	exg, reqs := stubServer(t, map[string]route{"GET /api/v1/depth": snapshot})
	stub := newWsStub(t, func(msg map[string]interface{}, send func(string, interface{})) {
		if msg["method"] != "SUBSCRIBE" {
			return
		}
		go func() {
			s := "depth.SOL_USDC"
			send(s, depthEv(98, 100, [][]string{{"59.49", "9"}}, nil)) // already inside the snapshot
			send(s, depthEv(101, 102, nil, [][]string{{"59.50", "7"}}))
			send(s, depthEv(103, 103, [][]string{{"59.49", "0"}}, nil))
			time.Sleep(500 * time.Millisecond)
			send(s, depthEv(110, 111, nil, [][]string{{"1.00", "1"}})) // gap: ids 104..109 are missing
			time.Sleep(500 * time.Millisecond)
			send(s, depthEv(121, 122, [][]string{{"59.55", "5"}}, nil))
		}()
	})
	exg.Hosts.Prod[HostWs] = stub.URL
	defer exg.Close()
	ch, err := exg.WatchOrderBooks([]string{"SOL/USDC"}, 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := waitBook(t, ch, 103)
	if b.Bids.Price[0] != 59.50 || b.Bids.Size[0] != 7 || b.Asks.Price[0] != 59.50 || b.Asks.Size[0] != 2 || len(b.Asks.Price) != 1 || b.Bids.Price[1] != 59.48 {
		t.Fatalf("book after first sync: bids=%v/%v asks=%v/%v", b.Bids.Price, b.Bids.Size, b.Asks.Price, b.Asks.Size)
	}
	b = waitBook(t, ch, 122)
	if len(b.Bids.Price) != 1 || b.Bids.Price[0] != 59.00 || len(b.Asks.Price) != 2 || b.Asks.Price[0] != 59.55 || b.Asks.Price[1] != 59.60 {
		t.Fatalf("book after resync (the gap event must not be applied): bids=%v asks=%v", b.Bids.Price, b.Asks.Price)
	}
	mu.Lock()
	defer mu.Unlock()
	if snaps != 2 {
		t.Fatalf("snapshots: %d", snaps)
	}
	if q := lastReq(reqs, "GET", "/api/v1/depth").Query; q != "limit=20&symbol=SOL_USDC" {
		t.Fatalf("snapshot query: %s", q)
	}
	sub := stub.messages()[0]
	if p, _ := sub["params"].([]interface{}); len(p) != 1 || p[0] != "depth.SOL_USDC" || sub["signature"] != nil {
		t.Fatalf("subscribe message: %v", sub)
	}
}

func TestWsPrivateStreams(t *testing.T) {
	exg, _ := stubServer(t, map[string]route{
		"GET /api/v1/capital": ok(`{"SOL":{"available":"1","locked":"0","staked":"0"},"USDC":{"available":"10","locked":"0","staked":"0"}}`),
	})
	stub := newWsStub(t, func(msg map[string]interface{}, send func(string, interface{})) {
		params, _ := msg["params"].([]interface{})
		if msg["method"] != "SUBSCRIBE" || len(params) != 1 {
			return
		}
		go func() {
			switch params[0] {
			case "account.orderUpdate":
				var fill map[string]interface{}
				_ = json.Unmarshal([]byte(testdata(t, "ws_order_fill.json")), &fill)
				send("account.orderUpdate", fill)
			case "account.balanceUpdate":
				send("account.balanceUpdate", map[string]interface{}{"e": "balanceUpdate", "E": 1, "a": "USDC", "A": "7", "L": "3", "S": "0", "T": 1500000})
			case "account.positionUpdate":
				var pos map[string]interface{}
				_ = json.Unmarshal([]byte(testdata(t, "ws_position.json")), &pos)
				send("account.positionUpdate", pos)
			}
		}()
	})
	exg.Hosts.Prod[HostWs] = stub.URL
	defer exg.Close()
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
	select {
	case tr := <-trades:
		if tr.ID != "9001" || tr.Amount != 0.4 {
			t.Fatalf("trade: %+v", tr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no trade")
	}
	// first the REST snapshot, then the merged push (USDC changed, SOL kept)
	var bal *banexg.Balances
	for deadline := time.After(10 * time.Second); bal == nil || bal.Free["USDC"] != 7; {
		select {
		case bal = <-bals:
		case <-deadline:
			t.Fatalf("no balance push: %+v", bal)
		}
	}
	if bal.Used["USDC"] != 3 || bal.Total["USDC"] != 10 || bal.Free["SOL"] != 1 {
		t.Fatalf("balance: %+v", bal)
	}
	select {
	case ps := <-poss:
		if len(ps) != 1 || ps[0].Symbol != "SOL/USDC:USDC" || ps[0].Contracts != 0.5 {
			t.Fatalf("positions: %+v", ps)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no position")
	}
	// every private subscription carries [api key, signature of "instruction=subscribe&timestamp=..&window=..", timestamp, window]
	checked := 0
	for _, msg := range stub.messages() {
		sig, _ := msg["signature"].([]interface{})
		if len(sig) != 4 {
			continue
		}
		pub, _ := base64.StdEncoding.DecodeString(sig[0].(string))
		raw, _ := base64.StdEncoding.DecodeString(sig[1].(string))
		ts, _ := strconv.ParseInt(sig[2].(string), 10, 64)
		payload := "instruction=subscribe&timestamp=" + sig[2].(string) + "&window=" + sig[3].(string)
		if sig[0] != testPub || !ed25519.Verify(pub, []byte(payload), raw) || ts < time.Now().UnixMilli()-60000 || sig[3] != "5000" {
			t.Fatalf("bad subscribe signature %v", sig)
		}
		checked++
	}
	if checked != 3 {
		t.Fatalf("signed subscriptions: %d of %v", checked, stub.messages())
	}
}
