package grvt

import (
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
)

const sym = "BTC/USDT:USDT"

func feed(stream, selector, body string) []byte {
	return []byte(`{"stream":"` + stream + `","selector":"` + selector + `","sequence_number":"1","feed":` + body + `}`)
}

func recv[T any](t *testing.T, ch chan T) T {
	t.Helper()
	return banexgtest.Recv(t, ch)
}

func TestWsPublicStreams(t *testing.T) {
	exg, s := newStub(t, false)
	books, err := exg.WatchOrderBooks([]string{sym}, 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	sub := s.expectSub("subscribe", StreamBook)
	if len(sub.Sels) != 1 || sub.Sels[0] != "BTC_USDT_Perp@500-10" || sub.Server != "market" {
		t.Fatalf("book subscription %+v", sub)
	}
	if h := <-s.wsHeader; h.Get("Cookie") != "" || h.Get("X-Grvt-Account-Id") != "" {
		t.Fatalf("public stream must not carry the session: %v", h)
	}
	s.wsPush["market"] <- []byte(`{"jsonrpc":"2.0","result":{"stream":"v1.book.s","subs":["BTC_USDT_Perp@500-10"]},"id":1}`) // ack: ignored
	s.wsPush["market"] <- feed(StreamBook, "BTC_USDT_Perp", `{"event_time":"1796706842050000000","instrument":"BTC_USDT_Perp",
		"bids":[{"price":"100.5","size":"2","num_orders":1},{"price":"100.4","size":"3","num_orders":2}],"asks":[{"price":"100.6","size":"1.5","num_orders":1}]}`)
	ob := recv(t, books)
	if ob.Symbol != sym || ob.TimeStamp != 1796706842050 || len(ob.Bids.Price) != 2 || ob.Bids.Price[0] != 100.5 || ob.Asks.Size[0] != 1.5 {
		t.Fatalf("ws book %+v", ob)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{sym, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sub = s.expectSub("subscribe", StreamCandle); sub.Sels[0] != "BTC_USDT_Perp@CI_1_M-TRADE" {
		t.Fatalf("candle subscription %+v", sub)
	}
	s.wsPush["market"] <- feed(StreamCandle, "BTC_USDT_Perp", `{"open_time":"1796707320000000000","close_time":"1796707380000000000","open":"1","close":"2","high":"3","low":"0.5","volume_b":"10","volume_q":"20","trades":7,"instrument":"BTC_USDT_Perp"}`)
	k := recv(t, candles)
	if k.Symbol != sym || k.TimeFrame != "1m" || k.Time != 1796707320000 || k.Close != 2 || k.TradeNum != 7 {
		t.Fatalf("ws candle %+v", k)
	}
	trades, err := exg.WatchTrades([]string{sym}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sub = s.expectSub("subscribe", StreamTrade); sub.Sels[0] != "BTC_USDT_Perp@50" {
		t.Fatalf("trade subscription %+v", sub)
	}
	s.wsPush["market"] <- feed(StreamTrade, "BTC_USDT_Perp", `{"event_time":"1796706667940519813","instrument":"BTC_USDT_Perp","is_taker_buyer":false,"size":"3.2","price":"47223.7","trade_id":"234328651-1"}`)
	tr := recv(t, trades)
	if tr.ID != "234328651-1" || tr.Side != banexg.OdSideSell || tr.Amount != 3.2 || tr.Price != 47223.7 || tr.Timestamp != 1796706667940 || tr.Symbol != sym {
		t.Fatalf("ws trade %+v", tr)
	}
	// a second interval of the same instrument would replace the first on the server: refused
	if _, err = exg.WatchOHLCVs([][2]string{{sym, "5m"}, {sym, "1h"}}, nil); err == nil {
		t.Fatal("two intervals of one instrument in one call must be refused")
	}
	if err = exg.UnWatchOrderBooks([]string{sym}, nil); err != nil {
		t.Fatal(err)
	}
	if sub = s.expectSub("unsubscribe", StreamBook); sub.Sels[0] != "BTC_USDT_Perp@500-10" {
		t.Fatalf("unsubscribe %+v", sub)
	}
}

func TestWsPrivateStreamsAndReconnect(t *testing.T) {
	exg, s := newStub(t, false)
	fills, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	if sub := s.expectSub("subscribe", StreamFill); sub.Server != "trades" || sub.Sels[0] != vecSub {
		t.Fatalf("fill subscription %+v", sub)
	}
	if h := <-s.wsHeader; h.Get("Cookie") != "gravity=tok1" || h.Get("X-Grvt-Account-Id") != "acct-9" {
		t.Fatalf("private handshake headers %v", h)
	}
	positions, err := exg.WatchPositions(nil)
	if err != nil {
		t.Fatal(err)
	}
	s.expectSub("subscribe", StreamPosition)
	s.wsPush["trades"] <- feed(StreamFill, vecSub, fillJSON)
	f := recv(t, fills)
	if f.ID != "234328651-1" || f.Side != "buy" || !f.Maker || f.Amount != 0.2 || f.Symbol != sym || f.Fee.Cost != -0.094 {
		t.Fatalf("ws fill %+v", f)
	}
	s.wsPush["trades"] <- feed(StreamPosition, vecSub, positionJSON)
	pos := recv(t, positions)
	if len(pos) != 1 || pos[0].Side != banexg.PosSideShort || pos[0].Contracts != 0.4 || pos[0].Symbol != sym {
		t.Fatalf("ws position %+v", pos)
	}
	s.wsPush["trades"] <- feed(StreamPosition, vecSub, `{"event_time":"1796706845000000000","instrument":"BTC_USDT_Perp","size":"0","notional":"0"}`)
	if flat := recv(t, positions); len(flat) != 1 || flat[0].Contracts != 0 || flat[0].Symbol != sym {
		t.Fatalf("closed position %+v", flat)
	}
	// the server drops the connection: the adapter reconnects with a fresh handshake and restores both subscriptions
	s.wsDrop["trades"] <- struct{}{}
	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case sub := <-s.wsSubs:
			got[sub.Stream] = sub.Method == "subscribe" && sub.Sels[0] == vecSub
		case <-time.After(15 * time.Second):
			t.Fatalf("no resubscribe after reconnect: %v", got)
		}
	}
	if !got[StreamFill] || !got[StreamPosition] {
		t.Fatalf("resubscribed %v", got)
	}
	if h := <-s.wsHeader; h.Get("Cookie") == "" {
		t.Fatalf("reconnect without session: %v", h)
	}
	s.wsPush["trades"] <- feed(StreamFill, vecSub, fillJSON)
	if f = recv(t, fills); f.ID != "234328651-1" {
		t.Fatalf("fill after reconnect %+v", f)
	}
}
