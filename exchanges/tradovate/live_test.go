package tradovate

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/gorilla/websocket"
)

// Live smoke tests (BANEXG_LIVE=1). Without an account they cover the socket handshake ("o" frame, heartbeat
// echo), the rejection of a bad token and the mapping of a bad-credential login (the server allows only a few
// failed logins per hour: run the login test sparingly). The authorized test needs a demo account:
// TRADOVATE_USER, TRADOVATE_PASSWORD, TRADOVATE_CID and TRADOVATE_SECRET (read only, nothing is traded).
func liveGuard(t *testing.T) {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
}

func readFrame(t *testing.T, ws *websocket.Conn) string {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, data, err := ws.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLive_Handshake(t *testing.T) {
	liveGuard(t)
	for _, url := range []string{"wss://demo.tradovateapi.com/v1/websocket", "wss://md.tradovateapi.com/v1/websocket"} {
		ws, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		if f := readFrame(t, ws); f != "o" {
			t.Fatalf("%s: first frame %q", url, f)
		}
		// authorize with a token that does not exist: answered, not dropped
		frame, _ := encodeReq(epAuthorize, 0, "", "invalid-token")
		if err = ws.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
			t.Fatal(err)
		}
		var got *msg
		for got == nil {
			kind, msgs, info, perr := parseFrame([]byte(readFrame(t, ws)))
			if perr != nil {
				t.Fatal(perr)
			}
			t.Logf("%s: kind %c %s", url, kind, info)
			for _, m := range msgs {
				if _, ok := m.id(); ok {
					got = m
				}
			}
		}
		t.Logf("%s: authorize answered s=%d d=%s", url, got.S, got.D)
		if got.S == 200 && !strings.Contains(string(got.D), "p-ticket") {
			t.Fatalf("%s: an invalid token must not authorize", url)
		}
		_ = ws.Close()
	}
}

func TestLive_BadLogin(t *testing.T) {
	liveGuard(t)
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "banexg_invalid_user", banexg.OptPassword: "invalid", banexg.OptEnv: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer exg.Close()
	_, err = exg.LoadMarkets(false, nil)
	t.Logf("bad login: %v", err)
	if err == nil || (err.Code != errs.CodeUnauthorized && err.Code != errs.CodeRateLimit) {
		t.Fatalf("expected unauthorized, got %v", err)
	}
}

func TestLive_Account(t *testing.T) {
	liveGuard(t)
	if os.Getenv("TRADOVATE_USER") == "" || os.Getenv("TRADOVATE_PASSWORD") == "" {
		t.Skip("set TRADOVATE_USER, TRADOVATE_PASSWORD, TRADOVATE_CID and TRADOVATE_SECRET (demo account)")
	}
	exg, err := New(map[string]interface{}{banexg.OptApiKey: os.Getenv("TRADOVATE_USER"), banexg.OptPassword: os.Getenv("TRADOVATE_PASSWORD"),
		OptCid: os.Getenv("TRADOVATE_CID"), banexg.OptApiSecret: os.Getenv("TRADOVATE_SECRET"), banexg.OptEnv: "test",
		banexg.OptProducts: []string{"ES", "NQ"}})
	if err != nil {
		t.Fatal(err)
	}
	defer exg.Close()
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	main, err := exg.FetchMainContract("ES", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("main contract %s", main.Symbol)
	if bal, err := exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	} else {
		t.Logf("balance %+v", bal.Total)
	}
	if rows, err := exg.FetchOHLCV(main.Symbol, "15m", 0, 20, nil); err != nil || len(rows) == 0 {
		t.Fatalf("%v %v", rows, err)
	}
}
