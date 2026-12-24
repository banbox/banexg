package bybit

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// newPrivateWs is an exchange whose private stream dials a stub that answers the login with loginAck, and whose
// REST calls (the balance snapshot of WatchBalance) go to a second stub.
func newPrivateWs(t *testing.T, loginAck string) (*Bybit, *banexgtest.WsStub, *banexgtest.Stub) {
	t.Helper()
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	seedMarketIfNeeded(exg, "BTCUSDT", "BTC/USDT", banexg.MarketSpot)
	srv := banexgtest.NewWs(t, func(c *banexgtest.WsConn, msg []byte) {
		if strings.Contains(string(msg), `"op":"auth"`) {
			_ = c.Text(loginAck)
		}
	})
	exg.Hosts.Prod[HostWsPrivate] = srv.URL
	rest := banexgtest.NewStub(t, banexgtest.Table("", banexgtest.Reply{404, "{}"}, banexgtest.Routes{
		"GET /v5/account/wallet-balance": banexgtest.OK(`{"retCode":0,"retMsg":"OK","result":{"list":[{"accountType":"UNIFIED","coin":[{"coin":"USDT","walletBalance":"10","equity":"10"}]}]},"time":1700000000000}`),
	}))
	exg.Hosts.Prod[HostPublic], exg.Hosts.Prod[HostPrivate] = rest.URL, rest.URL
	return exg, srv, rest
}

func TestWsPrivateLoginSubscribeAndReconnect(t *testing.T) {
	exg, srv, rest := newPrivateWs(t, `{"op":"auth","success":true,"ret_msg":""}`)
	out, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	rest.Last("GET", "/v5/account/wallet-balance")
	select {
	case bal := <-out:
		if usdt := bal.Assets["USDT"]; usdt == nil || usdt.Total != 10 {
			t.Fatalf("balance snapshot: %+v", bal.Assets)
		}
	default:
		t.Fatal("WatchBalance sent no balance snapshot")
	}
	for round := 0; round < 2; round++ { // the second round follows a reconnect
		if login := srv.Next(t); !strings.Contains(login, `"op":"auth"`) {
			t.Fatalf("round %d: first frame must be the login: %s", round, login)
		}
		if sub := srv.Next(t); !strings.Contains(sub, `"op":"subscribe"`) || !strings.Contains(sub, `"wallet"`) {
			t.Fatalf("round %d: subscription: %s", round, sub)
		}
		if round == 0 {
			srv.Drop(t)
			banexgtest.WaitFor(t, func() bool { return srv.Conns() >= 2 })
		}
	}
}

func TestWsPrivateLoginFailureReturnsError(t *testing.T) {
	exg, _, _ := newPrivateWs(t, `{"op":"auth","success":false,"ret_msg":"Params Error"}`)
	_, err := exg.WatchBalance(nil)
	if err == nil || !strings.Contains(err.Short(), "Params Error") {
		t.Fatalf("WatchBalance error = %v, want the login failure", err)
	}
}
