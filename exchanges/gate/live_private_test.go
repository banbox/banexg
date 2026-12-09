package gate

import (
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Private live tests run against the Gate TESTNET only. They need BANEXG_LIVE=1 plus the testnet key pair in
// GATE_TEST_KEY / GATE_TEST_SECRET (read at runtime, never stored). Env=test is forced, so the key is never sent
// to production hosts.
func testnetExchange(t *testing.T) *Gate {
	t.Helper()
	banexgtest.LiveOnly(t, "GATE_TEST_KEY", "GATE_TEST_SECRET")
	return testnetPublic(t, os.Getenv("GATE_TEST_KEY"), os.Getenv("GATE_TEST_SECRET"))
}

// testnetPublic builds a testnet exchange (keys may be empty for public-only tests).
func testnetPublic(t *testing.T, key, secret string) *Gate {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	opts := map[string]interface{}{banexg.OptEnv: "test"}
	if key != "" {
		opts[banexg.OptApiKey], opts[banexg.OptApiSecret] = key, secret
	}
	var exg *Gate
	var err *errs.Error
	for i := 0; i < 2; i++ { // one retry for transient connection failures
		if exg, err = New(opts); err == nil {
			if _, err = exg.LoadMarkets(false, nil); err == nil {
				break
			}
		}
	}
	if err != nil {
		t.Fatalf("testnet init: %v", err)
	}
	if !strings.Contains(exg.GetHost(HostRest), "testnet") {
		t.Fatalf("not a testnet host: %s", exg.GetHost(HostRest))
	}
	return exg
}

// TestTestnet_Account covers balances, account detection, position mode and fees per market type.
func TestTestnet_Account(t *testing.T) {
	exg := testnetExchange(t)
	b, err := exg.FetchBalance(linArgs)
	if err != nil || b.Assets["USDT"] == nil || b.Assets["USDT"].Total <= 0 {
		t.Errorf("linear balance: %v %+v", err.Short(), b)
	}
	if _, err = exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}); err != nil {
		t.Errorf("spot balance: %v", err.Short())
	}
	if dual, err := exg.isDualMode(map[string]interface{}{}, SettleUSDT); err != nil || dual {
		t.Errorf("expected one-way mode: dual=%v %v", dual, err.Short())
	}
	if info, err := exg.accInfo(""); err != nil || info.UserId == 0 {
		t.Errorf("account info: %v %+v", err.Short(), info)
	}
	if m, _ := exg.GetMarket(symLin); m.Taker <= 0 { // maker may be a rebate (negative)
		t.Errorf("fees: taker=%v maker=%v", m.Taker, m.Maker)
	}
	// the testnet serves neither the BTC-settled futures nor their balances
	if _, err = exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketInverse}); err == nil {
		t.Errorf("inverse balance unexpectedly served")
	}
}

var linArgs = map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear}

// cleanup cancels every open order and flattens positions on the testnet linear account.
func cleanup(t *testing.T, exg *Gate) {
	t.Helper()
	if ods, err := exg.FetchOpenOrders("", 0, 0, linArgs); err != nil {
		t.Errorf("cleanup open orders: %v", err)
	} else {
		for _, od := range ods {
			if _, err = exg.CancelOrder(od.ID, od.Symbol, nil); err != nil {
				t.Errorf("cleanup cancel %s: %v", od.ID, err)
			}
		}
	}
	if ods, err := exg.FetchOpenOrders("", 0, 0, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear, banexg.ParamAlgoOrder: true}); err == nil {
		for _, od := range ods {
			_, _ = exg.CancelOrder(od.ID, od.Symbol, map[string]interface{}{banexg.ParamAlgoOrder: true})
		}
	}
	ps, err := exg.FetchPositions(nil, linArgs)
	if err != nil {
		t.Errorf("cleanup positions: %v", err)
	}
	for _, p := range ps {
		side := banexg.OdSideSell
		if p.Side == banexg.PosSideShort {
			side = banexg.OdSideBuy
		}
		if _, err = exg.CreateOrder(p.Symbol, banexg.OdTypeMarket, side, p.Contracts, 0,
			map[string]interface{}{banexg.ParamReduceOnly: true}); err != nil {
			t.Errorf("cleanup close %s: %v", p.Symbol, err)
		}
	}
}

func TestTestnet_LinearOrders(t *testing.T) {
	exg := testnetExchange(t)
	cleanup(t, exg)
	defer cleanup(t, exg)
	m, _ := exg.GetMarket(symLin)
	minAmt := m.Limits.Amount.Min
	ob, err := exg.FetchOrderBook(symLin, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	bid := ob.Bids.Price[0]
	far := math.Floor(bid*0.9/m.Precision.Price) * m.Precision.Price
	cid := "bx" + strconv.FormatInt(time.Now().UnixNano()%1e12, 10)

	od, err := exg.CreateOrder(symLin, banexg.OdTypeLimit, banexg.OdSideBuy, minAmt, far, map[string]interface{}{banexg.ParamClientOrderId: cid})
	if err != nil {
		t.Fatalf("create limit: %v", err)
	}
	t.Logf("created %+v", *od)
	if od.Status != banexg.OdStatusOpen || od.Amount != minAmt || od.Price != far || od.Symbol != symLin {
		t.Errorf("created order mismatch: %+v", *od)
	}
	if got, err := exg.FetchOrder(symLin, od.ID, nil); err != nil || got.ID != od.ID || got.ClientOrderID != "t-"+cid {
		t.Errorf("fetch by id: %v %+v", err, got)
	}
	if got, err := exg.FetchOrder(symLin, "", map[string]interface{}{banexg.ParamClientOrderId: cid}); err != nil || got.ID != od.ID {
		t.Errorf("fetch by client id: %v %+v", err, got)
	}
	if ods, err := exg.FetchOpenOrders(symLin, 0, 0, nil); err != nil || len(ods) != 1 || ods[0].ID != od.ID {
		t.Errorf("open orders: %v %v", err, ods)
	}
	far2 := far - 10*m.Precision.Price
	ed, err := exg.EditOrder(symLin, od.ID, banexg.OdSideBuy, 0, far2, nil)
	if err != nil {
		t.Errorf("edit: %v", err)
	} else {
		t.Logf("edited %+v", *ed)
		if math.Abs(ed.Price-far2) > 1e-9 {
			t.Errorf("edit price %v want %v", ed.Price, far2)
		}
	}
	cn, err := exg.CancelOrder(od.ID, symLin, nil)
	if err != nil || cn.Status != banexg.OdStatusCanceled {
		t.Errorf("cancel: %v %+v", err, cn)
	}
	_, err = exg.CancelOrder(od.ID, symLin, nil)
	wantCode(t, "cancel again", err, errs.CodeOrderNotFound)
	if got, err := exg.FetchOrder(symLin, od.ID, nil); err != nil || got.Status != banexg.OdStatusCanceled {
		t.Errorf("fetch canceled: %v %+v", err, got)
	}

	// IOC must come back canceled without a fill; FOK and crossing post-only are rejected (see FundingAndErrors)
	ioc, err := exg.CreateOrder(symLin, banexg.OdTypeLimit, banexg.OdSideBuy, minAmt, far, map[string]interface{}{banexg.ParamTimeInForce: "IOC"})
	if err != nil || ioc.Status != banexg.OdStatusCanceled || ioc.Filled != 0 || ioc.TimeInForce != "IOC" {
		t.Errorf("ioc: %v %+v", err.Short(), ioc)
	}
	po, err := exg.CreateOrder(symLin, banexg.OdTypeLimit, banexg.OdSideBuy, minAmt, far, map[string]interface{}{banexg.ParamPostOnly: true})
	if err != nil || po.Status != banexg.OdStatusOpen || !po.PostOnly {
		t.Errorf("post-only resting: %v %+v", err.Short(), po)
	}
	cleanup(t, exg)
}

func TestTestnet_LinearFills(t *testing.T) {
	exg := testnetExchange(t)
	cleanup(t, exg)
	defer cleanup(t, exg)
	m, _ := exg.GetMarket(symLin)
	minAmt := m.Limits.Amount.Min
	start := time.Now().UnixMilli() - 2000
	if _, err := exg.SetLeverage(5, symLin, map[string]interface{}{banexg.ParamMarginMode: banexg.MarginIsolated}); err != nil {
		t.Errorf("set leverage: %v", err.Short())
	}
	od, err := exg.CreateOrder(symLin, banexg.OdTypeMarket, banexg.OdSideBuy, minAmt, 0, nil)
	if err != nil {
		t.Fatalf("market buy: %v", err.Short())
	}
	t.Logf("market buy: status=%s filled=%v avg=%v type=%s tif=%s fee=%+v", od.Status, od.Filled, od.Average, od.Type, od.TimeInForce, od.Fee)
	if od.Status != banexg.OdStatusFilled || od.Filled != minAmt || od.Average <= 0 {
		t.Errorf("market buy not filled: %+v", *od)
	}
	ps, err := exg.FetchPositions([]string{symLin}, nil)
	if err != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %v", err, ps)
	}
	p := ps[0]
	t.Logf("position %+v", *p)
	if p.Side != banexg.PosSideLong || p.Contracts != m.ContractSize || p.ContractSize != m.ContractSize || p.Leverage != 5 || !p.Isolated || p.EntryPrice <= 0 {
		t.Errorf("position mismatch %+v", *p)
	}
	var trs []*banexg.MyTrade
	for i := 0; i < 10 && len(trs) == 0; i++ { // my_trades_timerange lags the fill by up to a second
		time.Sleep(500 * time.Millisecond)
		if trs, err = exg.FetchMyTrades(symLin, start, 0, nil); err != nil {
			t.Fatalf("my trades: %v", err.Short())
		}
	}
	if len(trs) == 0 {
		t.Fatalf("no fills returned for the market order")
	}
	for _, tr := range trs {
		t.Logf("trade %s order=%s side=%s amt=%v px=%v cost=%v maker=%v fee=%+v filled=%v", tr.ID, tr.Order, tr.Side, tr.Amount, tr.Price, tr.Cost, tr.Maker, tr.Fee, tr.Filled)
	}
	if tr := trs[len(trs)-1]; tr.Order != od.ID || tr.Side != "buy" || tr.Amount != minAmt || tr.Fee == nil {
		t.Errorf("last trade mismatch: %+v", *tr)
	}

	// stop-loss / take-profit trigger orders on the open long
	last := od.Average
	slPx, tpPx := math.Round(last*0.8), math.Round(last*1.2)
	sl, err := exg.CreateOrder(symLin, banexg.OdTypeMarket, banexg.OdSideSell, minAmt, 0, map[string]interface{}{banexg.ParamStopLossPrice: slPx})
	if err != nil {
		t.Errorf("stop loss: %v", err.Short())
	} else {
		t.Logf("sl %+v", *sl)
		got, err := exg.FetchOrder(symLin, sl.ID, nil)
		if err != nil || got.Status != banexg.OdStatusOpen || got.StopLossPrice != slPx || !got.ReduceOnly {
			t.Errorf("fetch sl: %v %+v", err, got)
		}
		ods, err := exg.FetchOpenOrders(symLin, 0, 0, map[string]interface{}{banexg.ParamAlgoOrder: true})
		if err != nil || len(ods) != 1 || ods[0].ID != sl.ID {
			t.Errorf("open trigger orders: %v %v", err, ods)
		}
		if c, err := exg.CancelOrder(sl.ID, symLin, nil); err != nil || c.Status != banexg.OdStatusCanceled {
			t.Errorf("cancel sl: %v %+v", err, c)
		}
	}
	tp, err := exg.CreateOrder(symLin, banexg.OdTypeLimit, banexg.OdSideSell, minAmt, tpPx, map[string]interface{}{banexg.ParamTakeProfitPrice: tpPx})
	if err != nil {
		t.Errorf("take profit: %v", err.Short())
	} else {
		t.Logf("tp %+v", *tp)
		if got, err := exg.FetchOrder(symLin, tp.ID, nil); err != nil || got.Status != banexg.OdStatusOpen || got.TakeProfitPrice != tpPx {
			t.Errorf("fetch tp: %v %+v", err, got)
		}
		if c, err := exg.CancelOrder(tp.ID, symLin, nil); err != nil || c.Status != banexg.OdStatusCanceled {
			t.Errorf("cancel tp: %v %+v", err, c)
		}
	}

	cl, err := exg.CreateOrder(symLin, banexg.OdTypeMarket, banexg.OdSideSell, minAmt, 0, map[string]interface{}{banexg.ParamReduceOnly: true})
	if err != nil || cl.Status != banexg.OdStatusFilled || !cl.ReduceOnly {
		t.Fatalf("reduce-only close: %v %+v", err, cl)
	}
	if ps, err = exg.FetchPositions([]string{symLin}, nil); err != nil || len(ps) != 0 {
		t.Errorf("position not flat: %v %v", err, ps)
	}
	_, err = exg.CreateOrder(symLin, banexg.OdTypeMarket, banexg.OdSideSell, minAmt, 0, map[string]interface{}{banexg.ParamReduceOnly: true})
	t.Logf("reduceOnly flat -> %v", err.Short())
	if err == nil {
		t.Errorf("reduce-only without position accepted")
	}
}

func TestTestnet_PrivateWs(t *testing.T) {
	exg := testnetExchange(t)
	cleanup(t, exg)
	defer cleanup(t, exg)
	defer exg.Close()
	m, _ := exg.GetMarket(symLin)
	minAmt := m.Limits.Amount.Min
	trades, err := exg.WatchMyTrades(linArgs)
	if err != nil {
		t.Fatalf("watch my trades: %v", err.Short())
	}
	bals, err := exg.WatchBalance(linArgs)
	if err != nil {
		t.Fatalf("watch balance: %v", err.Short())
	}
	poss, err := exg.WatchPositions(linArgs)
	if err != nil {
		t.Fatalf("watch positions: %v", err.Short())
	}
	time.Sleep(2 * time.Second) // let the subscriptions settle
	od, err := exg.CreateOrder(symLin, banexg.OdTypeMarket, banexg.OdSideBuy, minAmt, 0, nil)
	if err != nil {
		t.Fatalf("market buy: %v", err.Short())
	}
	var gotTrade, gotPos, gotBal bool
	timeout := time.After(15 * time.Second)
	for !(gotTrade && gotPos && gotBal) {
		select {
		case tr := <-trades:
			t.Logf("ws trade %+v fee=%+v", tr.Trade, tr.Fee)
			if tr.Order == od.ID && tr.Amount == minAmt {
				gotTrade = tr.Symbol == symLin && tr.Side == banexg.OdSideBuy && tr.Price == od.Average
			}
		case ps := <-poss:
			for _, p := range ps {
				t.Logf("ws position %s side=%s contracts=%v entry=%v", p.Symbol, p.Side, p.Contracts, p.EntryPrice)
				gotPos = gotPos || p.Symbol == symLin && p.Contracts > 0 && p.EntryPrice == od.Average
			}
		case b := <-bals:
			a := b.Assets["USDT"]
			t.Logf("ws balance %+v", a)
			gotBal = gotBal || a != nil && a.Total > 100
		case <-timeout:
			t.Fatalf("ws push timeout: trade=%v position=%v balance=%v", gotTrade, gotPos, gotBal)
		}
	}
	cleanup(t, exg)
}

func TestTestnet_History(t *testing.T) {
	exg := testnetExchange(t)
	ods, err := exg.FetchOrders(symLin, 0, 3, nil)
	if err != nil || len(ods) != 3 {
		t.Fatalf("orders limit: %v %d", err.Short(), len(ods))
	}
	for _, od := range ods {
		t.Logf("order %s ts=%d status=%s type=%s side=%s", od.ID, od.Timestamp, od.Status, od.Type, od.Side)
	}
	all, err := exg.FetchOrders(symLin, 0, 0, nil)
	t.Logf("all finished orders: %d %v", len(all), err.Short())
	trs, err := exg.FetchMyTrades(symLin, 0, 3, nil)
	if err != nil || len(trs) != 3 || trs[0].Timestamp > trs[2].Timestamp {
		t.Fatalf("trades limit: %v %v", err.Short(), len(trs))
	}
	mid := trs[1].Timestamp
	rng, err := exg.FetchMyTrades(symLin, mid, 0, map[string]interface{}{banexg.ParamUntil: trs[2].Timestamp})
	t.Logf("range [%d,%d] -> %d %v", mid, trs[2].Timestamp, len(rng), err.Short())
	for _, tr := range rng {
		if tr.Timestamp/1000 < mid/1000 || tr.Timestamp/1000 > trs[2].Timestamp/1000 {
			t.Errorf("trade %d outside range", tr.Timestamp)
		}
	}
	first, err := exg.FetchMyTrades(symLin, mid, 1, nil)
	if err != nil || len(first) != 1 || first[0].Timestamp/1000 < mid/1000 {
		t.Errorf("since+limit: %v %v", err.Short(), first)
	}
	inc, err := exg.FetchIncomeHistory("", symLin, 0, 10, linArgs)
	if err != nil || len(inc) == 0 {
		t.Errorf("income: %v %d", err.Short(), len(inc))
	}
	for _, it := range inc {
		t.Logf("income type=%s %v %s t=%d", it.IncomeType, it.Income, it.Asset, it.Time)
	}
	fee, err := exg.FetchIncomeHistory("fee", "", 0, 0, linArgs)
	t.Logf("fee incomes: %d %v", len(fee), err.Short())
}

func TestTestnet_FundingAndErrors(t *testing.T) {
	exg := testnetExchange(t)
	fr, err := exg.FetchFundingRate(symLin, nil)
	if err != nil || fr.MarkPrice <= 0 {
		t.Errorf("funding: %v %+v", err.Short(), fr)
	} else {
		t.Logf("funding %+v", *fr)
	}
	his, err := exg.FetchFundingRateHistory(symLin, time.Now().Add(-48*time.Hour).UnixMilli(), 0, nil)
	t.Logf("funding history %d %v", len(his), err.Short())
	if err := exg.LoadLeverageBrackets(false, nil); err != nil {
		t.Errorf("brackets: %v", err.Short())
	}
	_, maxLev := exg.GetLeverage(symLin, 1000, "")
	t.Logf("max leverage %v", maxLev)
	m, _ := exg.GetMarket(symLin)
	_, err = exg.CreateOrder(symLin, banexg.OdTypeLimit, banexg.OdSideBuy, m.Limits.Amount.Min/10, 40000, nil)
	wantCode(t, "below min", err, errs.CodeParamInvalid)
	_, err = exg.CreateOrder(symLin, banexg.OdTypeLimit, banexg.OdSideBuy, 50, 40000, nil)
	wantCode(t, "margin shortfall", err, errs.CodeInsufficientMargin)
	_, err = exg.SetLeverage(5000, symLin, nil)
	wantCode(t, "leverage 5000", err, errs.CodeLeverageInvalid)
	_, err = exg.FetchOrder(symLin, "1", nil)
	wantCode(t, "fetch unknown", err, errs.CodeOrderNotFound)
	_, err = exg.CancelOrder("", symLin, map[string]interface{}{banexg.ParamClientOrderId: "nope-1"})
	wantCode(t, "cancel unknown cid", err, errs.CodeOrderNotFound)
	_, err = exg.CreateOrder(symLin, banexg.OdTypeLimit, banexg.OdSideBuy, m.Limits.Amount.Min, 40000, map[string]interface{}{banexg.ParamTimeInForce: "FOK"})
	wantCode(t, "unfillable FOK", err, errs.CodeOrderRejected)
	ask, _ := exg.FetchOrderBook(symLin, 5, nil)
	_, err = exg.CreateOrder(symLin, banexg.OdTypeLimit, banexg.OdSideBuy, m.Limits.Amount.Min, ask.Asks.Price[0]*1.01, map[string]interface{}{banexg.ParamPostOnly: true})
	wantCode(t, "post-only crossing", err, errs.CodeOrderWouldTrigger)
}

func wantCode(t *testing.T, name string, err *errs.Error, code int) {
	t.Helper()
	if err == nil || err.Code != code {
		t.Errorf("%s: want code %d, got %v", name, code, err.Short())
	}
}

func TestTestnet_MarginAndSpot(t *testing.T) {
	exg := testnetExchange(t)
	cleanup(t, exg)
	defer cleanup(t, exg)
	for _, mode := range []string{banexg.MarginCross, banexg.MarginIsolated} {
		if _, err := exg.SetMarginMode(symLin, mode, nil); err != nil {
			t.Errorf("set margin mode %s: %v", mode, err.Short())
		}
		if _, err := exg.SetLeverage(3, symLin, nil); err != nil {
			t.Errorf("set leverage in %s: %v", mode, err.Short())
		}
		raw, err := exg.RequestData("t", MethodFutGetPosition, map[string]interface{}{"settle": "usdt", "contract": "BTC_USDT"})
		if err != nil {
			t.Fatal(err.Short())
		}
		m := firstMap(raw)
		t.Logf("%s -> leverage=%v cross_leverage_limit=%v", mode, m["leverage"], m["cross_leverage_limit"])
		if lev := m["leverage"]; (mode == banexg.MarginCross) != (lev == "0" || lev == float64(0)) {
			t.Errorf("margin mode %s not applied: leverage=%v", mode, lev)
		}
	}
	defer exg.SetMarginMode(symLin, banexg.MarginCross, nil)
	// spot: the testnet gives no spot funds, so trading is limited to read-only queries, error mapping and trigger orders
	if ods, err := exg.FetchOpenOrders("", 0, 0, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}); err != nil || len(ods) != 0 {
		t.Errorf("spot open orders: %v %d", err.Short(), len(ods))
	}
	if _, err := exg.FetchOrders(symSpot, 0, 5, nil); err != nil {
		t.Errorf("spot orders: %v", err.Short())
	}
	if _, err := exg.FetchMyTrades(symSpot, 0, 5, nil); err != nil {
		t.Errorf("spot trades: %v", err.Short())
	}
	tk, err := exg.FetchTicker(symSpot, nil)
	if err != nil {
		t.Fatal(err.Short())
	}
	_, err = exg.CreateOrder(symSpot, banexg.OdTypeLimit, banexg.OdSideBuy, 0.0001, math.Floor(tk.Last*0.8), nil)
	if err == nil || err.Code != errs.CodeInsufficientFunds {
		t.Errorf("spot buy without funds: %v", err.Short())
	}
	trigPx := math.Floor(tk.Last * 0.8)
	for _, limitPx := range []float64{0, trigPx * 0.99} {
		odType := banexg.OdTypeMarket
		if limitPx > 0 {
			odType = banexg.OdTypeLimit
		}
		sl, err := exg.CreateOrder(symSpot, odType, banexg.OdSideSell, 0.0001, limitPx, map[string]interface{}{banexg.ParamStopLossPrice: trigPx})
		if err != nil {
			t.Errorf("spot stop-loss %s: %v", odType, err.Short())
			continue
		}
		got, err := exg.FetchOrder(symSpot, sl.ID, nil)
		if err != nil || got.Status != banexg.OdStatusOpen || got.StopLossPrice != trigPx || got.Side != banexg.OdSideSell {
			t.Errorf("fetch spot sl: %v %+v", err.Short(), got)
		}
		if c, err := exg.CancelOrder(sl.ID, symSpot, nil); err != nil || c.Status != banexg.OdStatusCanceled {
			t.Errorf("cancel spot sl: %v %+v", err.Short(), c)
		}
	}
}

// Public testnet endpoints and websocket: no keys needed.
func TestTestnet_Public(t *testing.T) {
	exg := testnetPublic(t, "", "")
	for _, sym := range []string{symSpot, symLin} {
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 {
			t.Errorf("ticker %s: %v %+v", sym, err.Short(), tk)
		}
		ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(ks) != 5 {
			t.Errorf("ohlcv %s: %v %d", sym, err.Short(), len(ks))
		}
		ob, err := exg.FetchOrderBook(sym, 5, nil)
		if err != nil || ob.Asks.Depth == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] {
			t.Errorf("book %s: %v", sym, err.Short())
		}
	}
	if _, ok := exg.Markets[symInv]; ok {
		t.Errorf("inverse market must not be loaded on the testnet")
	}
}

func TestTestnet_PublicWs(t *testing.T) {
	runPublicWs(t, testnetPublic(t, "", ""))
}
