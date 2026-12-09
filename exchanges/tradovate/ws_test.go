package tradovate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

const quoteEvent = `a[{"e":"md","d":{"quotes":[{"timestamp":"2026-12-08T15:00:00.000Z","contractId":111,"entries":{` +
	`"Bid":{"price":5000.25,"size":7},"Offer":{"price":5000.5,"size":9},"Trade":{"price":5000.25,"size":2},` +
	`"TotalTradeVolume":{"size":1200},"OpenInterest":{"size":88000},"OpeningPrice":{"price":4990},"HighPrice":{"price":5010},` +
	`"LowPrice":{"price":4980},"SettlementPrice":{"price":4995}}}]}}]`

const domEvent = `a[{"e":"md","d":{"doms":[{"contractId":111,"timestamp":"2026-12-08T15:00:00.000Z",` +
	`"bids":[{"price":5000,"size":3},{"price":5000.25,"size":5},{"price":4999.75,"size":0}],` +
	`"offers":[{"price":5000.75,"size":6},{"price":5000.5,"size":4}]}]}}]`

func answerAndPush(frames ...string) func(id, body string) []string {
	return func(id, body string) []string {
		return append([]string{okFrame(id, "")}, frames...)
	}
}

func TestConnectionAuth(t *testing.T) {
	f := newFake(t)
	f.md.routes["md/subscribeQuote"] = answerAndPush(quoteEvent)
	exg := newExg(t, f, nil)
	exg.tm.beat = 30 * time.Millisecond
	if _, err := exg.FetchTicker("ES2612", nil); err != nil {
		t.Fatal(err)
	}
	// the market data socket authorizes with the market data token
	if b := f.md.requests("authorize"); len(b) != 1 || !strings.HasSuffix(b[0], "|md1") {
		t.Fatalf("%v", b)
	}
	wait(t, func() bool { f.md.mu.Lock(); defer f.md.mu.Unlock(); return f.md.hb > 1 })
}

func TestFetchTicker(t *testing.T) {
	f := newFake(t)
	f.md.routes["md/subscribeQuote"] = answerAndPush(quoteEvent)
	exg := newExg(t, f, nil)
	tk, err := exg.FetchTicker("ES2612", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Symbol != "ES2612" || tk.Bid != 5000.25 || tk.BidVolume != 7 || tk.Ask != 5000.5 || tk.AskVolume != 9 || tk.Last != 5000.25 ||
		tk.Open != 4990 || tk.High != 5010 || tk.Low != 4980 || tk.Settle != 4995 || tk.OpenInterest != 88000 || tk.BaseVolume != 1200 || tk.TimeStamp == 0 {
		t.Fatalf("%+v", tk)
	}
	if b := f.md.body(t, "md/subscribeQuote", 0); b["symbol"] != 111.0 {
		t.Fatalf("%v", b)
	}
	// the temporary subscription is removed again
	wait(t, func() bool { return len(f.md.requests("md/unsubscribeQuote")) == 1 })
	prices, err := banexgtest.PriceMap(exg, "ES2612", nil)
	if err != nil || prices["ES2612"] != 5000.25 {
		t.Fatalf("%v %v", prices, err)
	}
	if _, err = exg.FetchTickers(nil, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("%v", err)
	}
}

func TestFetchTickerNoQuote(t *testing.T) {
	f := newFake(t) // the server accepts the subscription but never sends a quote
	exg := newExg(t, f, nil)
	exg.tm.quote = 100 * time.Millisecond
	if _, err := exg.FetchTicker("ES2612", nil); err == nil || err.Code != errs.CodeMarketUnavailable {
		t.Fatalf("%v", err)
	}
}

func TestFetchOrderBook(t *testing.T) {
	f := newFake(t)
	f.md.routes["md/subscribeDOM"] = answerAndPush(domEvent)
	exg := newExg(t, f, nil)
	ob, err := exg.FetchOrderBook("ES2612", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ob.Symbol != "ES2612" || len(ob.Bids.Price) != 2 || ob.Bids.Price[0] != 5000.25 || ob.Bids.Size[0] != 5 ||
		len(ob.Asks.Price) != 2 || ob.Asks.Price[0] != 5000.5 || ob.Asks.Price[1] != 5000.75 {
		t.Fatalf("%+v %+v %+v", ob, ob.Bids, ob.Asks)
	}
	if ob, _ = exg.FetchOrderBook("ES2612", 1, nil); len(ob.Bids.Price) != 1 || len(ob.Asks.Price) != 1 {
		t.Fatalf("%+v", ob)
	}
}

const (
	histBars = `a[{"e":"chart","d":{"charts":[{"id":77,"s":"chart","td":20261208,"bars":[` +
		`{"timestamp":"2026-12-08T14:00:00.000Z","open":5000,"high":5005,"low":4999,"close":5002,"upVolume":10,"downVolume":5},` +
		`{"timestamp":"2026-12-08T14:15:00.000Z","open":5002,"high":5008,"low":5001,"close":5007,"upVolume":4,"downVolume":6}]},` +
		`{"id":77,"eoh":true}]}}]`
)

func TestFetchOHLCV(t *testing.T) {
	f := newFake(t)
	f.md.routes["md/getChart"] = func(id, body string) []string {
		return []string{okFrame(id, `{"realtimeId":77,"historicalId":78}`), histBars}
	}
	exg := newExg(t, f, nil)
	rows, err := exg.FetchOHLCV("ES2612", "15m", 0, 100, nil)
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %v", rows, err)
	}
	if k := rows[0]; k.Time != 1796738400000 || k.Open != 5000 || k.High != 5005 || k.Low != 4999 || k.Close != 5002 || k.Volume != 15 {
		t.Fatalf("%+v", k)
	}
	b := f.md.body(t, "md/getChart", 0)
	desc := b["chartDescription"].(map[string]interface{})
	if b["symbol"] != 111.0 || desc["underlyingType"] != "MinuteBar" || desc["elementSize"] != 15.0 ||
		b["timeRange"].(map[string]interface{})["asMuchAsElements"] != 100.0 {
		t.Fatalf("%v", b)
	}
	wait(t, func() bool { return len(f.md.requests("md/cancelChart")) == 1 })
	if c := f.md.body(t, "md/cancelChart", 0); c["subscriptionId"] != 77.0 {
		t.Fatalf("%v", c)
	}
	// limit keeps the newest bars; since asks for a window
	if rows, _ = exg.FetchOHLCV("ES2612", "15m", 0, 1, nil); len(rows) != 1 || rows[0].Close != 5007 {
		t.Fatalf("%v", rows)
	}
	if rows, err = exg.FetchOHLCV("ES2612", "1d", 1796738400000+1, 10, nil); err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	tr := f.md.body(t, "md/getChart", 2)["timeRange"].(map[string]interface{})
	if tr["asFarAsTimestamp"] != "2026-12-08T14:00:00.001Z" || tr["closestTimestamp"] == nil {
		t.Fatalf("%v", tr)
	}
	if _, err = exg.FetchOHLCV("ES2612", "7m", 0, 1, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("%v", err)
	}
}

func TestWatchOrderBooks(t *testing.T) {
	f := newFake(t)
	f.md.routes["md/subscribeDOM"] = answerAndPush(domEvent)
	exg := newExg(t, f, nil)
	ch, err := exg.WatchOrderBooks([]string{"ES2612"}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	ob := recv(t, ch)
	if ob.Symbol != "ES2612" || len(ob.Bids.Price) != 1 || ob.Bids.Price[0] != 5000.25 || ob.Asks.Price[0] != 5000.5 {
		t.Fatalf("%+v", ob)
	}
	// a later snapshot is a new object: earlier ones stay intact for their readers
	f.md.send(strings.Replace(domEvent, `"price":5000.25,"size":5`, `"price":5000.25,"size":8`, 1))
	if ob2 := recv(t, ch); ob2 == ob || ob2.Bids.Size[0] != 8 || ob.Bids.Size[0] != 5 {
		t.Fatalf("%+v %+v", ob, ob2)
	}
	if err = exg.UnWatchOrderBooks([]string{"ES2612"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.md.requests("md/unsubscribeDOM")) != 1 {
		t.Fatal("DOM must be unsubscribed")
	}
}

func TestWatchOHLCVs(t *testing.T) {
	f := newFake(t)
	f.md.routes["md/getChart"] = func(id, body string) []string {
		return []string{okFrame(id, `{"realtimeId":88}`),
			`a[{"e":"chart","d":{"charts":[{"id":88,"bars":[{"timestamp":"2026-12-08T14:15:00.000Z","open":1,"high":2,"low":0.5,"close":1.5,"upVolume":1,"downVolume":1}]}]}}]`}
	}
	exg := newExg(t, f, nil)
	ch, err := exg.WatchOHLCVs([][2]string{{"ES2612", "15m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if k := recv(t, ch); k.Symbol != "ES2612" || k.TimeFrame != "15m" || k.Close != 1.5 || k.Volume != 2 {
		t.Fatalf("%+v", k)
	}
	f.md.send(`a[{"e":"chart","d":{"charts":[{"id":88,"bars":[{"timestamp":"2026-12-08T14:15:00.000Z","open":1,"high":3,"low":0.5,"close":2.5,"upVolume":2,"downVolume":1}]}]}}]`)
	if k := recv(t, ch); k.Close != 2.5 || k.High != 3 {
		t.Fatalf("%+v", k)
	}
	if b := f.md.body(t, "md/getChart", 0); b["timeRange"].(map[string]interface{})["asMuchAsElements"] != 1.0 {
		t.Fatalf("%v", b)
	}
	if err = exg.UnWatchOHLCVs([][2]string{{"ES2612", "15m"}}, nil); err != nil {
		t.Fatal(err)
	}
	if c := f.md.body(t, "md/cancelChart", 0); c["subscriptionId"] != 88.0 {
		t.Fatalf("%v", c)
	}
}

func TestWatchMyTrades(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	ch, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := f.user.requests("authorize"); len(b) != 1 || !strings.HasSuffix(b[0], "|tok1") {
		t.Fatalf("%v", b)
	}
	sync := f.user.body(t, "user/syncrequest", 0)
	if sync["splitResponses"] != false || sync["accounts"].([]interface{})[0] != 5.0 || len(sync["entityTypes"].([]interface{})) != 4 {
		t.Fatalf("%v", sync)
	}
	fill := func(id int, qty, price float64, active bool) string {
		return strings.NewReplacer("ID", itoa(id), "QTY", ftoa(qty), "PX", ftoa(price), "ACT", map[bool]string{true: "true", false: "false"}[active]).
			Replace(`a[{"e":"props","d":{"entityType":"fill","eventType":"Created","entity":{"id":ID,"orderId":900,"contractId":111,` +
				`"timestamp":"2026-12-08T10:05:00.000Z","action":"Buy","qty":QTY,"price":PX,"active":ACT}}}]`)
	}
	f.user.send(`a[{"e":"props","d":{"entityType":"order","eventType":"Created","entity":{"id":900,"accountId":5,"contractId":111,"action":"Buy","clOrdId":"c1","ordStatus":"Working"}}}]`)
	f.user.send(fill(70, 1, 5001, true)) // in the sync snapshot: already known
	f.user.send(fill(80, 1, 5000, true))
	f.user.send(fill(80, 1, 5000, true)) // duplicate delivery
	f.user.send(fill(81, 3, 5002, true))
	f.user.send(fill(82, 1, 5002, false)) // inactive (busted) fills are ignored
	m1 := recv(t, ch)
	if m1.ID != "80" || m1.Symbol != "ES2612" || m1.Side != banexg.OdSideBuy || m1.Amount != 1 || m1.Cost != 5000 || m1.Order != "900" ||
		m1.ClientID != "c1" || m1.Filled != 1 {
		t.Fatalf("%+v", m1)
	}
	m2 := recv(t, ch)
	if m2.ID != "81" || m2.Filled != 4 || m2.Average != (5000+3*5002)/4.0 {
		t.Fatalf("%+v", m2)
	}
	select {
	case m := <-ch:
		t.Fatalf("unexpected extra trade %+v", m)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestWatchBalancePositions(t *testing.T) {
	f := newFake(t)
	exg := newExg(t, f, nil)
	bch, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := recv(t, bch); b.Total["USD"] != 50250.5 {
		t.Fatalf("%+v", b)
	}
	pch, err := exg.WatchPositions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := recv(t, pch); len(p) != 1 || p[0].Contracts != 3 {
		t.Fatalf("%+v", p)
	}
	// changes close together coalesce into one refresh
	n := len(f.requests("POST", "cashBalance/getcashbalancesnapshot"))
	for range 5 {
		f.user.send(`a[{"e":"props","d":{"entityType":"cashBalance","eventType":"Updated","entity":{"id":1,"accountId":5}}}]`)
	}
	recv(t, bch)
	time.Sleep(300 * time.Millisecond)
	if got := len(f.requests("POST", "cashBalance/getcashbalancesnapshot")) - n; got > 3 {
		t.Fatalf("refreshes not coalesced: %d", got)
	}
}

func TestReconnectRestoresSubscriptions(t *testing.T) {
	f := newFake(t)
	f.md.routes["md/subscribeDOM"] = answerAndPush()
	exg := newExg(t, f, nil)
	ch, err := exg.WatchOrderBooks([]string{"ES2612"}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.md.closeConn()
	wait(t, func() bool { return len(f.md.requests("md/subscribeDOM")) == 2 })
	f.md.send(domEvent)
	if ob := recv(t, ch); ob.Symbol != "ES2612" {
		t.Fatalf("%+v", ob)
	}
	if len(f.md.requests("authorize")) != 2 {
		t.Fatal("the reconnect must authorize again")
	}
}

func TestAuthorizeRejected(t *testing.T) {
	f := newFake(t)
	f.md.routes["authorize"] = func(id, body string) []string { return []string{`a[{"s":401,"i":` + id + `,"d":"Access is denied"}]`} }
	exg := newExg(t, f, nil)
	if _, err := exg.FetchTicker("ES2612", nil); err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("%v", err)
	}
}

func TestWsPenalty(t *testing.T) {
	f := newFake(t)
	f.md.routes["md/subscribeQuote"] = func(id, body string) []string {
		if !strings.Contains(body, "p-ticket") {
			return []string{okFrame(id, `{"p-ticket":"W1","p-time":0.01,"p-captcha":false}`)}
		}
		return []string{okFrame(id, ""), quoteEvent}
	}
	exg := newExg(t, f, nil)
	if _, err := exg.FetchTicker("ES2612", nil); err != nil {
		t.Fatal(err)
	}
	if b := f.md.body(t, "md/subscribeQuote", 1); b["p-ticket"] != "W1" || b["symbol"] != 111.0 {
		t.Fatalf("%v", b)
	}
}

func TestDumpReplay(t *testing.T) {
	f := newFake(t)
	f.md.routes["md/subscribeDOM"] = answerAndPush()
	exg := newExg(t, f, nil)
	path := filepath.Join(t.TempDir(), "ws.dump")
	if err := exg.SetDump(path); err != nil {
		t.Fatal(err)
	}
	ch, err := exg.WatchOrderBooks([]string{"ES2612"}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.md.send(domEvent)
	recv(t, ch)
	time.Sleep(100 * time.Millisecond)
	if err = exg.SetDump(""); err != nil {
		t.Fatal(err)
	}
	if st, e := os.Stat(path); e != nil || st.Size() == 0 {
		t.Fatalf("dump file: %v", e)
	}
	// replay into a fresh exchange: no network, the markets come from the (still running) fake
	rex := newExg(t, f, nil)
	if _, err = rex.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	var got chan *banexg.OrderBook
	rex.SetOnWsChan(func(key string, out interface{}) {
		if c, ok := out.(chan *banexg.OrderBook); ok {
			got = c
		}
	})
	if err = rex.SetReplay(path); err != nil {
		t.Fatal(err)
	}
	if err = rex.ReplayAll(); err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("replay did not create the book channel")
	}
	if ob := recv(t, got); ob.Symbol != "ES2612" || ob.Bids.Price[0] != 5000.25 {
		t.Fatalf("%+v", ob)
	}
	if n := len(f.md.requests("md/subscribeDOM")); n != 1 {
		t.Fatalf("replay must not touch the network, %d subscriptions", n)
	}
}
