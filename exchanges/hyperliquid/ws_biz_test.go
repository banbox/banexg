package hyperliquid

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestSubscriptionKeys(t *testing.T) {
	cases := map[string]map[string]interface{}{
		"l2Book:BTC":                   {"type": "l2Book", "coin": "BTC"},
		"trades:@107":                  {"type": "trades", "coin": "@107"},
		"candle:PURR/USDC:15m":         {"type": "candle", "coin": "PURR/USDC", "interval": "15m"},
		"activeAssetCtx:ETH":           {"type": "activeAssetCtx", "coin": "ETH"},
		"orderUpdates:0xabc":           {"type": "orderUpdates", "user": "0xabc"},
		"userFills:0xabc":              {"type": "userFills", "user": "0xabc"},
		"clearinghouseState:0xabc":     {"type": "clearinghouseState", "user": "0xabc"},
		"spotState:0xabc":              {"type": "spotState", "user": "0xabc"},
		"activeSpotAssetCtx:PURR/USDC": {"type": "activeSpotAssetCtx", "coin": "PURR/USDC"},
	}
	for key, want := range cases {
		got := subscription(key)
		if len(got) != len(want) {
			t.Errorf("%s: %v want %v", key, got, want)
			continue
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %v want %v", key, got, want)
			}
		}
	}
	exg := newTestExg(t, newFake(t), nil)
	keys, err := exg.coinKeys(wsL2Book, []string{"BTC/USDC:USDC", "BTC/USDC:USDC"}, nil, nil)
	if err != nil || keys[0] != "l2Book:BTC" || keys[1] != "l2Book:BTC" {
		t.Fatalf("keys %v %v", keys, err)
	}
	mk, err := exg.markKeys([]string{"BTC/USDC:USDC"}, nil)
	if err != nil || mk[0] != "activeAssetCtx:BTC" {
		t.Fatalf("mark keys %v %v", mk, err)
	}
	spot := map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}
	if mk, err = exg.markKeys([]string{"HYPE/USDC"}, spot); err != nil || mk[0] != "activeSpotAssetCtx:@107" {
		t.Fatalf("spot mark keys %v %v", mk, err)
	}
	if _, err = exg.markKeys([]string{"HYPE/USDC"}, nil); err == nil {
		t.Fatal("spot symbols need the spot market in contract mode")
	}
	ck, rf, err := exg.candleKeys([][2]string{{"ETH/USDC:USDC", "1h"}}, nil)
	if err != nil || ck[0] != "candle:ETH:1h" || rf[0] != "ETH/USDC:USDC|1h" {
		t.Fatalf("candle keys %v %v %v", ck, rf, err)
	}
	if _, _, err = exg.candleKeys([][2]string{{"ETH/USDC:USDC", "6h"}}, nil); err == nil {
		t.Fatal("6h is unsupported")
	}
	if _, err = exg.coinKeys(wsL2Book, []string{"NOPE/USDC:USDC"}, nil, nil); err == nil {
		t.Fatal("unknown symbol")
	}
}

// wsHarness feeds raw ws messages through the real message handler and reads the channel outputs.
type wsHarness struct {
	t      *testing.T
	exg    *Hyperliquid
	client *banexg.WsClient
}

func newWsHarness(t *testing.T) *wsHarness {
	exg := newTestExg(t, newFake(t), nil)
	return &wsHarness{t: t, exg: exg, client: &banexg.WsClient{Exg: exg.Exchange, URL: "wss://test", AccName: "default"}}
}

func chanOf[T any](h *wsHarness, name string) chan T {
	return banexg.GetWsOutChan(h.exg.Exchange, h.client.Prefix(name), func(n int) chan T { return make(chan T, n) }, nil)
}

func (h *wsHarness) feed(text string) {
	makeHandleWsMsg(h.exg)(h.client, &banexg.WsMsg{Text: text})
}

func next[T any](t *testing.T, ch chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	default:
		t.Fatal("expected a ws output")
		panic("unreachable")
	}
}

func empty[T any](t *testing.T, ch chan T) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("unexpected ws output %+v", v)
	default:
	}
}

func TestWsPublicChannels(t *testing.T) {
	h := newWsHarness(t)
	books, trades, klines, marks := chanOf[*banexg.OrderBook](h, wsL2Book), chanOf[*banexg.Trade](h, wsTrades),
		chanOf[*banexg.PairTFKline](h, wsCandle), chanOf[map[string]float64](h, "markPrice")
	h.feed(`{"channel":"subscriptionResponse","data":{"method":"subscribe","subscription":{"type":"l2Book","coin":"BTC"}}}`)
	h.feed(`{"channel":"pong"}`)
	h.feed(`{"channel":"l2Book","data":{"coin":"BTC","time":1700000000000,"levels":[[{"px":"60000.0","sz":"1.5","n":2},{"px":"59999.0","sz":"2.5","n":1},{"px":"59998.0","sz":"3","n":1}],[{"px":"60001.0","sz":"0.5","n":1},{"px":"60002.0","sz":"1","n":3}]]}}`)
	b := next(t, books)
	if b.Symbol != "BTC/USDC:USDC" || b.TimeStamp != 1700000000000 || len(b.Bids.Price) != 3 || b.Bids.Price[0] != 60000 || b.Asks.Price[0] != 60001 || b.Asks.Size[1] != 1 {
		t.Fatalf("book %+v %+v", b, b.Bids)
	}
	h.feed(`{"channel":"trades","data":[{"coin":"ETH","side":"B","px":"3000.5","sz":"0.2","time":1700000000500,"hash":"0x1","tid":42},{"coin":"@107","side":"A","px":"21.5","sz":"3","time":1700000000600,"hash":"0x2","tid":43}]}`)
	tr := next(t, trades)
	tr2 := next(t, trades)
	if tr.Symbol != "ETH/USDC:USDC" || tr.Side != "buy" || tr.Price != 3000.5 || tr.Amount != 0.2 || tr.ID != "42" || tr.Cost != 3000.5*0.2 || tr2.Symbol != "HYPE/USDC" || tr2.Side != "sell" {
		t.Fatalf("trades %+v %+v", tr, tr2)
	}
	h.feed(`{"channel":"candle","data":{"t":1700000000000,"T":1700000059999,"s":"BTC","i":"1m","o":"1","c":"2","h":"3","l":"0.5","v":"10","n":7}}`)
	k := next(t, klines)
	if k.Symbol != "BTC/USDC:USDC" || k.TimeFrame != "1m" || k.Time != 1700000000000 || k.Close != 2 || k.High != 3 || k.Volume != 10 || k.TradeNum != 7 {
		t.Fatalf("kline %+v", k)
	}
	h.feed(`{"channel":"activeAssetCtx","data":{"coin":"BTC","ctx":{"dayNtlVlm":"1","prevDayPx":"1","markPx":"60010.5","midPx":"60010","funding":"0.0000125","openInterest":"1","oraclePx":"60011"}}}`)
	if m := next(t, marks); m["BTC/USDC:USDC"] != 60010.5 || h.exg.MarkPrices[banexg.MarketLinear]["BTC/USDC:USDC"] != 60010.5 {
		t.Fatalf("mark %v", m)
	}
	h.feed(`{"channel":"l2Book","data":{"coin":"UNKNOWN","time":1,"levels":[[],[]]}}`)
	h.feed(`not json`)
	empty(t, books)
}

func TestWsPrivateChannels(t *testing.T) {
	h := newWsHarness(t)
	trades := chanOf[*banexg.MyTrade](h, "mytrades")
	bals, poss, cfgs := chanOf[*banexg.Balances](h, "balance"), chanOf[[]*banexg.Position](h, "positions"), chanOf[*banexg.AccountConfig](h, "config")

	// the subscription snapshot repeats history and must not be reported again
	h.feed(`{"channel":"userFills","data":{"isSnapshot":true,"user":"0xabc","fills":[{"coin":"BTC","px":"1","sz":"1","side":"B","time":1,"dir":"Open Long","closedPnl":"0","hash":"0x","oid":1,"crossed":true,"fee":"0","tid":1,"feeToken":"USDC"}]}}`)
	empty(t, trades)

	// a resting order of 0.3 is learned from orderUpdates; its two fills then end in filled
	h.feed(`{"channel":"orderUpdates","data":[{"order":{"coin":"BTC","side":"B","limitPx":"60000.0","sz":"0.3","oid":77,"timestamp":1700000000000,"origSz":"0.3","cloid":"0x0000000000000000000000000000000b"},"status":"open","statusTimestamp":1700000000001}]}`)
	empty(t, trades)
	fill := func(sz string, tid int, crossed bool) string {
		return `{"channel":"userFills","data":{"isSnapshot":false,"user":"0xabc","fills":[{"coin":"BTC","px":"60000.0","sz":"` + sz + `","side":"B","time":1700000000100,"startPosition":"0.0","dir":"Open Long","closedPnl":"0.0","hash":"0xabc","oid":77,"crossed":` +
			map[bool]string{true: "true", false: "false"}[crossed] + `,"fee":"0.9","tid":` + string(rune('0'+tid)) + `,"cloid":"0x0000000000000000000000000000000b","feeToken":"USDC"}]}}`
	}
	h.feed(fill("0.1", 1, false))
	f1 := next(t, trades)
	if f1.Symbol != "BTC/USDC:USDC" || f1.Order != "77" || f1.Amount != 0.1 || f1.Filled != 0.1 || f1.State != banexg.OdStatusPartFilled || !f1.Maker ||
		f1.Fee.Cost != 0.9 || f1.Fee.Currency != "USDC" || f1.ClientID != "0x0000000000000000000000000000000b" || f1.Side != "buy" || f1.ReduceOnly || f1.ID != "1" {
		t.Fatalf("fill 1 %+v", f1)
	}
	h.feed(fill("0.2", 2, true))
	f2 := next(t, trades)
	if f2.State != banexg.OdStatusFilled || f2.Filled != 0.3 || f2.Maker || f2.Amount != 0.2 {
		t.Fatalf("fill 2 %+v", f2)
	}
	// the exchange's own filled update: zero amount confirmation
	h.feed(`{"channel":"orderUpdates","data":[{"order":{"coin":"BTC","side":"B","limitPx":"60000.0","sz":"0.0","oid":77,"timestamp":1700000000000,"origSz":"0.3"},"status":"filled","statusTimestamp":1700000000200}]}`)
	done := next(t, trades)
	if done.State != banexg.OdStatusFilled || done.Amount != 0 || done.Filled != 0.3 || done.Order != "77" || done.Timestamp != 1700000000200 {
		t.Fatalf("filled update %+v", done)
	}
	// canceled / rejected orders are reported with the order size, like other adapters
	h.feed(`{"channel":"orderUpdates","data":[{"order":{"coin":"ETH","side":"A","limitPx":"3000.0","sz":"0.7","oid":78,"timestamp":1700000000000,"origSz":"1.0","reduceOnly":true,"orderType":"Limit"},"status":"canceled","statusTimestamp":1700000000300},
	 {"order":{"coin":"ETH","side":"A","limitPx":"3000.0","sz":"1.0","oid":79,"timestamp":1700000000000,"origSz":"1.0"},"status":"perpMarginRejected","statusTimestamp":1700000000400}]}`)
	c1, c2 := next(t, trades), next(t, trades)
	if c1.State != banexg.OdStatusCanceled || c1.Amount != 1 || c1.Filled != 0.3 || !c1.ReduceOnly || c1.Side != "sell" || c2.State != banexg.OdStatusRejected || c2.Order != "79" {
		t.Fatalf("terminal updates %+v %+v", c1, c2)
	}
	if merged, err := banexg.MergeMyTrades([]*banexg.MyTrade{f1, f2}); err != nil || merged.Filled != 0.3 || merged.Status != banexg.OdStatusFilled {
		t.Fatalf("merge %+v %v", merged, err)
	}

	h.feed(`{"channel":"clearinghouseState","data":{"dex":"","user":"0xabc","clearinghouseState":` + perpStateJSON + `}}`)
	bal := next(t, bals)
	if bal.Total[usdc] != 13109.482328 {
		t.Fatalf("ws balance %+v", bal)
	}
	if pos := next(t, poss); len(pos) != 2 || pos[0].Symbol != "BTC/USDC:USDC" || pos[1].Leverage != 10 {
		t.Fatalf("ws positions %+v", pos)
	}
	if c := next(t, cfgs); c.Symbol != "BTC/USDC:USDC" || c.Leverage != 4 {
		t.Fatalf("ws config %+v", c)
	}
	if acc, _ := h.exg.GetAccount("default"); acc.Leverages["ETH/USDC:USDC"] != 10 || acc.MarBalances[banexg.MarketLinear] == nil || len(acc.MarPositions[banexg.MarketLinear]) != 2 {
		t.Fatalf("account cache %+v", acc)
	}
	h.feed(`{"channel":"spotState","data":{"user":"0xabc","spotState":{"balances":[{"coin":"USDC","token":0,"total":"50.0","hold":"10.0","entryNtl":"0.0"}]}}}`)
	if sb := next(t, bals); sb.Assets["USDC"].Free != 40 || sb.Assets["USDC"].Used != 10 {
		t.Fatalf("ws spot balance %+v", sb)
	}
}
