package okx

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

// demoTradingFlow places only minimum-size orders on OKX Demo Trading and always cancels/closes them afterwards.
func TestLiveDemoTradingFlow(t *testing.T) {
	exg := liveDemo(t, true)
	if _, err := exg.LoadMarkets(true, nil); err != nil {
		t.Fatal(err)
	}
	acc, err := exg.FetchAccountAccess(nil)
	t.Logf("access %+v err %v", acc, err)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	for k, a := range bal.Assets {
		if a.Total > 0 {
			t.Logf("asset %s total=%v free=%v used=%v", k, a.Total, a.Free, a.Used)
		}
	}
	syms := []string{"BTC/USDT"}
	if acc != nil && acc.AcctLv != "1" { // derivatives need the demo account switched from spot mode in the web UI
		syms = append(syms, "BTC/USDT:USDT")
	}
	for _, sym := range syms {
		t.Run(sym, func(t *testing.T) { liveLimitLifecycle(t, exg, sym) })
	}
}

func liveLimitLifecycle(t *testing.T, exg *OKX, symbol string) {
	m, _ := exg.GetMarket(symbol)
	tk, err := exg.FetchTicker(symbol, nil)
	if err != nil {
		t.Fatal(err)
	}
	amt := m.Limits.Amount.Min
	if m.Contract {
		amt = amt * m.ContractSize
	}
	price := tk.Bid * 0.8
	cid := fmt.Sprintf("bx%d", time.Now().UnixNano()%1e12)
	od, err := exg.CreateOrder(symbol, banexg.OdTypeLimit, banexg.OdSideBuy, amt, price, map[string]interface{}{banexg.ParamClientOrderId: cid})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Logf("created id=%s status=%s amount=%v price=%v cid=%s", od.ID, od.Status, od.Amount, od.Price, od.ClientOrderID)
	defer func() { _, _ = exg.CancelOrder(od.ID, symbol, nil) }()
	got, err := exg.FetchOrder(symbol, od.ID, nil)
	if err != nil || got.ID != od.ID {
		t.Fatalf("fetch: %v %+v", err, got)
	}
	t.Logf("fetched status=%s amount=%v price=%v filled=%v", got.Status, got.Amount, got.Price, got.Filled)
	open, err := exg.FetchOpenOrders(symbol, 0, 0, nil)
	t.Logf("open orders %d err %v", len(open), err)
	ed, err := exg.EditOrder(symbol, od.ID, banexg.OdSideBuy, amt, price*0.99, nil)
	if err != nil {
		t.Errorf("edit: %v", err)
	} else {
		t.Logf("edited id=%s price=%v", ed.ID, ed.Price)
		time.Sleep(time.Second)
		if chk, _ := exg.FetchOrder(symbol, od.ID, nil); chk == nil || math.Abs(chk.Price-ed.Price) > m.Precision.Price {
			t.Errorf("amend not visible, fetched %+v want price %v", chk, ed.Price)
		}
	}
	cn, err := exg.CancelOrder(od.ID, symbol, nil)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	t.Logf("cancel status=%s", cn.Status)
	got, err = exg.FetchOrder(symbol, od.ID, nil)
	t.Logf("after cancel status=%v err %v", got.Status, err)
	_, err = exg.CancelOrder(od.ID, symbol, nil)
	t.Logf("cancel again err: %v", err)
}

func TestLiveDemoSpotFills(t *testing.T) {
	exg := liveDemo(t, true)
	if _, err := exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	const sym = "BTC/USDT"
	m, _ := exg.GetMarket(sym)
	amt := m.Limits.Amount.Min
	tk, _ := exg.FetchTicker(sym, nil)
	trades, terr := exg.WatchMyTrades(nil)
	t.Logf("watch mytrades err %v", terr)
	bals, berr := exg.WatchBalance(nil)
	t.Logf("watch balance err %v", berr)
	start := time.Now().UnixMilli() - 1000

	// market buy then sell back
	buy, err := exg.CreateOrder(sym, banexg.OdTypeMarket, banexg.OdSideBuy, amt, 0, nil)
	if err != nil {
		t.Fatalf("market buy: %v", err)
	}
	time.Sleep(time.Second)
	got, err := exg.FetchOrder(sym, buy.ID, nil)
	t.Logf("market buy: status=%s filled=%v avg=%v cost=%v fee=%+v err=%v", got.Status, got.Filled, got.Average, got.Cost, got.Fee, err)
	sell, err := exg.CreateOrder(sym, banexg.OdTypeMarket, banexg.OdSideSell, got.Filled, 0, nil)
	if err != nil {
		t.Fatalf("market sell: %v", err)
	}
	time.Sleep(time.Second)
	got, err = exg.FetchOrder(sym, sell.ID, nil)
	t.Logf("market sell: status=%s filled=%v avg=%v fee=%+v err=%v", got.Status, got.Filled, got.Average, got.Fee, err)

	// ws pushes
	for i := 0; i < 2; i++ {
		select {
		case mt := <-trades:
			t.Logf("ws mytrade %s %s amt=%v px=%v order=%s maker=%v", mt.Symbol, mt.Side, mt.Amount, mt.Price, mt.Order, mt.Maker)
		case <-time.After(10 * time.Second):
			t.Errorf("no ws mytrade push")
		}
	}
	select {
	case b := <-bals:
		t.Logf("ws balance push assets=%d", len(b.Assets))
	case <-time.After(5 * time.Second):
		t.Errorf("no ws balance push")
	}

	// post-only crossing, IOC far, FOK far
	_, err = exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, amt, tk.Ask*1.01, map[string]interface{}{banexg.ParamPostOnly: true})
	t.Logf("post-only crossing: %v", err)
	ioc, err := exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, amt, tk.Bid*0.8, map[string]interface{}{banexg.ParamTimeInForce: banexg.TimeInForceIOC})
	if err == nil {
		time.Sleep(500 * time.Millisecond)
		o, _ := exg.FetchOrder(sym, ioc.ID, nil)
		t.Logf("IOC far: status=%s type=%s", o.Status, o.Type)
	} else {
		t.Errorf("ioc: %v", err)
	}
	fok, err := exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, amt, tk.Bid*0.8, map[string]interface{}{banexg.ParamTimeInForce: banexg.TimeInForceFOK})
	if err == nil {
		time.Sleep(500 * time.Millisecond)
		o, _ := exg.FetchOrder(sym, fok.ID, nil)
		t.Logf("FOK far: status=%s type=%s", o.Status, o.Type)
	} else {
		t.Errorf("fok: %v", err)
	}
	po, err := exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, amt, tk.Bid*0.8, map[string]interface{}{banexg.ParamPostOnly: true})
	if err == nil {
		o, _ := exg.FetchOrder(sym, po.ID, nil)
		t.Logf("post-only far: status=%s type=%s postOnly=%v", o.Status, o.Type, o.PostOnly)
		_, _ = exg.CancelOrder(po.ID, sym, nil)
	} else {
		t.Errorf("post-only far: %v", err)
	}

	// algo: stop-loss sell (trigger below market) and take-profit
	for _, c := range []struct {
		odType string
		p      map[string]interface{}
	}{
		{banexg.OdTypeStopMarket, map[string]interface{}{banexg.ParamStopLossPrice: tk.Bid * 0.7}},
		{banexg.OdTypeTakeProfitMarket, map[string]interface{}{banexg.ParamTakeProfitPrice: tk.Ask * 1.3}},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamTriggerPrice: tk.Bid * 0.75}},
	} {
		od, err := exg.CreateOrder(sym, c.odType, banexg.OdSideSell, amt, 0, c.p)
		if err != nil {
			t.Errorf("algo %s: create err %v", c.odType, err)
			continue
		}
		time.Sleep(time.Second) // a fresh algo order is not readable immediately
		o, ferr := exg.FetchOrder(sym, od.ID, nil)
		if ferr != nil || o.Status != banexg.OdStatusOpen {
			t.Errorf("algo %s: fetch %+v err=%v", c.odType, o, ferr)
		} else {
			t.Logf("algo %s: id=%s status=%s trigger=%v sl=%v tp=%v", c.odType, od.ID, o.Status, o.TriggerPrice, o.StopLossPrice, o.TakeProfitPrice)
		}
		algos, aerr := exg.FetchOpenOrders(sym, 0, 0, map[string]interface{}{banexg.ParamAlgoOrder: true})
		t.Logf("open algo orders %d err %v", len(algos), aerr)
		c, cerr := exg.CancelOrder(od.ID, sym, nil)
		t.Logf("algo cancel: %v err=%v", c != nil, cerr)
	}
	hist, herr := exg.FetchOrders(sym, start, 0, map[string]interface{}{banexg.ParamAlgoOrder: true})
	t.Logf("algo history since start: %d err %v", len(hist), herr)

	// errors
	_, err = exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, 1, tk.Bid*0.8, nil)
	t.Logf("insufficient balance: %v", err)
	_, err = exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, amt/10, tk.Bid*0.8, nil)
	t.Logf("below min size: %v", err)
	_, err = exg.CancelOrder("1", sym, nil)
	t.Logf("cancel unknown: %v", err)
	cid := fmt.Sprintf("dup%d", time.Now().UnixNano()%1e12)
	dp := map[string]interface{}{banexg.ParamClientOrderId: cid}
	first, err := exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, amt, tk.Bid*0.8, dp)
	if err == nil {
		_, err = exg.CreateOrder(sym, banexg.OdTypeLimit, banexg.OdSideBuy, amt, tk.Bid*0.8, dp)
		t.Logf("duplicate clOrdId: %v", err)
		_, _ = exg.CancelOrder(first.ID, sym, nil)
	}

	// history pagination
	all, err := exg.FetchOrders(sym, start, 0, nil)
	t.Logf("orders since start: %d err %v", len(all), err)
	lim, err := exg.FetchOrders(sym, 0, 3, nil)
	t.Logf("orders limit 3: %d err %v", len(lim), err)
	un, err := exg.FetchOrders(sym, start, 0, map[string]interface{}{banexg.ParamUntil: time.Now().UnixMilli()})
	t.Logf("orders since+until: %d err %v", len(un), err)
	inc, err := exg.FetchIncomeHistory("", sym, start, 0, nil)
	t.Logf("bills since start: %d err %v", len(inc), err)
	pos, err := exg.FetchPositions(nil, nil)
	t.Logf("positions %d err %v", len(pos), err)
	open, err := exg.FetchOpenOrders("", 0, 0, nil)
	t.Logf("open orders left %d err %v", len(open), err)
	for _, o := range open {
		_, _ = exg.CancelOrder(o.ID, o.Symbol, nil)
	}
}
