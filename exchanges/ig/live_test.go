package ig

import (
	"os"
	"testing"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// IG serves no data without an API key and a login. Without credentials the live tests only check how the demo
// servers answer wrong ones (error mapping, Lightstreamer handshake). Run with BANEXG_LIVE=1; the account test
// also needs IG_API_KEY, IG_USERNAME, IG_PASSWORD of a DEMO account (and optional IG_ACCOUNT_ID); it only reads.
func liveGuard(t *testing.T) {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
}

func TestLive_BadAPIKey(t *testing.T) {
	liveGuard(t)
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "0000000000000000000000000000000000000000",
		OptUsername: "nobody", banexg.OptPassword: "nopass", banexg.OptEnv: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	_, err = exg.FetchBalance(nil)
	if err == nil || err.Code != errs.CodeUnauthorized {
		t.Fatalf("an unknown API key must map to CodeUnauthorized, got %v", err)
	}
	t.Logf("demo answer: %v", err)
}

// TestLive_LightstreamerRejectsBadToken drives the real handshake (websocket, subprotocol, wsok, create_session)
// against the demo streaming server with a fake session: the server must answer CONERR, which ends the conn.
func TestLive_LightstreamerRejectsBadToken(t *testing.T) {
	liveGuard(t)
	exg, st := newStub(t, nil, nil)
	st.lsURL = "https://demo-apd.marketdatasystems.com"
	conn, err := exg.dialStream(nil, "", "", "default", nil)
	if err != nil {
		t.Fatal(err)
	}
	sc := conn.(*streamConn)
	sc.wait = 0
	if err = sc.open(); err == nil {
		t.Fatal("a fake token must be rejected")
	}
	t.Logf("demo streaming answer: %v", err)
	if _, isConErr := err.(*conError); !isConErr {
		t.Fatalf("expected CONERR from the server, got %T %v", err, err)
	}
}

func TestLive_Account(t *testing.T) {
	liveGuard(t)
	key, user, pw := os.Getenv("IG_API_KEY"), os.Getenv("IG_USERNAME"), os.Getenv("IG_PASSWORD")
	if key == "" || user == "" || pw == "" {
		t.Skip("set IG_API_KEY, IG_USERNAME and IG_PASSWORD (demo account) to run the account test")
	}
	opts := map[string]interface{}{banexg.OptApiKey: key, OptUsername: user, banexg.OptPassword: pw,
		banexg.OptEnv: "demo", banexg.OptNoTrade: true}
	if id := os.Getenv("IG_ACCOUNT_ID"); id != "" {
		opts[banexg.OptUID] = id
	}
	exg, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exg.Close() })
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil || markets["EUR/USD"] == nil {
		t.Fatalf("markets %v %v", err, markets)
	}
	tk, err := exg.FetchTicker("EUR/USD", nil)
	if err != nil || tk.Bid <= 0 || tk.Ask < tk.Bid || tk.Bid < 0.5 || tk.Bid > 2 {
		t.Fatalf("ticker %v %+v (a bid far from 1 means the scaling factor is wrong)", err, tk)
	}
	ks, err := exg.FetchOHLCV("EUR/USD", "1h", 0, 5, nil)
	if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].Close < 0.5 || ks[4].Close > 2 {
		t.Fatalf("ohlcv %v %v", err, ks)
	}
	if _, err = exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchPositions(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchOpenOrders("", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	t.Logf("EUR/USD bid=%v ask=%v", tk.Bid, tk.Ask)
}
