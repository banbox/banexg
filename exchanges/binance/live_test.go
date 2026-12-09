package binance

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live tests against the Binance spot testnet (testnet.binance.vision). They are forced onto Env=test.
// Run: BANEXG_BINANCE_TEST_KEY=.. BANEXG_BINANCE_TEST_SECRET=.. go test ./binance -run TestLive -v
func liveBinance(t *testing.T, private bool) *Binance {
	t.Helper()
	key, secret := os.Getenv("BANEXG_BINANCE_TEST_KEY"), os.Getenv("BANEXG_BINANCE_TEST_SECRET")
	if private && (key == "" || secret == "") {
		t.Skip("set BANEXG_BINANCE_TEST_KEY/SECRET (spot testnet keys) to run live tests")
	}
	if !private && os.Getenv("BANEXG_LIVE") == "" && key == "" {
		t.Skip("set BANEXG_LIVE=1 or the testnet keys to run live tests")
	}
	log.Setup("info", "")
	opts := map[string]interface{}{
		banexg.OptEnv:         "test",
		banexg.OptMarketType:  banexg.MarketSpot,
		banexg.OptCareMarkets: []string{banexg.MarketSpot},
	}
	if private {
		opts[banexg.OptApiKey], opts[banexg.OptApiSecret] = key, secret
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatalf("new binance: %v", err)
	}
	if !exg.Hosts.TestNet {
		t.Fatal("live tests must run on the test environment")
	}
	// transient connection failures get one retry
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		time.Sleep(time.Second)
		if _, err = exg.LoadMarkets(true, nil); err != nil {
			t.Fatalf("load markets: %v", err)
		}
	}
	return exg
}

const liveSymbol = "BTC/USDT"

type liveBook struct{ bid, ask float64 }

func liveQuote(t *testing.T, exg *Binance) liveBook {
	t.Helper()
	ob, err := exg.FetchOrderBook(liveSymbol, 5, nil)
	if err != nil {
		t.Fatalf("order book: %v", err)
	}
	bid, _ := ob.Bids.Level(0)
	ask, _ := ob.Asks.Level(0)
	if bid <= 0 || ask < bid {
		t.Fatalf("bad quote %v/%v", bid, ask)
	}
	return liveBook{bid, ask}
}

// liveCleanup cancels every open order of the test symbol (also registered via t.Cleanup).
func liveCleanup(t *testing.T, exg *Binance) {
	t.Helper()
	ods, err := exg.FetchOpenOrders(liveSymbol, 0, 0, nil)
	if err != nil {
		t.Logf("cleanup fetch open orders: %v", err)
		return
	}
	for _, od := range ods {
		if _, err = exg.CancelOrder(od.ID, liveSymbol, nil); err != nil {
			t.Logf("cleanup cancel %s: %v", od.ID, err)
		}
	}
}

func wantCode(t *testing.T, what string, err *errs.Error, code int) {
	t.Helper()
	if err == nil || err.Code != code {
		t.Errorf("%s: want code %d, got %v", what, code, err)
	}
}

func liveAmount(exg *Binance, price float64) float64 {
	m, _ := exg.GetMarket(liveSymbol)
	amt := math.Ceil(15/price/m.Precision.Amount) * m.Precision.Amount
	return math.Max(amt, m.Limits.Amount.Min)
}

func liveCreate(t *testing.T, exg *Binance, odType, side string, amt, price float64, params map[string]interface{}) (*banexg.Order, *errs.Error) {
	t.Helper()
	od, err := exg.CreateOrder(liveSymbol, odType, side, amt, price, params)
	t.Logf("create %s %s amt=%v price=%v params=%v -> err=%v", odType, side, amt, price, params, err)
	if od != nil {
		t.Logf("  id=%s status=%s type=%s tif=%s filled=%v remaining=%v avg=%v price=%v trig=%v fee=%+v", od.ID, od.Status, od.Type, od.TimeInForce, od.Filled, od.Remaining, od.Average, od.Price, od.TriggerPrice, od.Fee)
	}
	return od, err
}

func TestLiveSpotOrders(t *testing.T) {
	exg := liveBinance(t, true)
	t.Cleanup(func() { liveCleanup(t, exg) })
	q := liveQuote(t, exg)
	amt := liveAmount(exg, q.bid*0.8)
	low := math.Round(q.bid*0.8*100) / 100

	t.Run("limit lifecycle", func(t *testing.T) {
		od, err := liveCreate(t, exg, "limit", "buy", amt, low, nil)
		if err != nil {
			t.Fatal(err)
		}
		if od.Status != banexg.OdStatusOpen || od.Symbol != liveSymbol || od.Price != low || od.Amount != amt || od.Remaining != amt {
			t.Errorf("unexpected created order %+v", od)
		}
		got, err := exg.FetchOrder(liveSymbol, od.ID, nil)
		if err != nil || got.ID != od.ID || got.ClientOrderID != od.ClientOrderID || got.Status != banexg.OdStatusOpen || got.Remaining != amt {
			t.Errorf("fetch order: %v %+v", err, got)
		}
		open, err := exg.FetchOpenOrders(liveSymbol, 0, 0, nil)
		found := false
		for _, o := range open {
			found = found || o.ID == od.ID
		}
		if err != nil || !found {
			t.Errorf("open orders: %v found=%v", err, found)
		}
		bal, _ := exg.FetchBalance(nil)
		if bal.Assets["USDT"].Used < amt*low*0.99 {
			t.Errorf("locked balance not shown: %+v", bal.Assets["USDT"])
		}
		cn, err := exg.CancelOrder(od.ID, liveSymbol, nil)
		if err != nil || cn.Status != banexg.OdStatusCanceled || cn.ID != od.ID {
			t.Errorf("cancel: %v %+v", err, cn)
		}
		got, err = exg.FetchOrder(liveSymbol, od.ID, nil)
		if err != nil || got.Status != banexg.OdStatusCanceled {
			t.Errorf("fetch canceled: %v %+v", err, got)
		}
	})

	t.Run("market round trip and history", func(t *testing.T) {
		since := exg.MilliSeconds() - 1000
		m, _ := exg.GetMarket(liveSymbol)
		buy, err := liveCreate(t, exg, "market", "buy", amt, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		if buy.Status != banexg.OdStatusFilled || buy.Filled != amt || buy.Average <= 0 || buy.Cost <= 0 || buy.Type != "market" {
			t.Errorf("market buy: %+v", buy)
		}
		sell, err := liveCreate(t, exg, "market", "sell", amt, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		if sell.Status != banexg.OdStatusFilled || sell.Filled != amt || sell.Side != "sell" {
			t.Errorf("market sell: %+v", sell)
		}
		// quote-order-qty market buy
		cost, err := liveCreate(t, exg, "market", "buy", 0, 0, map[string]interface{}{banexg.ParamCost: 12.0})
		if err != nil || cost.Status != banexg.OdStatusFilled || math.Abs(cost.Cost-12) > 0.5 {
			t.Errorf("quote market buy: %v %+v", err, cost)
		}
		if err == nil {
			_, _ = liveCreate(t, exg, "market", "sell", cost.Filled, 0, nil)
		}
		ods, err := exg.FetchOrders(liveSymbol, since, 0, nil)
		t.Logf("orders since: %d err=%v", len(ods), err)
		if err != nil || len(ods) < 3 {
			t.Fatalf("fetch orders: %v %d", err, len(ods))
		}
		for i := 1; i < len(ods); i++ {
			if ods[i].Timestamp < ods[i-1].Timestamp {
				t.Errorf("orders not ascending")
			}
		}
		lim := 2
		page, err := exg.FetchOrders(liveSymbol, since, lim, nil)
		if err != nil || len(page) != lim || page[0].ID != ods[0].ID {
			t.Errorf("limit page: %v %d", err, len(page))
		}
		until := ods[1].Timestamp
		upto, err := exg.FetchOrders(liveSymbol, since, 0, map[string]interface{}{banexg.ParamUntil: until})
		if err != nil || len(upto) == 0 || upto[len(upto)-1].Timestamp > until {
			t.Errorf("until: %v %d", err, len(upto))
		}
		args := map[string]interface{}{"symbol": m.ID, "startTime": since}
		rsp := exg.RequestApiRetry(context.Background(), MethodPrivateGetMyTrades, args, 1)
		if rsp.Error != nil {
			t.Fatal(rsp.Error)
		}
		var trades []map[string]interface{}
		if err_ := json.Unmarshal([]byte(rsp.Content), &trades); err_ != nil || len(trades) < 3 {
			t.Errorf("myTrades: %v %d", err_, len(trades))
		}
		// FetchMyTrades: ascending from since, limit keeps the oldest, no since keeps the newest, until cuts off
		mts, err := exg.FetchMyTrades(liveSymbol, since, 0, nil)
		if err != nil || len(mts) != len(trades) {
			t.Fatalf("FetchMyTrades since: %v got %d want %d", err, len(mts), len(trades))
		}
		for i, mt := range mts {
			if i > 0 && mt.Timestamp < mts[i-1].Timestamp {
				t.Errorf("my trades not ascending")
			}
			if mt.Symbol != liveSymbol || mt.Amount <= 0 || mt.Price <= 0 || mt.Cost <= 0 || mt.Order == "" || mt.Fee == nil || mt.Fee.Currency == "" {
				t.Errorf("bad my trade %+v fee=%+v", mt, mt.Fee)
			}
		}
		first, err := exg.FetchMyTrades(liveSymbol, since, 1, nil)
		if err != nil || len(first) != 1 || first[0].ID != mts[0].ID {
			t.Errorf("limit with since: %v %+v", err, first)
		}
		newest, err := exg.FetchMyTrades(liveSymbol, 0, 1, nil)
		if err != nil || len(newest) != 1 || newest[0].ID != mts[len(mts)-1].ID {
			t.Errorf("limit without since: %v %+v", err, newest)
		}
		upTrades, err := exg.FetchMyTrades(liveSymbol, since, 0, map[string]interface{}{banexg.ParamUntil: mts[1].Timestamp})
		if err != nil || len(upTrades) < 2 || upTrades[len(upTrades)-1].Timestamp > mts[1].Timestamp {
			t.Errorf("until: %v %d", err, len(upTrades))
		}
		if mts[0].Filled <= 0 {
			t.Errorf("cumulative filled missing: %+v", mts[0])
		}
	})

	t.Run("edit order by cancel replace", func(t *testing.T) {
		od, err := liveCreate(t, exg, "limit", "buy", amt, low, nil)
		if err != nil {
			t.Fatal(err)
		}
		newPrice := math.Round(q.bid*0.79*100) / 100
		ed, err := exg.EditOrder(liveSymbol, od.ID, "buy", amt, newPrice, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("edited: old=%s new=%s price=%v status=%s tif=%s", od.ID, ed.ID, ed.Price, ed.Status, ed.TimeInForce)
		if ed.ID == od.ID || ed.Status != banexg.OdStatusOpen || ed.Price != newPrice || ed.Amount != amt || ed.Type != "limit" || ed.TimeInForce != "GTC" {
			t.Errorf("edited order %+v", ed)
		}
		if got, err := exg.FetchOrder(liveSymbol, od.ID, nil); err != nil || got.Status != banexg.OdStatusCanceled {
			t.Errorf("old order: %v %+v", err, got)
		}
		if got, err := exg.FetchOrder(liveSymbol, ed.ID, nil); err != nil || got.Status != banexg.OdStatusOpen || got.Price != newPrice {
			t.Errorf("new order: %v %+v", err, got)
		}
		// a post only order stays post only
		po, err := liveCreate(t, exg, "limit", "buy", amt, low, map[string]interface{}{banexg.ParamPostOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		ep, err := exg.EditOrder(liveSymbol, po.ID, "buy", amt, newPrice, nil)
		if err != nil || !ep.PostOnly || ep.Status != banexg.OdStatusOpen {
			t.Errorf("edit post only: %v %+v", err, ep)
		}
		_, err = exg.EditOrder(liveSymbol, "999999999999", "buy", amt, newPrice, nil)
		t.Logf("edit unknown order: %v", err)
		if err == nil || err.Code != errs.CodeOrderNotFound {
			t.Errorf("edit unknown order: want OrderNotFound, got %v", err)
		}
	})

	t.Run("time in force and post only", func(t *testing.T) {
		for _, tif := range []string{banexg.TimeInForceIOC, banexg.TimeInForceFOK} {
			od, err := liveCreate(t, exg, "limit", "buy", amt, low, map[string]interface{}{banexg.ParamTimeInForce: tif})
			if err != nil {
				t.Errorf("%s: %v", tif, err)
				continue
			}
			if od.Filled != 0 || od.Status != banexg.OdStatusExpired || od.TimeInForce != tif {
				t.Errorf("%s: want expired unfilled, got %+v", tif, od)
			}
		}
		po, err := liveCreate(t, exg, "limit", "buy", amt, low, map[string]interface{}{banexg.ParamPostOnly: true})
		if err != nil || po.Status != banexg.OdStatusOpen || !po.PostOnly {
			t.Errorf("post only rest: %v %+v", err, po)
		}
		if err == nil {
			got, err := exg.FetchOrder(liveSymbol, po.ID, nil)
			if err != nil || !got.PostOnly || got.Type != "limit" {
				t.Errorf("post only fetched: %v %+v", err, got)
			}
			_, _ = exg.CancelOrder(po.ID, liveSymbol, nil)
		}
		q := liveQuote(t, exg)
		_, err = liveCreate(t, exg, "limit", "buy", amt, math.Round(q.ask*1.01*100)/100, map[string]interface{}{banexg.ParamPostOnly: true})
		if err == nil || err.Code != errs.CodeOrderRejected {
			t.Errorf("crossing post only: want OrderRejected, got %v", err)
		}
	})

	t.Run("stop and take profit", func(t *testing.T) {
		q := liveQuote(t, exg)
		sellAmt := liveAmount(exg, q.bid)
		// sell stop-loss below market
		stop := math.Round(q.bid*0.85*100) / 100
		sl, err := liveCreate(t, exg, "limit", "sell", sellAmt, math.Round(stop*0.99*100)/100, map[string]interface{}{banexg.ParamStopLossPrice: stop})
		if err != nil {
			t.Errorf("stop loss limit: %v", err)
		} else {
			got, err := exg.FetchOrder(liveSymbol, sl.ID, nil)
			if err != nil || got.Type != banexg.OdTypeStopLimit || got.TriggerPrice != stop {
				t.Errorf("stop loss fetched: %v type=%s trig=%v", err, got.Type, got.TriggerPrice)
			}
			_, _ = exg.CancelOrder(sl.ID, liveSymbol, nil)
		}
		tp := math.Round(q.ask*1.15*100) / 100
		tpo, err := liveCreate(t, exg, "market", "sell", sellAmt, 0, map[string]interface{}{banexg.ParamTakeProfitPrice: tp})
		if err != nil {
			t.Errorf("take profit market: %v", err)
		} else {
			got, err := exg.FetchOrder(liveSymbol, tpo.ID, nil)
			if err != nil || got.Type != banexg.OdTypeTakeProfitMarket || got.TriggerPrice != tp {
				t.Errorf("take profit fetched: %v type=%s trig=%v", err, got.Type, got.TriggerPrice)
			}
			_, _ = exg.CancelOrder(tpo.ID, liveSymbol, nil)
		}
	})

	t.Run("errors", func(t *testing.T) {
		_, err := liveCreate(t, exg, "limit", "buy", 50, low, nil)
		wantCode(t, "insufficient funds", err, errs.CodeInsufficientFunds)
		m, _ := exg.GetMarket(liveSymbol)
		_, err = liveCreate(t, exg, "limit", "buy", m.Limits.Amount.Min, low, nil)
		wantCode(t, "min notional", err, errs.CodePrecisionViolation)
		_, err = liveCreate(t, exg, "limit", "buy", 0.000001, low, nil)
		wantCode(t, "below lot size", err, errs.CodePrecisionViolation)
		_, err = exg.CancelOrder("999999999", liveSymbol, nil)
		wantCode(t, "cancel unknown", err, errs.CodeOrderNotFound)
		_, err = exg.FetchOrder(liveSymbol, "999999999", nil)
		wantCode(t, "fetch unknown", err, errs.CodeOrderNotFound)
		cid := "live" + strconv.FormatInt(time.Now().UnixNano(), 36)
		first, err := liveCreate(t, exg, "limit", "buy", amt, low, map[string]interface{}{banexg.ParamClientOrderId: cid})
		if err != nil {
			t.Fatal(err)
		}
		if first.ClientOrderID != cid {
			t.Errorf("client id not kept: %s", first.ClientOrderID)
		}
		_, err = liveCreate(t, exg, "limit", "buy", amt, low, map[string]interface{}{banexg.ParamClientOrderId: cid})
		wantCode(t, "duplicate client id", err, errs.CodeDuplicateRequest)
		_, _ = exg.CancelOrder(first.ID, liveSymbol, nil)
		// stale timestamp
		args := map[string]interface{}{"recvWindow": 1000, "timestamp": exg.MilliSeconds() - 60000}
		rsp := exg.RequestApiRetry(context.Background(), MethodPrivateGetAccount, args, 1)
		t.Logf("stale timestamp: %v", rsp.Error)
		wantCode(t, "timestamp", rsp.Error, errs.CodeExpired)
	})
}

func TestLiveAccount(t *testing.T) {
	exg := liveBinance(t, true)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if usdt := bal.Assets["USDT"]; usdt == nil || usdt.Total <= 0 || usdt.Free+usdt.Used != usdt.Total {
		t.Errorf("usdt balance: %+v", usdt)
	}
	// the testnet has no sapi: access info falls back to the balance payload
	acc, err := exg.FetchAccountAccess(map[string]interface{}{banexg.ParamBalance: bal})
	t.Logf("account access: %+v err=%v", acc, err)
	if err != nil || !acc.TradeKnown || !acc.TradeAllowed {
		t.Errorf("account access: %v %+v", err, acc)
	}
	// fee rates: the account reports commissionRates, the market carries the default fees
	m, _ := exg.GetMarket(liveSymbol)
	rates, _ := bal.Info.Map()["commissionRates"].(map[string]interface{})
	t.Logf("market fees maker=%v taker=%v account=%v", m.Maker, m.Taker, rates)
	if rates == nil || m.Taker <= 0 {
		t.Errorf("missing fee info")
	}
}

func recvTimeout[T any](ch chan T, d time.Duration) (T, bool) {
	select {
	case v := <-ch:
		return v, true
	case <-time.After(d):
		var zero T
		return zero, false
	}
}

func TestLiveWatchPublic(t *testing.T) {
	exg := liveBinance(t, false)
	defer exg.Close()
	obs, err := exg.WatchOrderBooks([]string{liveSymbol}, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{liveSymbol}, nil)
	if err != nil {
		t.Fatal(err)
	}
	klines, err := exg.WatchOHLCVs([][2]string{{liveSymbol, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ob, ok := recvTimeout(obs, 20*time.Second); !ok {
		t.Error("no order book update")
	} else if bid, _ := ob.Bids.Level(0); bid <= 0 || ob.Symbol != liveSymbol {
		t.Errorf("bad book %+v", ob)
	}
	// the testnet is quiet: a trade is not guaranteed, generate one with the private keys when available
	if key := os.Getenv("BANEXG_BINANCE_TEST_KEY"); key == "" {
		t.Log("no keys, skip trade/kline assertions")
		return
	}
	go func() {
		priv := liveBinance(t, true)
		q := liveQuote(t, priv)
		a := liveAmount(priv, q.ask)
		time.Sleep(time.Second)
		_, _ = priv.CreateOrder(liveSymbol, "market", "buy", a, 0, nil)
		_, _ = priv.CreateOrder(liveSymbol, "market", "sell", a, 0, nil)
	}()
	if tr, ok := recvTimeout(trades, 30*time.Second); !ok || tr.Price <= 0 || tr.Symbol != liveSymbol {
		t.Errorf("trade: %v %+v", ok, tr)
	}
	if k, ok := recvTimeout(klines, 70*time.Second); !ok || k.Symbol != liveSymbol || k.TimeFrame != "1m" || k.Close <= 0 {
		t.Errorf("kline: %v %+v", ok, k)
	}
}

func waitMyTrade(t *testing.T, ch chan *banexg.MyTrade, orderID, state string) *banexg.MyTrade {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case tr := <-ch:
			if tr.Order == orderID && tr.State == state {
				return tr
			}
		case <-deadline:
			t.Fatalf("no %s event for order %s", state, orderID)
		}
	}
}

func TestLiveWatchPrivate(t *testing.T) {
	exg := liveBinance(t, true)
	defer exg.Close()
	t.Cleanup(func() { liveCleanup(t, exg) })
	mine, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	balCh, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := recvTimeout(balCh, 10*time.Second); !ok || b.Assets["USDT"] == nil {
		t.Fatalf("initial balance snapshot: %v %+v", ok, b)
	}
	time.Sleep(time.Second)
	q := liveQuote(t, exg)
	amt := liveAmount(exg, q.ask)
	od, err := exg.CreateOrder(liveSymbol, "market", "buy", amt, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	// order events arrive as MyTrade too: NEW/CANCELED carry no fill, the fill carries the trade
	tr := waitMyTrade(t, mine, od.ID, banexg.OdStatusFilled)
	t.Logf("my trade: %+v fee=%+v", tr, tr.Fee)
	if tr.Symbol != liveSymbol || tr.Side != "buy" || tr.Amount != amt || tr.Price <= 0 || tr.ClientID != od.ClientOrderID || tr.Filled != amt {
		t.Errorf("my trade does not match REST order %+v", od)
	}
	if tr.ID == "" || tr.Fee == nil || tr.Fee.Currency != od.Fee.Currency {
		t.Errorf("fee currency mismatch: %+v vs %+v", tr.Fee, od.Fee)
	}
	if b, ok := recvTimeout(balCh, 10*time.Second); !ok || b.Assets["BTC"] == nil {
		t.Errorf("no balance push after fill: %v", ok)
	}
	// an open order then its cancel push must not produce a trade
	low := math.Round(q.bid*0.8*100) / 100
	lim, err := exg.CreateOrder(liveSymbol, "limit", "buy", liveAmount(exg, low), low, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.CancelOrder(lim.ID, liveSymbol, nil); err != nil {
		t.Fatal(err)
	}
	if b, ok := recvTimeout(balCh, 10*time.Second); !ok || b.Assets["USDT"] == nil {
		t.Errorf("no balance push after lock/unlock")
	}
	if ev := waitMyTrade(t, mine, lim.ID, banexg.OdStatusCanceled); ev.Amount != 0 || ev.Filled != 0 {
		t.Errorf("cancel event must not carry a fill: %+v", ev)
	}
	if _, err = exg.CreateOrder(liveSymbol, "market", "sell", amt, 0, nil); err != nil {
		t.Error(err)
	}
}

func TestLivePublic(t *testing.T) {
	exg := liveBinance(t, false)
	q := liveQuote(t, exg)
	tk, err := exg.FetchTicker(liveSymbol, nil)
	if err != nil || tk.Last <= 0 || tk.Symbol != liveSymbol || tk.High < tk.Low {
		t.Fatalf("ticker: %v %+v", err, tk)
	}
	if tk.Bid <= 0 || q.ask < q.bid {
		t.Errorf("quote: %+v ticker bid %v", q, tk.Bid)
	}
	ks, err := exg.FetchOHLCV(liveSymbol, "1m", 0, 5, nil)
	if err != nil || len(ks) != 5 {
		t.Fatalf("ohlcv: %v %d", err, len(ks))
	}
	for i, k := range ks {
		if k.Low > k.High || k.Volume < 0 || i > 0 && k.Time-ks[i-1].Time != 60000 {
			t.Errorf("bad kline %d %+v", i, k)
		}
	}
	old, err := exg.FetchOHLCV(liveSymbol, "1h", exg.MilliSeconds()-10*3600000, 3, nil)
	if err != nil || len(old) != 3 || old[0].Time < exg.MilliSeconds()-11*3600000 {
		t.Errorf("since page: %v %d", err, len(old))
	}
}
