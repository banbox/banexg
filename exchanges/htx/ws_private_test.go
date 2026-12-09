package htx

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// newWsExg is a stubbed exchange whose private streams of both market types dial the returned ws stub.
func newWsExg(t *testing.T) (*HTX, *banexgtest.WsStub) {
	t.Helper()
	exg, _ := stubServer(t, nil)
	srv := banexgtest.NewWs(t, func(c *banexgtest.WsConn, msg []byte) { // acks the login like HTX
		text := string(msg)
		switch {
		case strings.Contains(text, `"ch":"auth"`):
			_ = c.Text(`{"action":"req","code":200,"ch":"auth","data":{}}`)
		case strings.Contains(text, `"op":"auth"`):
			_ = c.Text(`{"op":"auth","type":"api","err-code":0,"ts":1645200307319,"data":{"user-id":"35930539"}}`)
		}
	})
	exg.Hosts.Prod[HostWsSpotPri], exg.Hosts.Prod[HostWsLinearPri] = srv.URL, srv.URL
	return exg, srv
}

func jsonOf(t *testing.T, s string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("not json: %s", s)
	}
	return m
}

// hmacB64 is an independent HMAC-SHA256/base64 of the documented sign string.
func hmacB64(secret, payload string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(payload))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func TestWsAuthMsg(t *testing.T) {
	ts := "2022-02-18T09:29:20"
	msg, err := wsAuthMsg("wss://api.huobi.pro/ws/v2", "key", "secret", ts, true)
	if err != nil {
		t.Fatal(err)
	}
	p := msg["params"].(map[string]interface{})
	want := hmacB64("secret", "GET\napi.huobi.pro\n/ws/v2\naccessKey=key&signatureMethod=HmacSHA256&signatureVersion=2.1&timestamp="+url.QueryEscape(ts))
	if msg["action"] != "req" || msg["ch"] != "auth" || p["authType"] != "api" || p["signature"] != want || p["timestamp"] != ts {
		t.Fatalf("spot auth %+v want sig %s", msg, want)
	}
	msg, err = wsAuthMsg("wss://api.hbdm.com/ws/v5/notification", "key", "secret", ts, false)
	if err != nil {
		t.Fatal(err)
	}
	want = hmacB64("secret", "GET\napi.hbdm.com\n/ws/v5/notification\nAccessKeyId=key&SignatureMethod=HmacSHA256&SignatureVersion=2&Timestamp="+url.QueryEscape(ts))
	if msg["op"] != "auth" || msg["type"] != "api" || msg["Signature"] != want || msg["AccessKeyId"] != "key" {
		t.Fatalf("contract auth %+v want sig %s", msg, want)
	}
}

func TestPrivateReq(t *testing.T) {
	cases := []struct {
		spot bool
		op   string
		key  string
		want string
	}{
		{true, "sub", banexg.WsKey(wsChanClearing, "btcusdt", "0"), `{"action":"sub","ch":"trade.clearing#btcusdt#0"}`},
		{true, "unsub", banexg.WsKey(wsChanAccUpd, "2"), `{"action":"unsub","ch":"accounts.update#2"}`},
		{false, "sub", banexg.WsKey(wsChanOrders, "*"), `{"cid":"orders|*","contract_code":"*","op":"sub","topic":"orders"}`},
		{false, "sub", banexg.WsKey(wsChanAccount), `{"cid":"account|","op":"sub","topic":"account"}`},
	}
	for _, c := range cases {
		raw, _ := json.Marshal(privateReq(c.spot, c.op, c.key))
		if string(raw) != c.want {
			t.Errorf("%s: got %s want %s", c.key, raw, c.want)
		}
	}
}

func TestWsPong(t *testing.T) {
	for in, want := range map[string]string{
		`{"ping":1583491673714}`:                        `{"pong":1583491673714}`,
		`{"action":"ping","data":{"ts":1645108204665}}`: `{"action":"pong","data":{"ts":1645108204665}}`,
		`{"op":"ping","ts":"1645202800015"}`:            `{"op":"pong","ts":1645202800015}`,
	} {
		reply, ok := wsPong([]byte(in))
		if !ok || string(reply.([]byte)) != want {
			t.Errorf("%s: got %s %v want %s", in, reply, ok, want)
		}
	}
	for _, push := range []string{`{"ch":"market.btcusdt.trade.detail","ts":1,"tick":{}}`, `{"op":"notify","topic":"orders","data":{"op":"ping"}}`, `{}`, ``} {
		if _, ok := wsPong([]byte(push)); ok {
			t.Errorf("%s is no ping", push)
		}
	}
}

// sameJSON reports whether two JSON texts hold the same value (key order on the wire is not fixed).
func sameJSON(t *testing.T, got, want string) bool {
	t.Helper()
	return reflect.DeepEqual(jsonOf(t, got), jsonOf(t, want))
}

// expectLogin reads the login and the subscription a private watch writes and returns the subscription.
func expectLogin(t *testing.T, srv *banexgtest.WsStub, spot bool) string {
	t.Helper()
	auth := jsonOf(t, srv.Next(t))
	if spot && auth["action"] != "req" || !spot && auth["op"] != "auth" {
		t.Fatalf("first frame must be the login: %v", auth)
	}
	return srv.Next(t)
}

func TestWatchSpotMyTradesAndBalance(t *testing.T) {
	exg, srv := newWsExg(t)
	trades, err := exg.WatchMyTrades(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil {
		t.Fatal(err)
	}
	if sub := expectLogin(t, srv, true); !sameJSON(t, sub, `{"action":"sub","ch":"trade.clearing#*#0"}`) {
		t.Fatalf("sub %s", sub)
	}
	srv.Send(t, banexgtest.Fixture(t, "ws_spot_clearing.json"))
	tr := banexgtest.Recv(t, trades)
	if tr.Symbol != "BTC/USDT" || tr.Side != "buy" || tr.Order != "478862728954426" || tr.ID != "101539740584" ||
		!near(tr.Amount, 0.012) || !near(tr.Price, 49990.5) || !near(tr.Filled, 0.012) || !tr.Maker == false ||
		tr.Fee == nil || tr.Fee.Currency != "BTC" || !near(tr.Fee.Cost, 0.000024) || tr.State != banexg.OdStatusPartFilled {
		t.Fatalf("first fill %+v fee %+v", tr, tr.Fee)
	}
	srv.Send(t, banexgtest.Fixture(t, "ws_spot_clearing_last.json"))
	tr = banexgtest.Recv(t, trades)
	if !near(tr.Filled, 0.02) || tr.State != banexg.OdStatusFilled || !tr.Maker {
		t.Fatalf("last fill %+v", tr)
	}

	bals, err := exg.WatchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil {
		t.Fatal(err)
	}
	if sub := srv.Next(t); !sameJSON(t, sub, `{"action":"sub","ch":"accounts.update#2"}`) { // the login is not repeated
		t.Fatalf("balance sub %s", sub)
	}
	srv.Send(t, banexgtest.Fixture(t, "ws_spot_balance.json"))
	b := banexgtest.Recv(t, bals)
	if a := b.Assets["USDT"]; a == nil || !near(a.Total, 1000.5) || !near(a.Free, 900.25) || !near(a.Used, 100.25) {
		t.Fatalf("balance %+v", b.Assets)
	}
}

func TestWatchLinearPrivate(t *testing.T) {
	exg, srv := newWsExg(t)
	lin := map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear}
	trades, err := exg.WatchMyTrades(lin)
	if err != nil {
		t.Fatal(err)
	}
	if sub := jsonOf(t, expectLogin(t, srv, false)); sub["topic"] != "orders" || sub["contract_code"] != "*" || sub["op"] != "sub" {
		t.Fatalf("sub %v", sub)
	}
	srv.Send(t, banexgtest.Fixture(t, "ws_lin_order.json"))
	tr := banexgtest.Recv(t, trades)
	if tr.Symbol != "BTC/USDT:USDT" || !near(tr.Amount, 0.002) || !near(tr.Price, 59990) || !near(tr.Cost, 119.98) ||
		tr.Order != "1519705236917489664" || tr.Fee == nil || !near(tr.Fee.Cost, 0.024) || tr.PosSide != banexg.PosSideBoth ||
		tr.State != banexg.OdStatusPartFilled {
		t.Fatalf("fill %+v fee %+v", tr, tr.Fee)
	}

	pos, err := exg.WatchPositions(lin)
	if err != nil {
		t.Fatal(err)
	}
	if sub := jsonOf(t, srv.Next(t)); sub["topic"] != "positions" || sub["contract_code"] != "*" {
		t.Fatalf("positions sub %v", sub)
	}
	cfgs, err := exg.WatchAccountConfig(lin)
	if err != nil {
		t.Fatal(err)
	}
	srv.Send(t, banexgtest.Fixture(t, "ws_lin_position.json"))
	ps := banexgtest.Recv(t, pos)
	if len(ps) != 1 || ps[0].Symbol != "BTC/USDT:USDT" || !near(ps[0].Contracts, 0.004) || ps[0].Leverage != 10 || ps[0].Side != banexg.PosSideLong {
		t.Fatalf("positions %+v", ps)
	}
	if cfg := banexgtest.Recv(t, cfgs); cfg.Symbol != "BTC/USDT:USDT" || cfg.Leverage != 10 {
		t.Fatalf("config %+v", cfg)
	}
	acc, _ := exg.GetAccount("")
	if got := acc.MarPositions[banexg.MarketLinear]; len(got) != 1 {
		t.Fatalf("cached positions %+v", got)
	}

	bals, err := exg.WatchBalance(lin)
	if err != nil {
		t.Fatal(err)
	}
	if sub := jsonOf(t, srv.Next(t)); sub["topic"] != "account" {
		t.Fatalf("account sub %v", sub)
	}
	srv.Send(t, banexgtest.Fixture(t, "ws_lin_account.json"))
	if b := banexgtest.Recv(t, bals); b.Assets["USDT"] == nil || !near(b.Assets["USDT"].Total, 162.33) || !near(b.Assets["USDT"].Free, 150.5) {
		t.Fatalf("balance %+v", b.Assets)
	}
}

func TestPrivatePingAndReconnect(t *testing.T) {
	exg, srv := newWsExg(t)
	if _, err := exg.WatchMyTrades(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}); err != nil {
		t.Fatal(err)
	}
	expectLogin(t, srv, true)
	srv.Send(t, `{"action":"ping","data":{"ts":1645108204665}}`)
	if got := srv.Next(t); !sameJSON(t, got, `{"action":"pong","data":{"ts":1645108204665}}`) {
		t.Fatalf("pong %s", got)
	}
	srv.Drop(t)
	banexgtest.WaitFor(t, func() bool { return srv.Conns() >= 2 })
	if sub := expectLogin(t, srv, true); !strings.Contains(sub, `"trade.clearing#*#0"`) {
		t.Fatalf("subscription not restored after login: %s", sub)
	}
}

// TestPrivateSubAfterAck: nothing but the login is written until the server acks it, then every key goes out.
func TestPrivateSubAfterAck(t *testing.T) {
	exg, _ := stubServer(t, nil)
	srv := banexgtest.NewWs(t, nil) // never acks by itself
	exg.Hosts.Prod[HostWsSpotPri] = srv.URL
	spot := map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}
	if _, err := exg.WatchMyTrades(spot); err != nil {
		t.Fatal(err)
	}
	if _, err := exg.WatchBalance(spot); err != nil {
		t.Fatal(err)
	}
	banexgtest.WaitFor(t, func() bool { return len(srv.Msgs()) >= 1 })
	time.Sleep(200 * time.Millisecond)
	if msgs := srv.Msgs(); len(msgs) != 1 || !strings.Contains(msgs[0], `"ch":"auth"`) {
		t.Fatalf("only the login may be sent before the ack: %v", msgs)
	}
	srv.Send(t, `{"action":"req","code":200,"ch":"auth","data":{}}`)
	banexgtest.WaitFor(t, func() bool { return len(srv.Msgs()) >= 3 })
	subs := strings.Join(srv.Msgs()[1:], "")
	if !strings.Contains(subs, "trade.clearing#*#0") || !strings.Contains(subs, "accounts.update#2") {
		t.Fatalf("subscriptions after the ack: %v", srv.Msgs())
	}
}
