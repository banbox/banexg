package deribit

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

// Private live tests run against the Deribit TESTNET only (test.deribit.com) with a testnet API key. They need
//
//	BANEXG_LIVE=1 DERIBIT_TEST_ID=<client id> DERIBIT_TEST_SECRET=<client secret>
//
// and are skipped otherwise. Orders use the minimum size; every test cancels its orders and flattens its
// positions on cleanup. Nothing here depends on other participants trading.

// retry runs fn and, on a transient connection failure, once more.
func retry[T any](fn func() (T, *errs.Error)) (T, *errs.Error) {
	res, err := fn()
	if err != nil && (err.Code == errs.CodeNetFail || err.Code == errs.CodeConnectFail || err.Code == errs.CodeTimeout) {
		time.Sleep(time.Second)
		return fn()
	}
	return res, err
}

func mustOk[T any](t *testing.T, what string, fn func() (T, *errs.Error)) T {
	t.Helper()
	res, err := retry(fn)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	return res
}

// privExchange builds a testnet exchange with the keys from the environment; the account is cleaned on exit.
func privExchange(t *testing.T) *Deribit {
	t.Helper()
	id, secret := os.Getenv("DERIBIT_TEST_ID"), os.Getenv("DERIBIT_TEST_SECRET")
	if os.Getenv("BANEXG_LIVE") != "1" || id == "" || secret == "" {
		t.Skip("set BANEXG_LIVE=1, DERIBIT_TEST_ID and DERIBIT_TEST_SECRET (testnet keys) to run private live tests")
	}
	log.Setup("info", "")
	exg, err := retry(func() (*Deribit, *errs.Error) {
		return New(map[string]interface{}{banexg.OptEnv: "test", banexg.OptApiKey: id, banexg.OptApiSecret: secret})
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	for _, key := range []string{HostRest, HostWs} {
		if host := exg.GetHost(key); !strings.Contains(host, "test.deribit.com") {
			t.Fatalf("refusing to run: %s host %q is not the testnet", key, host)
		}
	}
	mustOk(t, "load markets", func() (banexg.MarketMap, *errs.Error) { return exg.LoadMarkets(false, nil) })
	t.Cleanup(func() {
		flatten(t, exg)
		exg.Close()
	})
	return exg
}

// flatten cancels every open order and closes every position of the account.
func flatten(t *testing.T, exg *Deribit) {
	orders, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil {
		t.Errorf("cleanup open orders: %v", err)
	}
	for _, od := range orders {
		if _, err = exg.CancelOrder(od.ID, od.Symbol, nil); err != nil && err.Code == errs.CodeSystemBusy {
			t.Logf("cleanup: testnet engine cannot cancel %s: %v", od.ID, err) // a stuck testnet BTC_USDC order, not ours
		} else if err != nil {
			t.Errorf("cleanup cancel %s: %v", od.ID, err)
		}
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil {
		t.Errorf("cleanup positions: %v", err)
	}
	for _, p := range pos {
		side := banexg.OdSideSell
		if p.Side == banexg.PosSideShort {
			side = banexg.OdSideBuy
		}
		if _, err = exg.CreateOrder(p.Symbol, banexg.OdTypeMarket, side, p.Contracts, 0, map[string]interface{}{banexg.ParamReduceOnly: true}); err != nil {
			t.Errorf("cleanup close %s: %v", p.Symbol, err)
		}
	}
}

// farPrice is a limit price far from the market on the passive side that still passes the price band.
func farPrice(t *testing.T, exg *Deribit, symbol, side string, ratio float64) float64 {
	t.Helper()
	tk := mustOk(t, "ticker "+symbol, func() (*banexg.Ticker, *errs.Error) { return exg.FetchTicker(symbol, nil) })
	ref := tk.MarkPrice
	if ref <= 0 {
		ref = tk.Last
	}
	if side == banexg.OdSideBuy {
		return ref * (1 - ratio)
	}
	return ref * (1 + ratio)
}

func minAmount(t *testing.T, exg *Deribit, symbol string) float64 {
	t.Helper()
	m, err := exg.GetMarket(symbol)
	if err != nil {
		t.Fatal(err)
	}
	return m.Precision.Amount
}

func wantCode(t *testing.T, what string, err *errs.Error, code int) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected error code %d, got success", what, code)
	}
	t.Logf("%s -> code=%d %v", what, err.Code, err)
	if err.Code != code {
		t.Fatalf("%s: expected code %d got %d", what, code, err.Code)
	}
}

func TestLivePriv_AuthBalancePositions(t *testing.T) {
	exg := privExchange(t)
	bal := mustOk(t, "balance", func() (*banexg.Balances, *errs.Error) { return exg.FetchBalance(nil) })
	for _, cur := range []string{"BTC", "ETH", "USDC"} {
		a := bal.Assets[cur]
		if a == nil || a.Total <= 0 || a.Free <= 0 || a.Free > a.Total+1e-9 {
			t.Fatalf("balance %s: %+v", cur, a)
		}
		t.Logf("balance %s total=%v free=%v used=%v", cur, a.Total, a.Free, a.Used)
	}
	pos := mustOk(t, "positions", func() ([]*banexg.Position, *errs.Error) { return exg.FetchPositions(nil, nil) })
	t.Logf("open positions: %d", len(pos))
	// invalid credentials map to an auth error code
	bad, err := New(map[string]interface{}{banexg.OptEnv: "test", banexg.OptApiKey: "bad-id", banexg.OptApiSecret: "bad-secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	_, err = bad.FetchBalance(nil)
	wantCode(t, "bad credentials", err, errs.CodeAccKeyError)
}

// trades waits for a fill of orderID on ch.
func waitMyTrade(t *testing.T, ch chan *banexg.MyTrade, orderID string) *banexg.MyTrade {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case tr := <-ch:
			if tr.Order == orderID {
				return tr
			}
		case <-timeout:
			t.Fatalf("no ws trade for order %s", orderID)
			return nil
		}
	}
}

// pollTrades reads FetchMyTrades until a trade of the order shows up.
func pollTrades(t *testing.T, exg *Deribit, symbol, orderID string) *banexg.MyTrade {
	t.Helper()
	for i := 0; i < 10; i++ {
		trs := mustOk(t, "my trades", func() ([]*banexg.MyTrade, *errs.Error) { return exg.FetchMyTrades(symbol, 0, 20, nil) })
		for _, tr := range trs {
			if tr.Order == orderID {
				return tr
			}
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("no REST trade for order %s", orderID)
	return nil
}

func TestLivePriv_PerpOrdersAndFills(t *testing.T) {
	exg := privExchange(t)
	const sym = "BTC/USD:BTC"
	amt := minAmount(t, exg, sym)
	trades := mustOk(t, "watch my trades", func() (chan *banexg.MyTrade, *errs.Error) { return exg.WatchMyTrades(nil) })
	bals := mustOk(t, "watch balance", func() (chan *banexg.Balances, *errs.Error) { return exg.WatchBalance(nil) })
	<-bals // initial snapshot from REST
	time.Sleep(2 * time.Second)

	// resting limit: create / fetch / list / edit / cancel
	px := farPrice(t, exg, sym, banexg.OdSideBuy, 0.08)
	label := "bx" + time.Now().Format("150405")
	od := mustOk(t, "create limit", func() (*banexg.Order, *errs.Error) {
		return exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, amt, px, map[string]interface{}{banexg.ParamClientOrderId: label})
	})
	if od.Status != banexg.OdStatusOpen || od.Symbol != sym || od.Side != "buy" || od.Amount != amt || od.ClientOrderID != label || od.Type != banexg.OdTypeLimit {
		t.Fatalf("created order: %+v", od)
	}
	got := mustOk(t, "fetch order", func() (*banexg.Order, *errs.Error) { return exg.FetchOrder(sym, od.ID, nil) })
	if got.ID != od.ID || got.Price != od.Price || got.Status != banexg.OdStatusOpen || got.ClientOrderID != label || got.TimeInForce != banexg.TimeInForceGTC {
		t.Fatalf("fetched order %+v vs %+v", got, od)
	}
	for _, s := range []string{sym, ""} {
		open := mustOk(t, "open orders", func() ([]*banexg.Order, *errs.Error) { return exg.FetchOpenOrders(s, 0, 0, nil) })
		if len(open) != 1 || open[0].ID != od.ID {
			t.Fatalf("open orders(%q): %d", s, len(open))
		}
	}
	edited := mustOk(t, "edit", func() (*banexg.Order, *errs.Error) {
		return exg.EditOrder(sym, od.ID, banexg.OdSideBuy, amt*2, px*0.99, nil)
	})
	if edited.ID != od.ID || edited.Amount != amt*2 || edited.Price >= od.Price {
		t.Fatalf("edited order %+v", edited)
	}
	canceled := mustOk(t, "cancel", func() (*banexg.Order, *errs.Error) { return exg.CancelOrder(od.ID, sym, nil) })
	if canceled.Status != banexg.OdStatusCanceled || canceled.ID != od.ID {
		t.Fatalf("canceled order %+v", canceled)
	}
	got = mustOk(t, "fetch canceled", func() (*banexg.Order, *errs.Error) { return exg.FetchOrder(sym, od.ID, nil) })
	if got.Status != banexg.OdStatusCanceled {
		t.Fatalf("fetched canceled order %+v", got)
	}

	// market buy -> fills, position, then reduceOnly close
	buy := mustOk(t, "market buy", func() (*banexg.Order, *errs.Error) {
		return exg.CreateOrder(sym, banexg.OdTypeMarket, banexg.OdSideBuy, amt, 0, nil)
	})
	if buy.Status != banexg.OdStatusFilled || buy.Filled != amt || buy.Average <= 0 || len(buy.Trades) == 0 || buy.Cost != amt {
		t.Fatalf("market buy: %+v", buy)
	}
	if buy.Fee == nil || buy.Fee.Currency != "BTC" || buy.Fee.Cost <= 0 {
		t.Fatalf("order fee from fills: %+v", buy.Fee)
	}
	wsTr := waitMyTrade(t, trades, buy.ID)
	restTr := pollTrades(t, exg, sym, buy.ID)
	if wsTr.ID != restTr.ID || wsTr.Price != restTr.Price || wsTr.Amount != restTr.Amount || wsTr.Side != "buy" || wsTr.Symbol != sym {
		t.Fatalf("ws trade %+v != rest trade %+v", wsTr.Trade, restTr.Trade)
	}
	if restTr.Fee == nil || restTr.Fee.Currency != "BTC" || restTr.Cost != amt {
		t.Fatalf("trade fee/cost: %+v", restTr.Trade)
	}
	// one push per currency: wait for the BTC portfolio (the margin currency of the inverse perpetual)
	var btc *banexg.Asset
	for deadline := time.After(10 * time.Second); btc == nil; {
		select {
		case b := <-bals:
			btc = b.Assets["BTC"]
		case <-deadline:
			t.Fatal("no ws BTC portfolio push after fill")
		}
	}
	if rest := mustOk(t, "balance", func() (*banexg.Balances, *errs.Error) { return exg.FetchBalance(nil) }).Assets["BTC"]; btc.Total <= 0 || math.Abs(btc.Total-rest.Total) > 0.01 {
		t.Fatalf("ws balance %+v vs rest %+v", btc, rest)
	}
	pos := mustOk(t, "positions", func() ([]*banexg.Position, *errs.Error) { return exg.FetchPositions([]string{sym}, nil) })
	if len(pos) != 1 || pos[0].Side != banexg.PosSideLong || pos[0].Contracts != amt || pos[0].EntryPrice <= 0 || pos[0].Notional != amt {
		t.Fatalf("positions: %+v", pos)
	}
	closeOd := mustOk(t, "reduce-only close", func() (*banexg.Order, *errs.Error) {
		return exg.CreateOrder(sym, banexg.OdTypeMarket, banexg.OdSideSell, amt, 0, map[string]interface{}{banexg.ParamReduceOnly: true})
	})
	if closeOd.Status != banexg.OdStatusFilled || !closeOd.ReduceOnly {
		t.Fatalf("close order: %+v", closeOd)
	}
	pos = mustOk(t, "positions", func() ([]*banexg.Position, *errs.Error) { return exg.FetchPositions([]string{sym}, nil) })
	if len(pos) != 0 {
		t.Fatalf("position not closed: %+v", pos[0])
	}
	// reduceOnly with no position is rejected
	_, err := exg.CreateOrder(sym, banexg.OdTypeMarket, banexg.OdSideSell, amt, 0, map[string]interface{}{banexg.ParamReduceOnly: true})
	t.Logf("reduce-only without position -> %v", err)
	if err == nil {
		t.Fatal("reduce-only order without position must fail")
	}
}

func TestLivePriv_TimeInForceAndTriggers(t *testing.T) {
	exg := privExchange(t)
	const sym = "BTC/USD:BTC"
	amt := minAmount(t, exg, sym)
	px := farPrice(t, exg, sym, banexg.OdSideBuy, 0.08)
	create := func(odType, side string, price float64, params map[string]interface{}) *banexg.Order {
		t.Helper()
		return mustOk(t, "create "+odType, func() (*banexg.Order, *errs.Error) {
			return exg.CreateOrder(sym, odType, side, amt, price, params)
		})
	}
	po := create(banexg.OdTypeLimit, banexg.OdSideBuy, px, map[string]interface{}{banexg.ParamPostOnly: true})
	if !po.PostOnly || po.Status != banexg.OdStatusOpen {
		t.Fatalf("post only: %+v", po)
	}
	for _, tif := range []string{banexg.TimeInForceIOC, banexg.TimeInForceFOK} {
		od := create(banexg.OdTypeLimit, banexg.OdSideBuy, px, map[string]interface{}{banexg.ParamTimeInForce: tif})
		if od.Filled != 0 || od.Status != banexg.OdStatusCanceled || od.TimeInForce != tif {
			t.Fatalf("%s order: %+v", tif, od)
		}
	}
	// stop loss (sell below market) and take profit (buy below market) trigger orders stay untriggered
	stop := create(banexg.OdTypeLimit, banexg.OdSideSell, px*0.99, map[string]interface{}{banexg.ParamStopLossPrice: px})
	if stop.Status != banexg.OdStatusOpen || stop.Type != banexg.OdTypeStopLimit || stop.TriggerPrice <= 0 {
		t.Fatalf("stop limit: %+v", stop)
	}
	stopMkt := create(banexg.OdTypeMarket, banexg.OdSideSell, 0, map[string]interface{}{banexg.ParamStopLossPrice: px * 0.99, banexg.ParamTriggerBy: "mark"})
	if stopMkt.Type != banexg.OdTypeStopMarket || stopMkt.Status != banexg.OdStatusOpen {
		t.Fatalf("stop market: %+v", stopMkt)
	}
	tp := create(banexg.OdTypeLimit, banexg.OdSideBuy, px, map[string]interface{}{banexg.ParamTakeProfitPrice: px * 1.01})
	t.Logf("take profit: type=%s status=%s trigger=%v", tp.Type, tp.Status, tp.TriggerPrice)
	open := mustOk(t, "open orders", func() ([]*banexg.Order, *errs.Error) { return exg.FetchOpenOrders(sym, 0, 0, nil) })
	if len(open) != 4 {
		t.Fatalf("expected 4 open orders, got %d", len(open))
	}
	for _, od := range open {
		mustOk(t, "cancel", func() (*banexg.Order, *errs.Error) { return exg.CancelOrder(od.ID, sym, nil) })
	}
}

func TestLivePriv_OptionFutureSpot(t *testing.T) {
	exg := privExchange(t)
	// options (coin-margined and USDC): resting buy at the lowest allowed price, then cancel
	for _, inverse := range []bool{true, false} {
		o := nearOption(t, exg, inverse)
		tk := mustOk(t, "ticker", func() (*banexg.Ticker, *errs.Error) { return exg.FetchTicker(o.Symbol, nil) })
		od := mustOk(t, "option order "+o.Symbol, func() (*banexg.Order, *errs.Error) {
			return exg.CreateOrder(o.Symbol, banexg.OdTypeLimit, banexg.OdSideBuy, o.Precision.Amount, math.Max(tk.LowerLimit, o.Precision.Price), nil)
		})
		if od.Status != banexg.OdStatusOpen || od.Symbol != o.Symbol {
			t.Fatalf("option order: %+v", od)
		}
		mustOk(t, "cancel option", func() (*banexg.Order, *errs.Error) { return exg.CancelOrder(od.ID, o.Symbol, nil) })
	}
	opt := nearOption(t, exg, true)

	// greeks vs raw ticker values
	gs := mustOk(t, "greeks", func() ([]*banexg.OptionGreeks, *errs.Error) { return exg.FetchGreeks([]string{opt.Symbol}, nil) })
	tk := mustOk(t, "ticker", func() (*banexg.Ticker, *errs.Error) { return exg.FetchTicker(opt.Symbol, nil) })
	raw, _ := tk.Info.Map()["greeks"].(map[string]interface{})
	ivRaw, _ := tk.Info.Map()["mark_iv"].(float64)
	if len(gs) != 1 || raw == nil || math.Abs(gs[0].MarkIV*100-ivRaw) > 0.5 {
		t.Fatalf("greeks %+v vs ticker %+v", gs, tk.Info)
	}
	for name, got := range map[string]float64{"delta": gs[0].Delta, "gamma": gs[0].Gamma, "vega": gs[0].Vega, "theta": gs[0].Theta, "rho": gs[0].Rho} {
		if want, _ := raw[name].(float64); math.Abs(got-want) > math.Max(0.05*math.Abs(want), 0.01) { // the two calls are a moment apart
			t.Fatalf("greek %s: %v vs ticker %v", name, got, want)
		}
	}
	t.Logf("greeks %+v raw %v iv %v", *gs[0], raw, ivRaw)

	// dated future (inverse and linear): far resting buy
	for _, linear := range []bool{false, true} {
		var fut *banexg.Market
		for _, m := range exg.Markets {
			if m.Future && m.Active && m.Linear == linear && m.Base == "BTC" && m.Expiry > time.Now().UnixMilli()+48*3600*1000 && (fut == nil || m.Expiry < fut.Expiry) {
				fut = m
			}
		}
		if fut == nil {
			t.Logf("no dated BTC future (linear=%v) on testnet", linear)
			continue
		}
		px := farPrice(t, exg, fut.Symbol, banexg.OdSideBuy, 0.08)
		od := mustOk(t, "future order "+fut.Symbol, func() (*banexg.Order, *errs.Error) {
			return exg.CreateOrder(fut.Symbol, banexg.OdTypeLimit, banexg.OdSideBuy, fut.Precision.Amount, px, nil)
		})
		if od.Status != banexg.OdStatusOpen || od.Symbol != fut.Symbol {
			t.Fatalf("future order: %+v", od)
		}
		mustOk(t, "cancel future", func() (*banexg.Order, *errs.Error) { return exg.CancelOrder(od.ID, fut.Symbol, nil) })
	}

	// spot
	const spot = "BTC/USDT" // the testnet BTC_USDC spot engine rejects cancels (connection_not_ready)
	sm := minAmount(t, exg, spot)
	px := farPrice(t, exg, spot, banexg.OdSideBuy, 0.1)
	od := mustOk(t, "spot order", func() (*banexg.Order, *errs.Error) {
		return exg.CreateOrder(spot, banexg.OdTypeLimit, banexg.OdSideBuy, sm, px, nil)
	})
	if od.Status != banexg.OdStatusOpen || od.Symbol != spot {
		t.Fatalf("spot order: %+v", od)
	}
	mustOk(t, "cancel spot", func() (*banexg.Order, *errs.Error) { return exg.CancelOrder(od.ID, spot, nil) })
}

func TestLivePriv_Errors(t *testing.T) {
	exg := privExchange(t)
	const sym = "BTC/USD:BTC"
	amt := minAmount(t, exg, sym)
	px := farPrice(t, exg, sym, banexg.OdSideBuy, 0.05)
	_, err := exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, 1e8, px, nil)
	wantCode(t, "insufficient funds", err, errs.CodeInsufficientFunds)
	_, err = exg.CancelOrder("BTC-1", sym, nil)
	wantCode(t, "cancel unknown order", err, errs.CodeOrderNotFound)
	_, err = exg.FetchOrder(sym, "BTC-1", nil)
	wantCode(t, "fetch unknown order", err, errs.CodeOrderNotFound)
	// the adapter rounds amount and price, so bypass it with raw requests
	_, err = exg.RequestData("test", MethodBuy, map[string]interface{}{"instrument_name": "BTC-PERPETUAL", "amount": "15", "type": "limit", "price": "10000"})
	t.Logf("bad amount step -> %v", err)
	if err == nil {
		t.Fatal("amount not a multiple of the step must fail")
	}
	_, err = exg.RequestData("test", MethodBuy, map[string]interface{}{"instrument_name": "BTC-PERPETUAL", "amount": amt, "type": "limit", "price": "10000.03"})
	t.Logf("bad price tick -> %v", err)
	_, err = exg.RequestData("test", MethodBuy, map[string]interface{}{"instrument_name": "NOPE-PERPETUAL", "amount": amt, "type": "market"})
	t.Logf("unknown instrument -> %v", err)
	// duplicate labels
	label := "dup" + time.Now().Format("150405")
	var ids []string
	for i := 0; i < 2; i++ {
		od, err := exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, amt, px, map[string]interface{}{banexg.ParamClientOrderId: label})
		t.Logf("order with duplicate label #%d -> err=%v", i, err)
		if od != nil {
			ids = append(ids, od.ID)
		}
	}
	for _, id := range ids {
		exg.CancelOrder(id, sym, nil)
	}
}

func TestLivePriv_History(t *testing.T) {
	exg := privExchange(t)
	const sym = "BTC/USD:BTC"
	amt := minAmount(t, exg, sym)
	start := time.Now().UnixMilli() - 1000
	for i := 0; i < 2; i++ { // two round trips -> 4 fills and 4 orders
		mustOk(t, "buy", func() (*banexg.Order, *errs.Error) {
			return exg.CreateOrder(sym, banexg.OdTypeMarket, banexg.OdSideBuy, amt, 0, nil)
		})
		mustOk(t, "sell", func() (*banexg.Order, *errs.Error) {
			return exg.CreateOrder(sym, banexg.OdTypeMarket, banexg.OdSideSell, amt, 0, nil)
		})
	}
	time.Sleep(3 * time.Second)
	trs := mustOk(t, "trades since", func() ([]*banexg.MyTrade, *errs.Error) { return exg.FetchMyTrades(sym, start, 0, nil) })
	if len(trs) < 4 {
		t.Fatalf("trades since start: %d", len(trs))
	}
	for i := 1; i < len(trs); i++ {
		if trs[i].Timestamp < trs[i-1].Timestamp {
			t.Fatal("trades not ascending")
		}
	}
	first2 := mustOk(t, "trades limit", func() ([]*banexg.MyTrade, *errs.Error) { return exg.FetchMyTrades(sym, start, 2, nil) })
	if len(first2) != 2 || first2[0].ID != trs[0].ID || first2[1].ID != trs[1].ID {
		t.Fatalf("since+limit page: %d", len(first2))
	}
	last2 := mustOk(t, "trades newest", func() ([]*banexg.MyTrade, *errs.Error) { return exg.FetchMyTrades(sym, 0, 2, nil) })
	if len(last2) != 2 || last2[1].ID != trs[len(trs)-1].ID {
		t.Fatalf("newest page: %+v", last2)
	}
	until := trs[1].Timestamp
	upto := mustOk(t, "trades until", func() ([]*banexg.MyTrade, *errs.Error) {
		return exg.FetchMyTrades(sym, start, 0, map[string]interface{}{banexg.ParamUntil: until})
	})
	for _, tr := range upto {
		if tr.Timestamp > until {
			t.Fatalf("trade after until: %d > %d", tr.Timestamp, until)
		}
	}
	// a since older than the recent window also reads the historical data
	old := mustOk(t, "trades 3d", func() ([]*banexg.MyTrade, *errs.Error) {
		return exg.FetchMyTrades(sym, time.Now().Add(-72*time.Hour).UnixMilli(), 0, nil)
	})
	if len(old) < len(trs) {
		t.Fatalf("3d window returned %d < %d", len(old), len(trs))
	}
	ods := mustOk(t, "orders since", func() ([]*banexg.Order, *errs.Error) { return exg.FetchOrders(sym, start, 0, nil) })
	filled := 0
	for i, od := range ods { // earlier tests' cancelled orders may fall into the window; the 4 market orders must be there
		if i > 0 && od.Timestamp < ods[i-1].Timestamp {
			t.Fatal("orders not ascending")
		}
		if od.Status == banexg.OdStatusFilled {
			filled++
		}
	}
	if filled < 4 {
		t.Fatalf("filled orders since start: %d of %d", filled, len(ods))
	}
	two := mustOk(t, "orders limit", func() ([]*banexg.Order, *errs.Error) { return exg.FetchOrders(sym, 0, 2, nil) })
	if len(two) != 2 || two[1].ID != ods[len(ods)-1].ID {
		t.Fatalf("orders limit: %d", len(two))
	}
	t.Logf("history: %d trades (3d: %d), %d orders", len(trs), len(old), len(ods))
}

// TestLivePriv_WsReauthLong keeps a private stream open past the 15 minute token lifetime (re-authentication runs every
// 10 minutes) and then checks that a fill is still pushed. Slow: needs BANEXG_LIVE_LONG=1.
func TestLivePriv_WsReauthLong(t *testing.T) {
	if os.Getenv("BANEXG_LIVE_LONG") != "1" {
		t.Skip("set BANEXG_LIVE_LONG=1 for the 17 minute re-authentication test")
	}
	exg := privExchange(t)
	const sym = "BTC/USD:BTC"
	amt := minAmount(t, exg, sym)
	trades := mustOk(t, "watch my trades", func() (chan *banexg.MyTrade, *errs.Error) { return exg.WatchMyTrades(nil) })
	time.Sleep(17 * time.Minute)
	od := mustOk(t, "market buy", func() (*banexg.Order, *errs.Error) {
		return exg.CreateOrder(sym, banexg.OdTypeMarket, banexg.OdSideBuy, amt, 0, nil)
	})
	waitMyTrade(t, trades, od.ID)
}
