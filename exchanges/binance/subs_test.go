package binance

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

// historicalTrades needs the api key only, but its params must still be sent.
func TestHistoricalTradesKeepsParams(t *testing.T) {
	srv := banexgtest.NewStub(t, func(*banexgtest.Req) banexgtest.Reply { return banexgtest.OK(`[]`) })
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "key", banexg.OptApiSecret: "sec", banexg.OptProxy: "no",
		banexg.OptHosts: map[string]string{HostPublic: srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.Call(MethodPublicGetHistoricalTrades, map[string]interface{}{"symbol": "BTCUSDT"}); err != nil {
		t.Fatal(err)
	}
	req := srv.Reqs()[0]
	if req.Query != "symbol=BTCUSDT" || req.Header.Get("X-MBX-APIKEY") != "key" {
		t.Fatalf("bad request %+v", req)
	}
}

func TestCreateOrderRejectsUnsupportedOptions(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	exg.Markets = banexg.MarketMap{"BTC/USDT": {ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true}}
	for _, params := range []map[string]interface{}{
		{banexg.ParamTrailingDistance: 5.0}, {banexg.ParamSlippage: 0.01}, {banexg.ParamTriggerBy: banexg.TriggerByIndex},
	} {
		_, err = exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100, params)
		if err == nil || err.Code != errs.CodeNotSupport {
			t.Fatalf("%v: got %v", params, err)
		}
	}
}

// Unsubscribing writes UNSUBSCRIBE (it used to fail with "get ws conn fail"), and keys whose SUBSCRIBE could not be
// written are not recorded.
func TestWriteWSMsgUnsubscribe(t *testing.T) {
	ws := banexgtest.NewWs(t, nil)
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptProxy: "no", banexg.OptHosts: map[string]string{banexg.MarketSpot: ws.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer exg.Close()
	client, err := exg.GetWsClient(banexg.MarketSpot, "spot@trade")
	if err != nil {
		t.Fatal(err)
	}
	for _, isSub := range []bool{true, false} {
		if err = exg.WriteWSMsg(client, 0, isSub, []string{"btcusdt@trade"}, nil, nil); err != nil {
			t.Fatal(err)
		}
		msg := ws.Next(t)
		want := `"method":"SUBSCRIBE"`
		if !isSub {
			want = `"method":"UNSUBSCRIBE"`
		}
		if !strings.Contains(msg, want) || !strings.Contains(msg, "btcusdt@trade") {
			t.Fatalf("want %s, got %s", want, msg)
		}
	}
	if client.HasSubKeyPrefix("btcusdt@trade") {
		t.Fatal("key still recorded")
	}
}
