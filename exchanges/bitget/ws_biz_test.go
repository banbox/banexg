package bitget

import (
	"fmt"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

func wsText(e *Bitget, client *banexg.WsClient, text string) {
	makeHandleWsMsg(e)(client, &banexg.WsMsg{Text: text})
}

func newWsClient() *banexg.WsClient { return &banexg.WsClient{} }

func TestWsKeyAndRequest(t *testing.T) {
	key := wsKey("books", "USDT-FUTURES", "BTCUSDT")
	arg := wsArgOf(key)
	if arg["channel"] != "books" || arg["instType"] != "USDT-FUTURES" || arg["instId"] != "BTCUSDT" {
		t.Fatalf("arg: %v", arg)
	}
	if acc := wsArgOf(wsKey("account", "SPOT", "default")); acc["coin"] != "default" || acc["instId"] != nil {
		t.Fatalf("account arg uses coin: %v", acc)
	}
	req := wsOpRequest("subscribe", []string{key})
	if req["op"] != "subscribe" || len(req["args"].([]map[string]interface{})) != 1 {
		t.Fatalf("request: %v", req)
	}
}

func TestWsBooksSnapshotThenUpdate(t *testing.T) {
	exg, _ := New(nil)
	seedMarkets(exg)
	client := newWsClient()
	out := banexg.GetWsOutChan(exg.Exchange, client.Prefix("books"), func(n int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, n) }, nil)
	arg := `"arg":{"instType":"USDT-FUTURES","channel":"books","instId":"BTCUSDT"}`
	// an update before any snapshot is ignored
	wsText(exg, client, `{"action":"update",`+arg+`,"data":[{"asks":[["101","1"]],"bids":[],"ts":"1"}]}`)
	if len(out) != 0 {
		t.Fatalf("update without snapshot must be skipped")
	}
	wsText(exg, client, `{"action":"snapshot",`+arg+`,"data":[{"asks":[["101","1"],["102","2"]],"bids":[["100","3"],["99","4"]],"ts":"1700000000000"}]}`)
	wsText(exg, client, `{"action":"update",`+arg+`,"data":[{"asks":[["101","0"],["103","5"]],"bids":[["100","7"]],"ts":"1700000000100"}]}`)
	if len(out) != 2 {
		t.Fatalf("expected 2 books, got %d", len(out))
	}
	<-out
	book := <-out
	if book.Symbol != "BTC/USDT:USDT" || book.TimeStamp != 1700000000100 {
		t.Fatalf("book: %+v", book)
	}
	if book.Asks.Price[0] != 102 || book.Asks.Price[1] != 103 || book.Asks.Size[1] != 5 || book.Bids.Price[0] != 100 || book.Bids.Size[0] != 7 {
		t.Fatalf("merged book asks=%v/%v bids=%v/%v", book.Asks.Price, book.Asks.Size, book.Bids.Price, book.Bids.Size)
	}
}

func TestWsTradesCandlesTickers(t *testing.T) {
	exg, _ := New(nil)
	seedMarkets(exg)
	client := newWsClient()
	trades := banexg.GetWsOutChan(exg.Exchange, client.Prefix("trades"), func(n int) chan *banexg.Trade { return make(chan *banexg.Trade, n) }, nil)
	klines := banexg.GetWsOutChan(exg.Exchange, client.Prefix("candle"), func(n int) chan *banexg.PairTFKline { return make(chan *banexg.PairTFKline, n) }, nil)
	marks := banexg.GetWsOutChan(exg.Exchange, client.Prefix("markPrice"), func(n int) chan map[string]float64 { return make(chan map[string]float64, n) }, nil)

	// snapshot of trades is history and must not be emitted
	wsText(exg, client, `{"action":"snapshot","arg":{"instType":"SPOT","channel":"trade","instId":"BTCUSDT"},"data":[{"ts":"1","price":"1","size":"1","side":"buy","tradeId":"0"}]}`)
	wsText(exg, client, `{"action":"update","arg":{"instType":"SPOT","channel":"trade","instId":"BTCUSDT"},"data":[{"ts":"1700000000000","price":"50000.5","size":"0.2","side":"sell","tradeId":"11"}]}`)
	if len(trades) != 1 {
		t.Fatalf("expected 1 trade, got %d", len(trades))
	}
	tr := <-trades
	if tr.Symbol != "BTC/USDT" || tr.Price != 50000.5 || tr.Amount != 0.2 || tr.Side != "sell" || tr.ID != "11" || tr.Timestamp != 1700000000000 {
		t.Fatalf("trade: %+v", tr)
	}

	wsText(exg, client, `{"action":"update","arg":{"instType":"USDT-FUTURES","channel":"candle1m","instId":"BTCUSDT"},"data":[["1700000000000","1","3","0.5","2","10","20","20"]]}`)
	if ch, err := candleChannel("3m"); err != nil || ch != "candle3m" { // the ws channels serve 3m
		t.Fatalf("3m channel: %q %v", ch, err)
	}
	k := <-klines
	if k.Symbol != "BTC/USDT:USDT" || k.TimeFrame != "1m" || k.Close != 2 || k.High != 3 || k.Volume != 10 {
		t.Fatalf("kline: %+v", k)
	}

	wsText(exg, client, `{"action":"snapshot","arg":{"instType":"USDT-FUTURES","channel":"ticker","instId":"BTCUSDT"},"data":[{"instId":"BTCUSDT","lastPr":"46000","markPrice":"46001.5","indexPrice":"46002"}]}`)
	if m := <-marks; m["BTC/USDT:USDT"] != 46001.5 {
		t.Fatalf("mark price: %v", m)
	}
}

func TestWsAccountAndPositions(t *testing.T) {
	exg, _ := New(map[string]interface{}{banexg.OptApiKey: "k", banexg.OptApiSecret: "s", banexg.OptPassword: "p"})
	seedMarkets(exg)
	client := newWsClient()
	client.AccName = exg.DefAccName
	client.MarketType = banexg.MarketLinear
	bals := banexg.GetWsOutChan(exg.Exchange, client.Prefix("balance"), func(n int) chan *banexg.Balances { return make(chan *banexg.Balances, n) }, nil)
	poss := banexg.GetWsOutChan(exg.Exchange, client.Prefix("positions"), func(n int) chan []*banexg.Position { return make(chan []*banexg.Position, n) }, nil)

	wsText(exg, client, `{"action":"snapshot","arg":{"instType":"USDT-FUTURES","channel":"account","coin":"default"},"data":[{"marginCoin":"USDT","frozen":"2","available":"98","maxOpenPosAvailable":"98","equity":"105","unrealizedPL":"5"}]}`)
	b := <-bals
	if a := b.Assets["USDT"]; a == nil || a.Free != 98 || a.Used != 2 || a.Total != 105 || a.UPol != 5 {
		t.Fatalf("balance: %+v", b.Assets["USDT"])
	}
	wsText(exg, client, `{"action":"snapshot","arg":{"instType":"USDT-FUTURES","channel":"positions","instId":"default"},"data":[{"posId":"1","instId":"BTCUSDT","marginCoin":"USDT","marginSize":"20","marginMode":"crossed","holdSide":"long","posMode":"hedge_mode","total":"0.1","available":"0.1","openPriceAvg":"46000","leverage":20,"unrealizedPL":"3","liquidationPrice":"40000","cTime":"1700000000000","uTime":"1700000001000"}]}`)
	ps := <-poss
	if len(ps) != 1 {
		t.Fatalf("positions: %+v", ps)
	}
	p := ps[0]
	if p.Symbol != "BTC/USDT:USDT" || p.Side != banexg.PosSideLong || p.Contracts != 0.1 || p.EntryPrice != 46000 || p.Leverage != 20 || !p.Hedged || p.LiquidationPrice != 40000 {
		t.Fatalf("position: %+v", p)
	}
}

func TestWsOrdersFillsDedup(t *testing.T) {
	exg, _ := New(nil)
	seedMarkets(exg)
	client := newWsClient()
	out := banexg.GetWsOutChan(exg.Exchange, client.Prefix("mytrades"), func(n int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, n) }, nil)
	fill := `{"instId":"BTCUSDT","orderId":"1","clientOid":"c","size":"1","newSize":"1","price":"100","priceAvg":"100","status":"partially_filled","side":"buy","orderType":"limit","force":"gtc","tradeId":"t1","baseVolume":"0.4","accBaseVolume":"0.4","fillPrice":"100","fillTime":"1700000000500","cTime":"1700000000000","uTime":"1700000000500"}`
	ack := `{"instId":"BTCUSDT","orderId":"2","size":"1","price":"100","status":"live","side":"buy","orderType":"limit","baseVolume":"0","cTime":"1700000000000","uTime":"1700000000000"}`
	cancel := `{"instId":"BTCUSDT","orderId":"3","size":"1","price":"100","status":"cancelled","side":"buy","orderType":"limit","baseVolume":"0","cTime":"1700000000000","uTime":"1700000000900"}`
	wsText(exg, client, `{"action":"snapshot","arg":{"instType":"SPOT","channel":"orders","instId":"default"},"data":[`+fill+`,`+fill+`,`+ack+`,`+cancel+`]}`)
	if len(out) != 2 {
		t.Fatalf("expected 1 fill + 1 cancel, got %d", len(out))
	}
	f := <-out
	if f.Symbol != "BTC/USDT" || f.Amount != 0.4 || f.Price != 100 || f.Side != "buy" || f.ID != "t1" || f.Order != "1" {
		t.Fatalf("fill: %+v", f)
	}
}

func TestWsLoginAndErrorEventsDoNotPanic(t *testing.T) {
	exg, _ := New(nil)
	client := newWsClient()
	wsText(exg, client, `{"event":"subscribe","arg":{"channel":"books","instType":"SPOT","instId":"BTCUSDT"}}`)
	wsText(exg, client, `{"event":"error","code":30001,"msg":"instType error"}`)
	wsText(exg, client, `not json`)
	if req, err := loginRequest(&banexg.Credential{ApiKey: "k", Secret: "secret", Password: "p"}, "1700000000"); err != nil {
		t.Fatalf("login: %v", err)
	} else {
		arg := req["args"].([]map[string]interface{})[0]
		// independent vector: base64(hmac_sha256("secret", "1700000000GET/user/verify"))
		if req["op"] != "login" || arg["apiKey"] != "k" || arg["passphrase"] != "p" || arg["sign"] != "asp8h2LSGzNFWF9BshQJj0WiZA5uDIWsAk9FCfz2Ilk=" {
			t.Fatalf("login request: %v", req)
		}
	}
}

// The pushed book is shared with the ws goroutine: updates must write under the side locks (run with -race).
func TestWsBookUpdatesAreLocked(t *testing.T) {
	exg, _ := New(nil)
	seedMarkets(exg)
	client := newWsClient()
	out := banexg.GetWsOutChan(exg.Exchange, client.Prefix("books"), func(int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, 1024) }, nil)
	arg := `"arg":{"instType":"USDT-FUTURES","channel":"books","instId":"BTCUSDT"}`
	wsText(exg, client, `{"action":"snapshot",`+arg+`,"data":[{"asks":[["101","1"]],"bids":[["100","3"]],"ts":"1"}]}`)
	book := <-out
	stop := banexgtest.ReadBookConcurrently(book)
	for i := 1; i <= 500; i++ {
		wsText(exg, client, fmt.Sprintf(`{"action":"update",%s,"data":[{"asks":[["%d","%d"]],"bids":[["100","%d"]],"ts":"%d"}]}`, arg, 101+i%7, i, i, i+1))
		<-out
	}
	stop()
}

// newPrivateWs is an exchange whose private stream dials a stub that answers the login with loginAck.
func newPrivateWs(t *testing.T, loginAck string) (*Bitget, *banexgtest.WsStub) {
	t.Helper()
	exg := newMockBitget(t, nil)
	seedMarkets(exg)
	srv := banexgtest.NewWs(t, func(c *banexgtest.WsConn, msg []byte) {
		if strings.Contains(string(msg), `"op":"login"`) {
			_ = c.Text(loginAck)
		}
	})
	exg.Hosts.Prod[HostWsPrivate] = srv.URL
	return exg, srv
}

func TestWsPrivateLoginSubscribeAndReconnect(t *testing.T) {
	exg, srv := newPrivateWs(t, `{"event":"login","code":"0"}`)
	if _, err := exg.WatchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}); err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 2; round++ { // the second round follows a reconnect
		if login := srv.Next(t); !strings.Contains(login, `"op":"login"`) {
			t.Fatalf("round %d: first frame must be the login: %s", round, login)
		}
		if sub := srv.Next(t); !strings.Contains(sub, `"op":"subscribe"`) || !strings.Contains(sub, `"channel":"account"`) {
			t.Fatalf("round %d: subscription: %s", round, sub)
		}
		if round == 0 {
			srv.Drop(t)
			banexgtest.WaitFor(t, func() bool { return srv.Conns() >= 2 })
		}
	}
}

func TestWsPrivateLoginFailureReturnsError(t *testing.T) {
	exg, _ := newPrivateWs(t, `{"event":"login","code":"30015","msg":"Invalid sign"}`)
	_, err := exg.WatchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err == nil || !strings.Contains(err.Short(), "Invalid sign") {
		t.Fatalf("WatchBalance error = %v, want the login failure", err)
	}
}
