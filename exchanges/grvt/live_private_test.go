package grvt

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// privateExchange builds a testnet-only exchange from GRVT_TEST_ACCID (trading sub account id),
// GRVT_TEST_KEY (API key) and GRVT_TEST_SECRET (order signing private key); skipped when unset.
func privateExchange(t *testing.T) *Grvt {
	t.Helper()
	acc, key, secret := os.Getenv("GRVT_TEST_ACCID"), os.Getenv("GRVT_TEST_KEY"), os.Getenv("GRVT_TEST_SECRET")
	if acc == "" || key == "" || secret == "" {
		t.Skip("set GRVT_TEST_ACCID, GRVT_TEST_KEY and GRVT_TEST_SECRET to run the private testnet tests")
	}
	log.Setup("info", "")
	exg, err := New(map[string]interface{}{
		banexg.OptEnv: "test", banexg.OptApiKey: key, banexg.OptApiSecret: secret, banexg.OptUID: acc,
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	for _, h := range []string{HostEdge, HostTrades, HostMarket, HostWsTrades, HostWsMarket} {
		if u := exg.GetHost(h); !strings.Contains(u, ".testnet.grvt.io") {
			t.Fatalf("host %s is not testnet: %s", h, u)
		}
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

// retryNet repeats a call once when it fails with a connection error.
func retryNet[T any](fn func() (T, *errs.Error)) (T, *errs.Error) {
	res, err := fn()
	if err != nil && err.Code == errs.CodeNetFail {
		res, err = fn()
	}
	return res, err
}

func TestPrivate_LoginBalancePositions(t *testing.T) {
	exg := privateExchange(t)
	sess, err := retryNet(func() (*session, *errs.Error) { return exg.session("") })
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if sess.accountID == "" || sess.cookie == "" || !sess.valid() {
		t.Fatalf("bad session (expire %v)", sess.expire)
	}
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	for k, a := range bal.Assets {
		t.Logf("asset %s total=%v free=%v used=%v upl=%v", k, a.Total, a.Free, a.Used, a.UPol)
	}
	if _, err = exg.FetchPositions(nil, nil); err != nil {
		t.Fatalf("positions: %v", err)
	}
	// an expired cookie is renewed once and the call succeeds
	exg.sessions.Range(func(k, v any) bool {
		exg.sessions.Store(k, &session{cookie: "gravity=bad", accountID: sess.accountID, expire: sess.expire})
		return true
	})
	if _, err = exg.FetchBalance(nil); err != nil {
		t.Fatalf("balance after cookie renewal: %v", err)
	}
}

// TestPrivate_OrderLifecycle places the smallest limit order far from the market (the server verifies the
// EIP-712 signature), reads it back, then cancels it. Nothing can fill at 50% of the mark price.
func TestPrivate_OrderLifecycle(t *testing.T) {
	exg := privateExchange(t)
	m, err := exg.GetMarket(btc)
	if err != nil {
		t.Fatal(err)
	}
	tk, err := exg.FetchTicker(btc, nil)
	if err != nil {
		t.Fatal(err)
	}
	price := tk.MarkPrice * 0.5 // the testnet book is sparse (junk bids), so anchor on the mark price
	cid := newClientOrderID()
	od, err := retryNet(func() (*banexg.Order, *errs.Error) {
		return exg.CreateOrder(btc, banexg.OdTypeLimit, banexg.OdSideBuy, m.Precision.Amount, price, map[string]interface{}{banexg.ParamClientOrderId: cid})
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() { _, _ = exg.CancelOrder(cid, btc, nil) })
	if od.ClientOrderID != cid || od.Status != banexg.OdStatusOpen {
		t.Fatalf("created %+v", od)
	}
	got, err := exg.FetchOrder(btc, cid, nil)
	if err != nil || got.ClientOrderID != cid || got.Status != banexg.OdStatusOpen {
		t.Fatalf("fetch: %v %+v", err, got)
	}
	open, err := exg.FetchOpenOrders(btc, 0, 0, nil)
	if err != nil || len(open) == 0 {
		t.Fatalf("open orders: %v %v", err, open)
	}
	if _, err = exg.CancelOrder(cid, btc, nil); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err = exg.CancelOrder("12345", btc, nil); err == nil {
		t.Fatal("cancelling an unknown order must fail")
	} else {
		t.Logf("cancel unknown order: %s", err.Short())
	}
	hist, err := exg.FetchOrders(btc, 0, 5, nil)
	if err != nil {
		t.Fatalf("order history: %v", err)
	}
	t.Logf("order history rows=%d", len(hist))
	fills, err := exg.FetchMyTrades(btc, 0, 5, nil)
	if err != nil {
		t.Fatalf("fills: %v", err)
	}
	t.Logf("fill history rows=%d", len(fills))
}

func TestPrivate_WsStreams(t *testing.T) {
	exg := privateExchange(t)
	if _, err := exg.WatchMyTrades(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := exg.WatchPositions(nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second) // the subscription is accepted when the handshake cookie is valid
}
