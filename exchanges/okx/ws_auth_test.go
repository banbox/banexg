package okx

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// newPrivateWs is an exchange whose private stream dials a stub that answers the login with loginAck, and whose
// REST calls (the balance snapshot of WatchBalance) go to a second stub.
func newPrivateWs(t *testing.T, loginAck string) (*OKX, *banexgtest.WsStub, *banexgtest.Stub) {
	t.Helper()
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret", banexg.OptPassword: "pass"})
	if err != nil {
		t.Fatal(err)
	}
	seedMarket(exg, "BTC-USDT", "BTC/USDT", banexg.MarketSpot)
	srv := banexgtest.NewWs(t, func(c *banexgtest.WsConn, msg []byte) {
		if strings.Contains(string(msg), `"op":"login"`) {
			_ = c.Text(loginAck)
		}
	})
	exg.Hosts.Prod[HostWsPrivate] = srv.URL
	rest := banexgtest.NewStub(t, banexgtest.Table("", banexgtest.Reply{404, "{}"}, banexgtest.Routes{
		"GET /api/v5/account/balance": banexgtest.OK(`{"code":"0","msg":"","data":[{"details":[{"ccy":"USDT","cashBal":"10","availBal":"8","frozenBal":"2","eq":"10"}]}]}`),
	}))
	exg.Hosts.Prod[HostPublic], exg.Hosts.Prod[HostPrivate] = rest.URL+"/api/v5", rest.URL+"/api/v5"
	return exg, srv, rest
}

func TestWsPrivateLoginSubscribeAndReconnect(t *testing.T) {
	exg, srv, rest := newPrivateWs(t, `{"event":"login","code":"0","msg":""}`)
	out, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	rest.Last("GET", "/api/v5/account/balance")
	select {
	case bal := <-out:
		if usdt := bal.Assets["USDT"]; usdt == nil || usdt.Total != 10 {
			t.Fatalf("balance snapshot: %+v", bal.Assets)
		}
	default:
		t.Fatal("WatchBalance sent no balance snapshot")
	}
	for round := 0; round < 2; round++ { // the second round follows a reconnect
		if login := srv.Next(t); !strings.Contains(login, `"op":"login"`) {
			t.Fatalf("round %d: first frame must be the login: %s", round, login)
		}
		if sub := srv.Next(t); !strings.Contains(sub, `"op":"subscribe"`) || !strings.Contains(sub, `"channel":"balance_and_position"`) {
			t.Fatalf("round %d: subscription: %s", round, sub)
		}
		if round == 0 {
			srv.Drop(t)
			banexgtest.WaitFor(t, func() bool { return srv.Conns() >= 2 })
		}
	}
}

func TestWsPrivateLoginFailureReturnsError(t *testing.T) {
	exg, _, _ := newPrivateWs(t, `{"event":"login","code":"60009","msg":"Login failed."}`)
	_, err := exg.WatchBalance(nil)
	if err == nil || !strings.Contains(err.Short(), "Login failed") {
		t.Fatalf("WatchBalance error = %v, want the login failure", err)
	}
}

func TestWsLoginAckErrorEvents(t *testing.T) {
	if handled, ok, err := wsLoginAck(nil, &banexg.WsMsg{Text: `{"event":"error","code":"60011","msg":"Please log in"}`}); !handled || ok || err == nil {
		t.Fatalf("60011: %v %v %v", handled, ok, err)
	}
	if handled, _, _ := wsLoginAck(nil, &banexg.WsMsg{Text: `{"event":"error","code":"60018","msg":"wrong url"}`}); handled {
		t.Fatal("unrelated error taken as a login answer")
	}
}
