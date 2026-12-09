package dydx

import (
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Private live tests run against the dYdX testnet only (Env=test, chain dydx-testnet-4). They need a throw-away key
// whose address holds testnet USDC (subaccount 0) and native adv4tnt for fees:
//
//	DYDX_TEST_MNEMONIC="<mnemonic or 32 byte hex key>" go test ./dydx -run TestLivePrivate -v
//
// Faucet (official, address only): POST https://faucet.v4testnet.dydx.exchange/faucet/tokens
// {"address","subaccountNumber":0,"amount":2000} and /faucet/native-token {"address"}; it allows 2 requests per
// address and IP per day. Without the variable the tests are skipped.
// The tests do not depend on other traders: orders are priced far from the market or cross the standing testnet book,
// and a missing counter side skips only that step.

const testMarket = "BTC/USDC:USDC"

func privateExchange(t *testing.T) *Dydx {
	t.Helper()
	secret := os.Getenv("DYDX_TEST_MNEMONIC")
	if secret == "" {
		t.Skip("set DYDX_TEST_MNEMONIC (testnet key) to run the private testnet tests")
	}
	log.Setup("info", "")
	exg, err := New(map[string]interface{}{banexg.OptEnv: "test", banexg.OptApiSecret: secret})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if exg.chainID() != chainTestnet || !strings.Contains(exg.Hosts.Test[HostIndexer], "testnet") {
		t.Fatal("refusing to run outside the testnet")
	}
	liveRetry(t, func() *errs.Error { _, err := exg.LoadMarkets(false, nil); return err })
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

// eventually polls fn every second until it returns true.
func eventually(t *testing.T, what string, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if fn() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(time.Second)
	}
}

func waitOrder(t *testing.T, exg *Dydx, id string, statuses ...string) *banexg.Order {
	t.Helper()
	var last *banexg.Order
	eventually(t, "order "+id+" to reach "+strings.Join(statuses, "/"), 60*time.Second, func() bool {
		od, err := exg.FetchOrder("", id, nil)
		if err != nil {
			return false // not indexed yet
		}
		last = od
		for _, s := range statuses {
			if od.Status == s {
				return true
			}
		}
		return false
	})
	return last
}

// requireFunds skips the test while subaccount 0 holds no USDC (the faucet may be slow or rate limited).
func requireFunds(t *testing.T, exg *Dydx) {
	t.Helper()
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if a := bal.Assets[usdc]; a == nil || a.Free <= 0 {
		t.Skip("subaccount 0 of the test key holds no USDC: fund it with the testnet faucet")
	}
}

// farPrice is a buy price far below the market (or a sell price far above), on the tick grid.
func farPrice(t *testing.T, exg *Dydx, side string) float64 {
	t.Helper()
	tk, err := exg.FetchTicker(testMarket, nil)
	if err != nil || tk.MarkPrice <= 0 {
		t.Fatalf("ticker: %v", err)
	}
	if side == banexg.OdSideBuy {
		return math.Floor(tk.MarkPrice * 0.5)
	}
	return math.Ceil(tk.MarkPrice * 2)
}

func minAmount(t *testing.T, exg *Dydx) float64 {
	t.Helper()
	m, err := exg.GetMarket(testMarket)
	if err != nil {
		t.Fatal(err)
	}
	return m.Limits.Amount.Min
}

func nextClientID() string { return strconv.FormatInt(time.Now().UnixNano()%4000000000+1, 10) }

func TestLivePrivate_Account(t *testing.T) {
	exg := privateExchange(t)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	a := bal.Assets[usdc]
	if a == nil || a.Total <= 0 || a.Free <= 0 {
		t.Skipf("subaccount 0 of the test key holds no USDC (use the faucet): %+v", a)
	}
	t.Logf("equity=%v free=%v", a.Total, a.Free)
	if _, err = exg.FetchAccountAccess(nil); err != nil {
		t.Fatalf("access: %v", err)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil {
		t.Fatalf("positions: %v", err)
	}
	t.Logf("open positions: %d", len(pos))
	if _, err = exg.FetchOpenOrders("", 0, 50, nil); err != nil {
		t.Fatalf("open orders: %v", err)
	}
	if _, err = exg.FetchMyTrades("", 0, 50, nil); err != nil {
		t.Fatalf("my trades: %v", err)
	}
}

// A long-term (stateful) resting limit order: place, see it open, cancel, see it canceled.
func TestLivePrivate_LongTermLimit(t *testing.T) {
	exg := privateExchange(t)
	requireFunds(t, exg)
	price, amt := farPrice(t, exg, banexg.OdSideBuy), minAmount(t, exg)
	od, err := exg.CreateOrder(testMarket, banexg.OdTypeLimit, banexg.OdSideBuy, amt, price, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if od.Info.Map()["orderFlags"].(uint32) != flagLongTerm {
		t.Fatalf("limit GTC must be long-term: %v", od.Info)
	}
	got := waitOrder(t, exg, od.ID, banexg.OdStatusOpen)
	if got.Amount != amt || got.Price != price || got.Side != banexg.OdSideBuy || got.Symbol != testMarket || got.ClientOrderID != od.ClientOrderID {
		t.Fatalf("order mismatch: %+v vs %+v", got, od)
	}
	open, err := exg.FetchOpenOrders(testMarket, 0, 100, nil)
	if err != nil || !hasOrder(open, od.ID) {
		t.Fatalf("open orders must list %s: %v", od.ID, err)
	}
	if _, err = exg.CancelOrder(od.ID, testMarket, nil); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	waitOrder(t, exg, od.ID, banexg.OdStatusCanceled)
	open, err = exg.FetchOpenOrders(testMarket, 0, 100, nil)
	if err != nil || hasOrder(open, od.ID) {
		t.Fatalf("canceled order is still open: %v", err)
	}
}

// A short-term resting limit order (a few blocks) and its short-term cancel.
func TestLivePrivate_ShortTermLimit(t *testing.T) {
	exg := privateExchange(t)
	requireFunds(t, exg)
	price, amt := farPrice(t, exg, banexg.OdSideSell), minAmount(t, exg)
	od, err := exg.CreateOrder(testMarket, banexg.OdTypeLimit, banexg.OdSideSell, amt, price, map[string]interface{}{ParamShortTerm: true})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if od.Info.Map()["orderFlags"].(uint32) != flagShortTerm {
		t.Fatalf("expected a short-term order: %v", od.Info)
	}
	waitOrder(t, exg, od.ID, banexg.OdStatusOpen)
	if _, err = exg.CancelOrder(od.ID, testMarket, nil); err != nil {
		t.Fatalf("cancel short-term: %v", err)
	}
	waitOrder(t, exg, od.ID, banexg.OdStatusCanceled, banexg.OdStatusCanceling)
}

func hasOrder(list []*banexg.Order, id string) bool {
	for _, o := range list {
		if o.ID == id {
			return true
		}
	}
	return false
}

// Market buy that crosses the standing book, then a reduce-only market sell back to flat; the fills, the position and
// the private websocket pushes must agree.
func TestLivePrivate_MarketRoundTrip(t *testing.T) {
	exg := privateExchange(t)
	amt := minAmount(t, exg)
	requireFunds(t, exg)
	before, err := positionSize(exg)
	if err != nil {
		t.Fatal(err)
	}
	fillsCh, err := exg.WatchMyTrades(nil)
	if err != nil {
		t.Fatal(err)
	}
	posCh, err := exg.WatchPositions(nil)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second) // let the subscription settle
	side, back := banexg.OdSideBuy, banexg.OdSideSell
	if before > 0 { // an earlier run left a long: go short first so that the book side exists either way
		side, back = banexg.OdSideSell, banexg.OdSideBuy
	}
	od, err := exg.CreateOrder(testMarket, banexg.OdTypeMarket, side, amt, 0, nil)
	if err != nil {
		t.Fatalf("market %s: %v", side, err)
	}
	got := waitOrder(t, exg, od.ID, banexg.OdStatusFilled, banexg.OdStatusCanceled)
	if got.Status != banexg.OdStatusFilled || got.Filled != amt {
		t.Skipf("the testnet book did not fill the IOC order: %+v", got)
	}
	var tr *banexg.MyTrade
	select {
	case tr = <-fillsCh:
	case <-time.After(30 * time.Second):
		t.Fatal("no private fill push")
	}
	if tr.Order != od.ID || tr.Amount != amt || tr.Symbol != testMarket || tr.Price <= 0 || tr.Fee == nil || tr.Filled != amt {
		t.Fatalf("bad fill push %+v", tr)
	}
	select {
	case ps := <-posCh:
		if len(ps) == 0 || ps[0].Symbol != testMarket {
			t.Fatalf("bad position push %+v", ps)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no private position push")
	}
	fills, err := exg.FetchMyTrades(testMarket, 0, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range fills {
		found = found || f.Order == od.ID && f.Amount == amt
	}
	if !found {
		t.Fatalf("fill of %s missing in FetchMyTrades", od.ID)
	}
	mid, err := positionSize(exg)
	if err != nil || math.Abs(mid-before-sgn(side)*amt) > 1e-9 {
		t.Fatalf("position after %s: before=%v after=%v err=%v", side, before, mid, err)
	}
	// flatten with a reduce-only market order
	od2, err := exg.CreateOrder(testMarket, banexg.OdTypeMarket, back, amt, 0, map[string]interface{}{banexg.ParamReduceOnly: true})
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	got = waitOrder(t, exg, od2.ID, banexg.OdStatusFilled, banexg.OdStatusCanceled)
	if got.Status != banexg.OdStatusFilled || !got.ReduceOnly {
		t.Fatalf("close order: %+v", got)
	}
	eventually(t, "position back to the start", 30*time.Second, func() bool {
		s, err := positionSize(exg)
		return err == nil && math.Abs(s-before) < 1e-9
	})
}

func sgn(side string) float64 {
	if side == banexg.OdSideSell {
		return -1
	}
	return 1
}

func positionSize(exg *Dydx) (float64, *errs.Error) {
	ps, err := exg.FetchPositions([]string{testMarket}, nil)
	if err != nil {
		return 0, err
	}
	size := 0.0
	for _, p := range ps {
		size += sgn(map[string]string{banexg.PosSideShort: banexg.OdSideSell}[p.Side]) * p.Contracts
	}
	return size, nil
}

// Error paths: every case must come back as a typed error, not a panic or a generic exchange error.
func TestLivePrivate_Errors(t *testing.T) {
	exg := privateExchange(t)
	amt := minAmount(t, exg)
	price := farPrice(t, exg, banexg.OdSideBuy)
	cases := []struct {
		name  string
		run   func() *errs.Error
		codes []int
	}{
		{"insufficient collateral", func() *errs.Error {
			// a long-term order is validated against the collateral already in CheckTx
			_, err := exg.CreateOrder(testMarket, banexg.OdTypeLimit, banexg.OdSideBuy, 1000, farPrice(t, exg, banexg.OdSideBuy), nil)
			return err
		}, []int{errs.CodeInsufficientMargin, errs.CodeInsufficientFunds, errs.CodeOrderRejected}},
		{"amount below the step", func() *errs.Error {
			_, err := exg.CreateOrder(testMarket, banexg.OdTypeLimit, banexg.OdSideBuy, amt/10, price, nil)
			return err
		}, []int{errs.CodePrecisionViolation}},
		{"cancel an unknown order", func() *errs.Error {
			_, err := exg.CancelOrder("00000000-0000-0000-0000-000000000000", testMarket, nil)
			return err
		}, []int{errs.CodeOrderNotFound}},
		{"cancel an unknown client id", func() *errs.Error {
			_, err := exg.CancelOrder("", testMarket, map[string]interface{}{banexg.ParamClientOrderId: nextClientID()})
			return err
		}, []int{errs.CodeOrderNotFound, errs.CodeOrderRejected}},
	}
	for _, c := range cases {
		err := c.run()
		if err == nil {
			t.Errorf("%s: expected an error", c.name)
			continue
		}
		t.Logf("%s -> code %d: %s", c.name, err.Code, err.Short())
		ok := false
		for _, code := range c.codes {
			ok = ok || err.Code == code
		}
		if !ok {
			t.Errorf("%s: unexpected code %d (want one of %v)", c.name, err.Code, c.codes)
		}
	}
	// a duplicate client id: the second long-term order with the same id must be rejected (needs collateral)
	if bal, err := exg.FetchBalance(nil); err != nil || bal.Assets[usdc] == nil || bal.Assets[usdc].Free <= 0 {
		t.Skip("no USDC on subaccount 0: the duplicate client id case needs funds")
	}
	cid := nextClientID()
	od, err := exg.CreateOrder(testMarket, banexg.OdTypeLimit, banexg.OdSideBuy, amt, price, map[string]interface{}{banexg.ParamClientOrderId: cid})
	if err != nil {
		t.Fatalf("first order: %v", err)
	}
	_, err = exg.CreateOrder(testMarket, banexg.OdTypeLimit, banexg.OdSideBuy, amt, price, map[string]interface{}{banexg.ParamClientOrderId: cid})
	if err == nil {
		t.Errorf("duplicate client id was accepted")
	} else {
		t.Logf("duplicate client id -> code %d: %s", err.Code, err.Short())
		if err.Code != errs.CodeDuplicateRequest {
			t.Errorf("duplicate client id: unexpected code %d", err.Code)
		}
	}
	waitOrder(t, exg, od.ID, banexg.OdStatusOpen)
	if _, err = exg.CancelOrder(od.ID, testMarket, nil); err != nil {
		t.Fatalf("cleanup cancel: %v", err)
	}
}
