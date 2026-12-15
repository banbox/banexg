package binance

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

// modeExchange is a Binance session against the position-mode account double.
func modeExchange(t *testing.T, hedge bool) (*Binance, *banexgtest.PositionModeAccount) {
	t.Helper()
	acct := banexgtest.NewPositionModeAccount(hedge)
	stub := banexgtest.NewStub(t, acct.BinanceHandler())
	e := completeOrderExchange(t, nil)
	market := e.Markets[modeSymbol]
	market.Precision = &banexg.Precision{Price: 0.1, Amount: 0.001, ModePrice: banexg.PrecModeTickSize, ModeAmount: banexg.PrecModeTickSize}
	market.Contract = true
	market.Info = banexg.InfoOf(map[string]interface{}{"orderTypes": []interface{}{"LIMIT", "MARKET"}})
	e.Hosts.Prod[HostFApiPrivate] = stub.URL
	return e, acct
}

const modeSymbol = "BTC/USDT:USDT"

func modeOrder(e *Binance, side string, qty float64, params map[string]interface{}) *errs.Error {
	if params == nil {
		params = map[string]interface{}{}
	}
	params[banexg.ParamRetry] = 1
	_, err := e.CreateOrder(modeSymbol, banexg.OdTypeMarket, side, qty, 0, params)
	return err
}

// What the order path sends in each account mode, against the venue rules: the sides an execution engine uses are
// accepted in the mode it was built for and refused (typed) in the other one.
func TestOrdersAgainstPositionModeAccount(t *testing.T) {
	t.Run("one-way: entry and reduce-only exit", func(t *testing.T) {
		e, acct := modeExchange(t, false)
		if err := modeOrder(e, "buy", 2, nil); err != nil {
			t.Fatalf("entry: %v", err)
		}
		if err := modeOrder(e, "sell", 1, map[string]interface{}{banexg.ParamReduceOnly: true}); err != nil {
			t.Fatalf("reduce-only exit: %v", err)
		}
		if long, short := acct.Position("BTCUSDT"); long != 1 || short != 0 {
			t.Fatalf("position: %v %v", long, short)
		}
		// reduce-only with nothing to reduce is the venue's typed refusal, not an opening order
		if err := modeOrder(e, "buy", 1, map[string]interface{}{banexg.ParamReduceOnly: true}); err == nil || err.Code != errs.CodeReduceOnlyRejected {
			t.Fatalf("reduce-only on the wrong side: %v", err)
		}
	})
	t.Run("one-way: a position side is refused", func(t *testing.T) {
		e, _ := modeExchange(t, false)
		if err := modeOrder(e, "buy", 1, map[string]interface{}{banexg.ParamPositionSide: banexg.PosSideLong}); err == nil || err.Code != errs.CodePositionModeConflict {
			t.Fatalf("hedge-style order on a one-way account: %v", err)
		}
	})
	t.Run("hedge: orders without a position side are refused", func(t *testing.T) {
		e, acct := modeExchange(t, true)
		if err := modeOrder(e, "buy", 1, nil); err == nil || err.Code != errs.CodePositionModeConflict {
			t.Fatalf("one-way-style entry on a hedge account: %v", err)
		}
		if len(acct.Orders) != 0 {
			t.Fatalf("nothing may be accepted: %+v", acct.Orders)
		}
	})
	t.Run("hedge: both sides of one symbol, closes target the right side", func(t *testing.T) {
		e, acct := modeExchange(t, true)
		long := map[string]interface{}{banexg.ParamPositionSide: banexg.PosSideLong}
		short := map[string]interface{}{banexg.ParamPositionSide: banexg.PosSideShort}
		for _, step := range []struct {
			side   string
			qty    float64
			params map[string]interface{}
		}{{"buy", 3, long}, {"sell", 2, short}, {"sell", 1, long}, {"buy", 1, short}} {
			if err := modeOrder(e, step.side, step.qty, step.params); err != nil {
				t.Fatalf("%s %v %v: %v", step.side, step.qty, step.params, err)
			}
		}
		if l, s := acct.Position("BTCUSDT"); l != 2 || s != 1 {
			t.Fatalf("long %v short %v, want 2 and 1", l, s)
		}
		// a reduce-only flag together with the position side is the order-path's to drop: the venue refuses it
		if err := modeOrder(e, "sell", 1, map[string]interface{}{banexg.ParamPositionSide: banexg.PosSideLong, banexg.ParamReduceOnly: true}); err != nil {
			t.Fatalf("reduce-only with a position side must reach the venue without reduceOnly: %v", err)
		}
		// closing more than the side holds is refused instead of opening the other side
		if err := modeOrder(e, "sell", 5, long); err == nil {
			t.Fatal("a close larger than the long position must be refused")
		}
		if l, s := acct.Position("BTCUSDT"); l != 1 || s != 1 {
			t.Fatalf("after the refusal: long %v short %v", l, s)
		}
	})
}

// The mode switch itself, against the account's rules: refused with a position or an open order, accepted flat.
func TestSwitchPositionModeAgainstAccount(t *testing.T) {
	e, acct := modeExchange(t, false)
	if mode, err := e.FetchPositionMode(nil); err != nil || mode != banexg.PosModeOneWay {
		t.Fatalf("fetch: %q %v", mode, err)
	}
	if err := modeOrder(e, "buy", 1, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.SetPositionMode(banexg.PosModeHedge, nil); err == nil || err.Code != errs.CodePositionModeConflict {
		t.Fatalf("switch with a position: %v", err)
	}
	if err := modeOrder(e, "sell", 1, map[string]interface{}{banexg.ParamReduceOnly: true}); err != nil {
		t.Fatal(err)
	}
	acct.SetOpenOrders(1)
	if err := e.SetPositionMode(banexg.PosModeHedge, nil); err == nil || err.Code != errs.CodePositionModeConflict {
		t.Fatalf("switch with an open order: %v", err)
	}
	acct.SetOpenOrders(0)
	if err := e.SetPositionMode(banexg.PosModeHedge, nil); err != nil {
		t.Fatalf("switch flat: %v", err)
	}
	if mode, err := e.FetchPositionMode(nil); err != nil || mode != banexg.PosModeHedge {
		t.Fatalf("fetch after: %q %v", mode, err)
	}
	if err := e.SetPositionMode(banexg.PosModeHedge, nil); err != nil {
		t.Fatalf("switching to the active mode succeeds: %v", err)
	}
}
