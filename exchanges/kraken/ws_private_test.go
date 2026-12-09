package kraken

import (
	"encoding/json"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

const wsChallenge = "226aee50-88fc-4618-a42a-34f7709570b2"

// newFutWs starts a fake futures websocket that answers a challenge request with wsChallenge.
func newFutWs(t *testing.T) *banexgtest.WsStub {
	return banexgtest.NewWs(t, func(c *banexgtest.WsConn, msg []byte) {
		var m map[string]interface{}
		if json.Unmarshal(msg, &m) == nil && m["event"] == "challenge" {
			_ = c.Text(`{"event":"challenge","message":"` + wsChallenge + `"}`)
		}
	})
}

var futAccounts = banexgtest.Routes{"GET /derivatives/api/v3/accounts": banexgtest.OK(
	`{"result":"success","accounts":{"flex":{"currencies":{"USDT":{"quantity":100.0,"available":60.0}}}}}`)}

func newFutWsExchange(t *testing.T, ws *banexgtest.WsStub) *Kraken {
	return newFutExchange(t, banexgtest.Table("", banexgtest.Reply{404, "not found"}, futAccounts), ws.URL)
}

func expectChallenge(t *testing.T, ws *banexgtest.WsStub) {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(ws.Next(t)), &m); err != nil || m["event"] != "challenge" || m["api_key"] != "fut-key" || len(m) != 2 {
		t.Fatalf("challenge request %v %v", m, err)
	}
}

// expectAuthFrames reads the challenge request and the subscribe frames of feeds, checking the signature.
func expectAuthFrames(t *testing.T, ws *banexgtest.WsStub, event string, feeds ...string) {
	t.Helper()
	signed, _ := signChallenge(testSecret, wsChallenge)
	for _, feed := range feeds {
		var m map[string]interface{}
		for m == nil || m["feed"] == wsFeedHeartbeat { // the plain heartbeat subscription is not under test
			m = nil
			if err := json.Unmarshal([]byte(ws.Next(t)), &m); err != nil {
				t.Fatal(err)
			}
		}
		if m["event"] != event || m["feed"] != feed || m["api_key"] != "fut-key" || m["original_challenge"] != wsChallenge || m["signed_challenge"] != signed {
			t.Fatalf("%s frame for %s: %v", event, feed, m)
		}
	}
}

func TestFuturesPrivateWatchMyTrades(t *testing.T) {
	ws := newFutWs(t)
	exg := newFutWsExchange(t, ws)
	out, err := exg.WatchMyTrades(map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	expectChallenge(t, ws)
	expectAuthFrames(t, ws, "subscribe", wsFeedFills, wsFeedOrders)

	// history snapshots are not fills of the stream; the open order snapshot fills the cache
	ws.Send(t, banexgtest.Fixture(t, "ws_fut_fills_snapshot.json"))
	ws.Send(t, banexgtest.Fixture(t, "ws_fut_open_orders_snapshot.json"))
	ws.Send(t, banexgtest.Fixture(t, "ws_fut_fills.json"))
	a := banexgtest.Recv(t, out)
	if a.ID != "cad76f07-814e-4dc6-8478-7867407b6bff" || a.Symbol != "BTC/USD:USD" || a.Side != "buy" || a.Amount != 0.3 || a.Price != 10937.5 ||
		a.Cost != 0.3*10937.5 || !a.Maker || a.Order != "9e30258b-5a98-4002-968a-5b0e149bcfbf" || a.ClientID != "my-cid" || a.Timestamp != 1600256910739 {
		t.Fatalf("fill 1: %+v", a.Trade)
	}
	if a.Fee == nil || a.Fee.Cost != -0.00009142857 || a.Fee.Currency != "BTC" || !a.Fee.IsMaker || a.State != banexg.OdStatusPartFilled || a.Filled != 0.3 || a.PosSide != banexg.PosSideBoth {
		t.Fatalf("fill 1 fee/state: %+v %+v", a.Fee, a)
	}
	b := banexgtest.Recv(t, out)
	if b.Maker || b.Fee.Currency != "BTC" || b.Fee.Cost != 0.00685588921 || b.State != banexg.OdStatusFilled || b.Filled != 0.5 {
		t.Fatalf("fill 2: %+v %+v", b.Fee, b)
	}

	// a placed then canceled order is pushed with its final state; the cancel delta carries only the id
	ws.Send(t, banexgtest.Fixture(t, "ws_fut_open_orders_new.json"))
	ws.Send(t, banexgtest.Fixture(t, "ws_fut_open_orders_cancel.json"))
	c := banexgtest.Recv(t, out)
	if c.Order != "59302619-41d2-4f0b-941f-7e7914760ad3" || c.State != banexg.OdStatusCanceled || c.Symbol != "BTC/USD:USD" || c.Side != "sell" || !c.ReduceOnly || c.Price != 10640 {
		t.Fatalf("canceled: %+v", c)
	}
	if exg.stream.orders["7a2f793e-26f3-4987-a938-56d296a11560"] == nil || exg.stream.orders[c.Order] != nil {
		t.Fatalf("order cache %v", exg.stream.orders)
	}

	// reconnect: a new challenge is requested and the subscriptions are sent again with it
	ws.Drop(t)
	banexgtest.WaitFor(t, func() bool { return ws.Conns() > 1 })
	expectChallenge(t, ws)
	expectAuthFrames(t, ws, "subscribe", wsFeedFills, wsFeedOrders)
}

func TestFuturesPrivateWatchPositionsAndBalance(t *testing.T) {
	ws := newFutWs(t)
	exg := newFutWsExchange(t, ws)
	args := map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear}
	pos, err := exg.WatchPositions(args)
	if err != nil {
		t.Fatal(err)
	}
	bal, err := exg.WatchBalance(args)
	if err != nil {
		t.Fatal(err)
	}
	if first := banexgtest.Recv(t, bal); first.Assets["USDT"].Total != 100 || first.Assets["USDT"].Free != 60 { // REST snapshot
		t.Fatalf("seed balance %+v", first.Assets["USDT"])
	}
	banexgtest.WaitFor(t, func() bool { return len(ws.Msgs()) >= 4 }) // challenge request, heartbeat, two subscribes
	feeds := map[string]int{}
	for _, raw := range ws.Msgs() {
		var m map[string]interface{}
		_ = json.Unmarshal([]byte(raw), &m)
		if m["event"] == "subscribe" && m["feed"] != wsFeedHeartbeat {
			feeds[m["feed"].(string)]++
			if m["signed_challenge"] == "" || m["original_challenge"] != wsChallenge {
				t.Fatalf("frame %v", m)
			}
		}
	}
	if feeds[wsFeedPositions] != 1 || feeds[wsFeedBalances] != 1 {
		t.Fatalf("subscribed feeds %v", feeds)
	}

	ws.Send(t, banexgtest.Fixture(t, "ws_fut_open_positions.json"))
	ps := banexgtest.Recv(t, pos)
	var xbt *banexg.Position
	for _, p := range ps {
		if p.Symbol == "BTC/USD:USD" {
			xbt = p
		}
	}
	if xbt == nil || xbt.Side != "short" || xbt.Contracts != 0.04 || xbt.EntryPrice != 26911.75 || xbt.MarkPrice != 29900.81124638736 ||
		xbt.UnrealizedPnl != 119.56244985549435 || xbt.LiquidationPrice != 9572.804662403718 || xbt.InitialMargin != 21.5294 || xbt.MaintMargin != 10.7647 {
		t.Fatalf("position %+v", xbt)
	}
	acc, _ := exg.GetAccount("")
	acc.LockPos.Lock()
	cached := len(acc.MarPositions[banexg.MarketLinear])
	acc.LockPos.Unlock()
	if cached != len(ps) {
		t.Fatalf("cached positions %d, pushed %d", cached, len(ps))
	}
	// a push that no longer lists a position closes it
	ws.Send(t, `{"feed":"open_positions","positions":[],"seq":6}`)
	if left := banexgtest.Recv(t, pos); len(left) != 0 {
		t.Fatalf("closed push %v", left)
	}
	acc.LockPos.Lock()
	cached = len(acc.MarPositions[banexg.MarketLinear])
	acc.LockPos.Unlock()
	if cached != 0 {
		t.Fatalf("positions left in cache: %d", cached)
	}

	ws.Send(t, banexgtest.Fixture(t, "ws_fut_balances_snapshot.json"))
	snap := banexgtest.Recv(t, bal)
	if snap.Assets["USDT"].Total != 100 || snap.Assets["USDT"].Used != 40 || snap.Assets["USD"].Free != 5000 {
		t.Fatalf("balance snapshot %+v", snap.Assets)
	}
	ws.Send(t, banexgtest.Fixture(t, "ws_fut_balances_delta.json"))
	delta := banexgtest.Recv(t, bal)
	if delta.Assets["USDT"].Total != 120 || delta.Assets["USDT"].Free != 90 || delta.Assets["USD"].Total != 5000 {
		t.Fatalf("balance delta %+v", delta.Assets)
	}
}

func TestFuturesPrivateUnsubNeedsAuth(t *testing.T) {
	exg := newFutExchange(t, nil, "")
	acc, _ := exg.GetAccount("")
	client := &banexg.WsClient{MarketType: banexg.MarketLinear, AccName: acc.Name}
	if _, err := exg.futPrivateMsgs(client, banexg.WsUnsubscribe, []string{banexg.WsKey(wsFeedFills)}); err == nil {
		t.Fatal("unsubscribe before authentication must fail")
	}
}
