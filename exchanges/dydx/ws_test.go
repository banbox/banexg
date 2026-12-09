package dydx

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
)

type wsHarness struct {
	t      *testing.T
	exg    *Dydx
	client *banexg.WsClient
}

func newWsHarness(t *testing.T) *wsHarness {
	exg := newTestExg(t, newFakeNode(t), nil)
	return &wsHarness{t: t, exg: exg, client: &banexg.WsClient{Exg: exg.Exchange, URL: "wss://test", AccName: "default"}}
}

func chanOf[T any](h *wsHarness, name string) chan T {
	return banexg.GetWsOutChan(h.exg.Exchange, h.client.Prefix(name), func(n int) chan T { return make(chan T, n) }, nil)
}

func (h *wsHarness) feed(text string) {
	makeHandleWsMsg(h.exg)(h.client, &banexg.WsMsg{Text: text})
}

func recv[T any](t *testing.T, ch chan T) T {
	t.Helper()
	return banexgtest.Recv(t, ch, 2*time.Second)
}

func none[T any](t *testing.T, ch chan T) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("unexpected message %v", v)
	case <-time.After(50 * time.Millisecond):
	}
}

// levels reads a side under its lock.
func levels(s *banexg.OdBookSide) ([]float64, []float64) {
	s.Lock.Lock()
	defer s.Lock.Unlock()
	return append([]float64(nil), s.Price...), append([]float64(nil), s.Size...)
}

func eq(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestWsBook(t *testing.T) {
	h := newWsHarness(t)
	books := chanOf[*banexg.OrderBook](h, "book")
	check := func(step string, bids, bsz, asks, asz []float64) *banexg.OrderBook {
		t.Helper()
		ob := recv(t, books)
		bp, bs := levels(ob.Bids)
		ap, as := levels(ob.Asks)
		if !eq(bp, bids) || !eq(bs, bsz) || !eq(ap, asks) || !eq(as, asz) {
			t.Fatalf("%s: bids %v/%v asks %v/%v", step, bp, bs, ap, as)
		}
		return ob
	}
	// an update before the snapshot is ignored
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":1,"contents":{"bids":[["100","1"]]}}`)
	none(t, books)
	h.feed(`{"type":"subscribed","channel":"v4_orderbook","id":"BTC-USD","message_id":2,"contents":{"bids":[{"price":"100","size":"1"},{"price":"99","size":"2"},{"price":"98","size":"3"}],"asks":[{"price":"101","size":"1"},{"price":"102","size":"2"}]}}`)
	first := check("snapshot", []float64{100, 99, 98}, []float64{1, 2, 3}, []float64{101, 102}, []float64{1, 2})
	if first.Symbol != "BTC/USDC:USDC" {
		t.Fatal(first.Symbol)
	}
	// stale or duplicated message ids are dropped
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":2,"contents":{"bids":[["100","9"]]}}`)
	none(t, books)
	// update, removal and a new level; sizes are replaced, not added
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":3,"contents":{"bids":[["100","5"],["98","0"],["97","1"]],"asks":[["102","0"]]}}`)
	ob := check("update", []float64{100, 99, 97}, []float64{5, 2, 1}, []float64{101}, []float64{1})
	if ob != first {
		t.Fatal("the same book object must be updated and re-pushed")
	}
	// batched messages apply in order
	h.feed(`{"type":"channel_batch_data","channel":"v4_orderbook","id":"BTC-USD","message_id":4,"contents":[{"bids":[["96","1"]]},{"bids":[["96","0"]],"asks":[["103","1"]]}]}`)
	check("batch", []float64{100, 99, 97}, []float64{5, 2, 1}, []float64{101, 103}, []float64{1, 1})
	// crossed: a bid at 101.5 removes the asks at or below it; an ask at 99.5 removes the bids at or above it
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":5,"contents":{"bids":[["101.5","2"]]}}`)
	check("bid crosses", []float64{101.5, 100, 99, 97}, []float64{2, 5, 2, 1}, []float64{103}, []float64{1})
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":6,"contents":{"asks":[["99.5","1"]]}}`)
	check("ask crosses", []float64{99, 97}, []float64{2, 1}, []float64{99.5, 103}, []float64{1, 1})
	// offsets: an older update of a level (lower offset) is skipped, also after the level was removed
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":7,"contents":{"bids":[["98","4","20"]]}}`)
	check("offset 20", []float64{99, 98, 97}, []float64{2, 4, 1}, []float64{99.5, 103}, []float64{1, 1})
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":8,"contents":{"bids":[["98","0","25"]]}}`)
	check("offset 25 removes", []float64{99, 97}, []float64{2, 1}, []float64{99.5, 103}, []float64{1, 1})
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":9,"contents":{"bids":[["98","7","22"]]}}`)
	check("stale offset 22 ignored", []float64{99, 97}, []float64{2, 1}, []float64{99.5, 103}, []float64{1, 1})
	// resubscribing resets everything (message ids restart, offsets are forgotten)
	h.feed(`{"type":"subscribed","channel":"v4_orderbook","id":"BTC-USD","message_id":1,"contents":{"bids":[{"price":"50","size":"1"}],"asks":[{"price":"51","size":"1"}]}}`)
	check("resubscribe", []float64{50}, []float64{1}, []float64{51}, []float64{1})
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":2,"contents":{"bids":[["49","7","1"]]}}`)
	check("after reset", []float64{50, 49}, []float64{1, 7}, []float64{51}, []float64{1})
}

func TestWsBookDepthLimit(t *testing.T) {
	// the client of a test has no recorded limit: the default depth applies to the pushed book, deeper levels stay tracked
	h := newWsHarness(t)
	books := chanOf[*banexg.OrderBook](h, "book")
	var bids, asks []string
	for i := 0; i < 150; i++ {
		bids = append(bids, fmt.Sprintf(`{"price":"%d","size":"1"}`, 1000-i))
		asks = append(asks, fmt.Sprintf(`{"price":"%d","size":"1"}`, 1001+i))
	}
	h.feed(`{"type":"subscribed","channel":"v4_orderbook","id":"BTC-USD","message_id":1,"contents":{"bids":[` + strings.Join(bids, ",") + `],"asks":[` + strings.Join(asks, ",") + `]}}`)
	ob := recv(t, books)
	bp, _ := levels(ob.Bids)
	if len(bp) != defBookDepth || bp[0] != 1000 || bp[defBookDepth-1] != 1000-defBookDepth+1 {
		t.Fatalf("depth: %d %v", len(bp), bp[:2])
	}
	h.feed(`{"type":"channel_data","channel":"v4_orderbook","id":"BTC-USD","message_id":2,"contents":{"bids":[["1000","0"]]}}`)
	ob = recv(t, books)
	if bp, _ = levels(ob.Bids); len(bp) != defBookDepth || bp[0] != 999 || bp[defBookDepth-1] != 1000-defBookDepth {
		t.Fatalf("promotion: %d %v", len(bp), bp[len(bp)-2:])
	}
}

func TestWsTradesCandlesAccount(t *testing.T) {
	h := newWsHarness(t)
	trades := chanOf[*banexg.Trade](h, "trades")
	candles := chanOf[*banexg.PairTFKline](h, "ohlcv")
	mine := chanOf[*banexg.MyTrade](h, "mytrades")
	poss := chanOf[[]*banexg.Position](h, "positions")
	h.feed(`{"type":"subscribed","channel":"v4_trades","id":"BTC-USD","message_id":1,"contents":{"trades":[{"id":"x","side":"BUY","size":"1","price":"1","createdAt":"2026-12-08T06:09:17.137Z"}]}}`)
	none(t, trades)
	h.feed(`{"type":"channel_data","channel":"v4_trades","id":"BTC-USD","message_id":2,"contents":{"trades":[{"id":"06fa","side":"SELL","size":"0.0002","price":"47512","type":"LIMIT","createdAt":"2026-12-08T06:09:17.137Z"},{"id":"06fb","side":"BUY","size":"2","price":"47513","createdAt":"2026-12-08T06:09:18.000Z"}]}}`)
	a, b := recv(t, trades), recv(t, trades)
	if a.ID != "06fa" || a.Side != banexg.OdSideSell || a.Amount != 0.0002 || a.Price != 47512 || a.Symbol != "BTC/USDC:USDC" || a.Timestamp != parseTime("2026-12-08T06:09:17.137Z") ||
		b.Side != banexg.OdSideBuy || b.Cost != 2*47513 {
		t.Fatalf("trades %+v %+v", a, b)
	}
	h.feed(`{"type":"channel_data","channel":"v4_candles","id":"BTC-USD/1MIN","message_id":3,"contents":{"startedAt":"2026-12-08T06:09:00.000Z","ticker":"BTC-USD","resolution":"1MIN","low":"1","high":"3","open":"2","close":"2.5","baseTokenVolume":"4","usdVolume":"8","trades":5}}`)
	c := recv(t, candles)
	if c.Symbol != "BTC/USDC:USDC" || c.TimeFrame != "1m" || c.Time != parseTime("2026-12-08T06:09:00.000Z") || c.High != 3 || c.Volume != 4 {
		t.Fatalf("candle %+v", c)
	}
	// subaccount feed: partial fills accumulate per order, positions are pushed together
	h.feed(`{"type":"channel_data","channel":"v4_subaccounts","id":"dydx1x/0","message_id":4,"contents":{"fills":[{"id":"f1","side":"BUY","liquidity":"TAKER","type":"LIMIT","market":"BTC-USD","marketType":"PERPETUAL","price":"47000","size":"0.01","fee":"0.1","createdAt":"2026-12-08T06:10:00.000Z","orderId":"o1"}],"perpetualPositions":[{"market":"BTC-USD","status":"OPEN","side":"LONG","size":"0.01","entryPrice":"47000","unrealizedPnl":"0"}]}}`)
	m1 := recv(t, mine)
	if m1.ID != "f1" || m1.Symbol != "BTC/USDC:USDC" || m1.Amount != 0.01 || m1.Filled != 0.01 || m1.Order != "o1" || m1.Fee.Cost != 0.1 {
		t.Fatalf("my trade %+v", m1)
	}
	if ps := recv(t, poss); len(ps) != 1 || ps[0].Symbol != "BTC/USDC:USDC" || ps[0].Contracts != 0.01 || ps[0].Side != banexg.PosSideLong {
		t.Fatalf("positions %+v", ps)
	}
	h.feed(`{"type":"channel_data","channel":"v4_subaccounts","id":"dydx1x/0","message_id":5,"contents":{"fills":[{"id":"f2","side":"BUY","liquidity":"MAKER","market":"BTC-USD","price":"47000","size":"0.02","fee":"-0.05","createdAt":"2026-12-08T06:10:01.000Z","orderId":"o1"}],"perpetualPositions":[{"market":"BTC-USD","status":"CLOSED","side":"LONG","size":"0"}]}}`)
	if m2 := recv(t, mine); m2.Filled != 0.03 || !m2.Maker {
		t.Fatalf("second fill %+v", m2)
	}
	if ps := recv(t, poss); len(ps) != 1 || ps[0].Contracts != 0 {
		t.Fatalf("closed position %+v", ps)
	}
}
