package saxo

import (
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live tests run against the Saxo SIM environment only (the exchange is forced to OptEnv "test" and the
// REST host is checked). They need BANEXG_LIVE=1 and SAXO_TOKEN (a 24 hour SIM developer token from the
// developer portal). Tests that place orders additionally need BANEXG_LIVE_TRADE=1; they use the smallest
// amounts, far limit prices and clean up their orders and positions.
func liveExchange(t *testing.T, trade bool, opts map[string]interface{}) *Saxo {
	t.Helper()
	if os.Getenv("BANEXG_LIVE") != "1" || os.Getenv("SAXO_TOKEN") == "" {
		t.Skip("set BANEXG_LIVE=1 and SAXO_TOKEN (SIM token) to run live tests")
	}
	if trade && os.Getenv("BANEXG_LIVE_TRADE") != "1" {
		t.Skip("set BANEXG_LIVE_TRADE=1 to place SIM orders")
	}
	log.Setup("info", "")
	options := map[string]interface{}{banexg.OptToken: os.Getenv("SAXO_TOKEN"), banexg.OptEnv: "test",
		banexg.OptNoTrade: !trade, banexg.OptAssets: "forex"}
	for k, v := range opts {
		options[k] = v
	}
	exg, err := New(options)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if host := exg.GetHost(HostRest); !strings.Contains(host, "/sim/") {
		t.Fatalf("live tests are SIM only, REST host is %s", host)
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

// liveStocks loads the NASDAQ stocks as well (the whole stock catalog is paged and filtered locally: about a minute).
func liveStocks(t *testing.T, trade bool) *Saxo {
	return liveExchange(t, trade, map[string]interface{}{banexg.OptAssets: "forex,stock", banexg.OptExchanges: "NASDAQ"})
}

func TestLive_SessionAndCatalog(t *testing.T) {
	exg := liveStocks(t, false)
	keys, err := exg.keysOf(nil)
	if err != nil || keys.client == "" || keys.account == "" || keys.ccy == "" {
		t.Fatalf("keys %+v %v", keys, err)
	}
	mar, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	eur := mar["EUR/USD"]
	if eur == nil || eur.Asset != banexg.AssetForex || eur.ID != "21:FxSpot" || eur.Precision.Price != 1e-5 || eur.Limits.Amount.Min != 1000 {
		t.Fatalf("EUR/USD %+v", eur)
	}
	if xau := mar["XAU/USD"]; xau == nil || xau.Asset != banexg.AssetCFD {
		t.Fatalf("XAU/USD %+v", xau)
	}
	aapl := mar["AAPL.US"]
	if aapl == nil || aapl.ID != "211:Stock" || aapl.ExgReal != "XNAS" || aapl.TimeZone != "America/New_York" || aapl.Quote != "USD" {
		t.Fatalf("AAPL.US %+v", aapl)
	}
	if px, err := exg.PrecPrice(aapl, 150.123); err != nil || math.Abs(px-150.12) > 1e-9 {
		t.Fatalf("roundTick AAPL %v %v", px, err)
	}
	if px, err := exg.PrecPrice(aapl, 0.55555); err != nil || math.Abs(px-0.5556) > 1e-9 {
		t.Fatalf("roundTick sub-dollar %v %v", px, err)
	}
	t.Logf("markets %d, AAPL precision %+v limits %+v", len(mar), *aapl.Precision, aapl.Limits.Amount)
	cal, err := exg.FetchCalendar("AAPL.US", 0, 0, nil)
	if err != nil || len(cal) == 0 {
		t.Fatalf("calendar %v %v", cal, err)
	}
}

func TestLive_MarketData(t *testing.T) {
	exg := liveStocks(t, false)
	tk, err := exg.FetchTicker("EUR/USD", nil)
	if err != nil || tk.Bid <= 0 || tk.Ask <= tk.Bid || tk.Last <= 0 {
		t.Fatalf("ticker %+v %v", tk, err)
	}
	ob, err := exg.FetchOrderBook("EUR/USD", 0, nil)
	if err != nil || len(ob.Asks.Price) == 0 {
		t.Fatalf("book %+v %v", ob, err)
	}
	if p, sz := ob.Asks.Level(0); p <= 0 || sz < 0 {
		t.Fatalf("book level %v %v", p, sz)
	}
	for tf := range horizons {
		ks, err := exg.FetchOHLCV("EUR/USD", tf, 0, 20, nil)
		if err != nil || len(ks) == 0 {
			t.Errorf("ohlcv %s: %d %v", tf, len(ks), err)
			continue
		}
		for i := 1; i < len(ks); i++ {
			if ks[i].Time <= ks[i-1].Time {
				t.Errorf("ohlcv %s not ascending", tf)
			}
		}
	}
	since := time.Now().Add(-48 * time.Hour).UnixMilli()
	ks, err := exg.FetchOHLCV("EUR/USD", "1m", since, 1500, nil)
	if err != nil || len(ks) < 1200 || ks[0].Time < since {
		t.Fatalf("paged ohlcv %d %v", len(ks), err)
	}
	if _, err = exg.FetchOHLCV("AAPL.US", "1h", 0, 10, nil); err != nil {
		t.Logf("stock ohlcv: %v", err)
	}
	if tk, err = exg.FetchTicker("AAPL.US", nil); err != nil {
		t.Logf("stock ticker: %v", err)
	} else {
		t.Logf("stock ticker %+v", tk)
	}
	if _, err = exg.FetchBalance(nil); err != nil {
		t.Fatalf("balance: %v", err)
	}
	if _, err = exg.FetchOpenOrders("", 0, 0, nil); err != nil {
		t.Fatalf("open orders: %v", err)
	}
}

func TestLive_Stream(t *testing.T) {
	exg := liveExchange(t, false, nil)
	out, err := exg.WatchOrderBooks([]string{"EUR/USD"}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	next := func(what string) *banexg.OrderBook {
		t.Helper()
		select {
		case b := <-out:
			return b
		case <-time.After(30 * time.Second):
			t.Fatalf("no book %s", what)
		}
		return nil
	}
	b := next("snapshot")
	if p, sz := b.Asks.Level(0); b.Symbol != "EUR/USD" || p <= 0 || sz <= 0 {
		t.Fatalf("book %+v %v %v", b, p, sz)
	}
	st := exg.streamOf(exg.GetAccName(nil))
	st.lock.Lock()
	ctx := st.ctx
	st.lock.Unlock()
	if ctx == "" {
		t.Fatal("no context id")
	}
	// the token is replaced in a running stream by PUT .../authorize (here with the unchanged token)
	if _, err = exg.call("reauth", MethodReauth, map[string]interface{}{"contextid": ctx}); err != nil {
		t.Fatalf("reauthorize: %v", err)
	}
	next("after reauthorize")
	// an interrupted socket reconnects with a new context and subscribes again
	client, ok := exg.FindWSClient(exg.GetAccName(nil) + "@" + exg.wsURL())
	if !ok {
		t.Fatal("no ws client")
	}
	conns, lock := client.LockConns()
	for _, c := range conns {
		_ = c.WsConn.ReConnect()
	}
	lock.Unlock()
	for deadline := time.Now().Add(40 * time.Second); ; {
		next("after reconnect")
		st.lock.Lock()
		now := st.ctx
		st.lock.Unlock()
		if now != ctx {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the socket did not reconnect")
		}
	}
}

func TestLive_StreamAccount(t *testing.T) {
	exg := liveExchange(t, true, nil)
	t.Cleanup(func() { cleanup(t, exg) })
	trades, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	bals, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-bals:
		if b.Total["EUR"] <= 0 {
			t.Fatalf("balance %+v", b.Total)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no balance push")
	}
	od, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1000, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case tr := <-trades:
		if tr.Order != od.ID || tr.Amount != 1000 || tr.Price <= 0 || tr.Symbol != "EUR/USD" {
			t.Fatalf("trade %+v", tr)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no fill push")
	}
}

func wantCode(t *testing.T, what string, err *errs.Error, code int) {
	t.Helper()
	if err == nil || err.Code != code {
		t.Errorf("%s: want error code %d, got %v", what, code, err)
	} else {
		t.Logf("%s -> %v", what, err)
	}
}

// cleanup cancels every open order and flattens every position of the SIM account.
func cleanup(t *testing.T, exg *Saxo) {
	t.Helper()
	ods, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil {
		t.Errorf("cleanup open orders: %v", err)
	}
	for _, od := range ods {
		if _, err = exg.CancelOrder(od.ID, od.Symbol, nil); err != nil {
			t.Errorf("cleanup cancel %s: %v", od.ID, err)
		}
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil {
		t.Errorf("cleanup positions: %v", err)
	}
	for _, p := range pos {
		side := banexg.OdSideSell
		if p.Side == "short" {
			side = banexg.OdSideBuy
		}
		if _, err = exg.CreateOrder(p.Symbol, banexg.OdTypeMarket, side, p.Contracts, 0, map[string]interface{}{ParamRequestID: "cleanup-" + p.ID}); err != nil {
			t.Errorf("cleanup close %s: %v", p.Symbol, err)
		}
	}
}

func TestLive_TradeLimit(t *testing.T) {
	exg := liveStocks(t, true)
	t.Cleanup(func() { cleanup(t, exg) })
	od, err := exg.CreateOrder("EUR/USD", banexg.OdTypeLimit, banexg.OdSideBuy, 1000, 0.9, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := exg.FetchOrder("EUR/USD", od.ID, nil)
	if err != nil || got.Status != banexg.OdStatusOpen || got.Price != 0.9 || got.Amount != 1000 || got.Type != banexg.OdTypeLimit {
		t.Fatalf("fetch %+v %v", got, err)
	}
	if got, err = exg.EditOrder("EUR/USD", od.ID, banexg.OdSideBuy, 2000, 0.91, nil); err != nil {
		t.Fatalf("edit %v", err)
	}
	t.Logf("edited %s -> %s", od.ID, got.ID)
	if got, err = exg.FetchOrder("EUR/USD", got.ID, nil); err != nil || got.Price != 0.91 || got.Amount != 2000 {
		t.Fatalf("fetch edited %+v %v", got, err)
	}
	open, err := exg.FetchOpenOrders("EUR/USD", 0, 0, nil)
	if err != nil || len(open) != 1 {
		t.Fatalf("open orders %d %v", len(open), err)
	}
	if _, err = exg.CancelOrder(got.ID, "EUR/USD", nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if got, err = exg.FetchOrder("EUR/USD", got.ID, nil); err != nil || got.Status != banexg.OdStatusCanceled {
		t.Fatalf("fetch canceled %+v %v", got, err)
	}
	hist, err := exg.FetchOrders("EUR/USD", 0, 0, nil)
	if err != nil || len(hist) == 0 {
		t.Fatalf("history %d %v", len(hist), err)
	}
	_, err = exg.CancelOrder(got.ID, "EUR/USD", nil)
	wantCode(t, "cancel unknown order", err, errs.CodeOrderNotFound)
}

func TestLive_TradeErrors(t *testing.T) {
	exg := liveStocks(t, true)
	t.Cleanup(func() { cleanup(t, exg) })
	_, err := exg.CreateOrder("EUR/USD", banexg.OdTypeLimit, banexg.OdSideBuy, 500, 0.9, nil)
	wantCode(t, "amount below the minimum", err, errs.CodePrecisionViolation)
	tk, err := exg.FetchTicker("EUR/USD", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = exg.CreateOrder("EUR/USD", banexg.OdTypeLimit, banexg.OdSideBuy, 5e8, tk.Bid-0.0005, nil)
	wantCode(t, "not enough margin", err, errs.CodeInsufficientMargin)
	_, err = exg.CreateOrder("EUR/USD", banexg.OdTypeLimit, banexg.OdSideBuy, 1000, 0.9, map[string]interface{}{banexg.ParamClientOrderId: strings.Repeat("x", 51)})
	wantCode(t, "client order id too long", err, errs.CodeParamInvalid)
	// a price off the tick is sent as is by a raw request (CreateOrder rounds to the tick first)
	m, _ := exg.GetMarket("EUR/USD")
	keys, _ := exg.keysOf(nil)
	body := map[string]interface{}{"AccountKey": keys.account, "Uic": 21, "AssetType": atFxSpot, "Amount": 1000, "BuySell": "Buy", "ManualOrder": false,
		"OrderType": otLimit, "OrderPrice": 0.900001, "OrderDuration": map[string]interface{}{"DurationType": "GoodTillCancel"}}
	_, _, err = exg.callOrder("t", MethodPlaceOrder, body)
	wantCode(t, "price off the tick", err, errs.CodePrecisionViolation)
	dup := map[string]interface{}{ParamRequestID: "dup-" + time.Now().Format("150405.000")}
	od, err := exg.CreateOrder(m.Symbol, banexg.OdTypeLimit, banexg.OdSideBuy, 1000, 0.9, dup)
	if err != nil {
		t.Fatal(err)
	}
	_, err = exg.CreateOrder(m.Symbol, banexg.OdTypeLimit, banexg.OdSideBuy, 1000, 0.9, dup)
	wantCode(t, "same request id again", err, errs.CodeDuplicateRequest)
	_, err = exg.CancelOrder(od.ID, m.Symbol, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = exg.FetchOrder(m.Symbol, "1", nil)
	wantCode(t, "unknown order", err, errs.CodeOrderNotFound)
	// amounts are whole shares (no fractional trading on the account): 1.5 rounds down to 1 instead of being rejected
	if o, err := exg.CreateOrder("AAPL.US", banexg.OdTypeMarket, banexg.OdSideBuy, 1.5, 0, nil); err != nil || o.Amount != 1 {
		t.Errorf("fractional shares: %+v %v", o, err)
	}
	_, err = exg.CreateOrder("AAPL.US", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 50, nil)
	t.Logf("AAPL far limit -> %v", err)
	_, err = exg.FetchOHLCV("AAPL.US", "1h", 0, 10, nil)
	wantCode(t, "chart without market data access", err, errs.CodeForbidden)
	_, err = exg.FetchTicker("AAPL.US", nil)
	wantCode(t, "ticker without market data access", err, errs.CodeForbidden)
}

// A stock order outside the regular session is queued (market order, day duration) and can be cancelled; during
// the session it fills and cleanup closes it.
func TestLive_TradeStock(t *testing.T) {
	exg := liveStocks(t, true)
	t.Cleanup(func() { cleanup(t, exg) })
	od, err := exg.CreateOrder("AAPL.US", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	got, err := exg.FetchOrder("AAPL.US", od.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("AAPL market order: %s filled=%v avg=%v", got.Status, got.Filled, got.Average)
	if got.Status == banexg.OdStatusOpen {
		if _, err = exg.CancelOrder(od.ID, "AAPL.US", nil); err != nil {
			t.Fatal(err)
		}
		return
	}
	if got.Status != banexg.OdStatusFilled || got.Filled != 1 || got.Average <= 0 {
		t.Fatalf("stock fill %+v", got)
	}
	if pos, err := exg.FetchPositions([]string{"AAPL.US"}, nil); err != nil || len(pos) != 1 || pos[0].Contracts != 1 {
		t.Fatalf("stock position %+v %v", pos, err)
	}
}

func TestLive_TradeFill(t *testing.T) {
	exg := liveExchange(t, true, nil)
	t.Cleanup(func() { cleanup(t, exg) })
	od, err := exg.CreateOrder("EUR/USD", banexg.OdTypeMarket, banexg.OdSideBuy, 1000, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	got, err := exg.FetchOrder("EUR/USD", od.ID, nil)
	if err != nil || got.Status != banexg.OdStatusFilled || got.Filled != 1000 || got.Average <= 0 {
		t.Fatalf("fill %+v %v", got, err)
	}
	pos, err := exg.FetchPositions([]string{"EUR/USD"}, nil)
	if err != nil || len(pos) != 1 || pos[0].Side != "long" || pos[0].Contracts != 1000 || pos[0].EntryPrice <= 0 {
		t.Fatalf("position %+v %v", pos, err)
	}
	// stops far from the market stay working
	tk, _ := exg.FetchTicker("EUR/USD", nil)
	trigger := map[string]interface{}{banexg.ParamTriggerPrice: tk.Bid - 0.01}
	for _, typ := range []string{banexg.OdTypeStopMarket, banexg.OdTypeStopLimit, banexg.OdTypeTrailingStopMarket} {
		p := map[string]interface{}{banexg.ParamTriggerPrice: trigger[banexg.ParamTriggerPrice], banexg.ParamTrailingDistance: 0.01, banexg.ParamTrailingStep: 0.0005}
		o, err := exg.CreateOrder("EUR/USD", typ, banexg.OdSideSell, 1000, tk.Bid-0.0115, p)
		if err != nil {
			t.Errorf("%s: %v", typ, err)
			continue
		}
		time.Sleep(time.Second)
		g, err := exg.FetchOrder("EUR/USD", o.ID, nil)
		if err != nil || g.Status != banexg.OdStatusOpen || g.Type != odTypeOut[odTypeIn[typ][0]] || g.TriggerPrice <= 0 {
			t.Errorf("%s: %+v %v", typ, g, err)
		}
	}
	cleanup(t, exg)
	if pos, err = exg.FetchPositions(nil, nil); err != nil || len(pos) != 0 {
		t.Fatalf("not flat: %+v %v", pos, err)
	}
}
