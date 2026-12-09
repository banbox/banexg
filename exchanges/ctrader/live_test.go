package ctrader

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/gorilla/websocket"
)

// Live smoke tests (BANEXG_LIVE=1). The proxy answers ProtoOAVersionReq and rejects bad application credentials
// without an account, which covers the transport and the error mapping. The authorized test needs a demo
// account: CTRADER_CLIENT_ID, CTRADER_CLIENT_SECRET, CTRADER_TOKEN and optionally CTRADER_ACCOUNT, CTRADER_REFRESH
// (read only, nothing is traded).
func liveGuard(t *testing.T) {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
}

func TestLive_Public(t *testing.T) {
	liveGuard(t)
	ws, _, err := websocket.DefaultDialer.Dial("wss://demo.ctraderapi.com:5036", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if err = ws.WriteMessage(websocket.TextMessage, []byte(`{"clientMsgId":"v1","payloadType":2104,"payload":{}}`)); err != nil {
		t.Fatal(err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, data, err := ws.ReadMessage()
	var f Frame
	if err != nil || json.Unmarshal(data, &f) != nil || f.PayloadType != resOf(ptVersionReq) || f.ClientMsgID != "v1" {
		t.Fatalf("version: %v %s", err, data)
	}
	// bad application credentials through the adapter: the error maps to Unauthorized
	exg, err2 := New(map[string]interface{}{banexg.OptApiKey: "0_invalid", banexg.OptApiSecret: "invalid", banexg.OptToken: "invalid",
		banexg.OptUID: "1", banexg.OptEnv: "test"})
	if err2 != nil {
		t.Fatal(err2)
	}
	defer exg.Close()
	if _, err2 = exg.LoadMarkets(false, nil); err2 == nil || err2.Code != errs.CodeUnauthorized {
		t.Fatalf("expected unauthorized, got %v", err2)
	}
}

func TestLive_Account(t *testing.T) {
	liveGuard(t)
	if os.Getenv("CTRADER_CLIENT_ID") == "" || os.Getenv("CTRADER_TOKEN") == "" {
		t.Skip("set CTRADER_CLIENT_ID, CTRADER_CLIENT_SECRET and CTRADER_TOKEN (demo account)")
	}
	exg, err := New(map[string]interface{}{banexg.OptApiKey: os.Getenv("CTRADER_CLIENT_ID"), banexg.OptApiSecret: os.Getenv("CTRADER_CLIENT_SECRET"),
		banexg.OptToken: os.Getenv("CTRADER_TOKEN"), banexg.OptUID: os.Getenv("CTRADER_ACCOUNT"), banexg.OptRefreshToken: os.Getenv("CTRADER_REFRESH"),
		banexg.OptEnv: "test", banexg.OptNoTrade: true})
	if err != nil {
		t.Fatal(err)
	}
	defer exg.Close()
	mk, err := exg.LoadMarkets(false, nil)
	if err != nil || len(mk) == 0 {
		t.Fatalf("markets: %v", err)
	}
	t.Logf("%d markets", len(mk))
	if _, ok := mk["EUR/USD"]; !ok {
		t.Skip("no EUR/USD at this broker")
	}
	tk, err := exg.FetchTicker("EUR/USD", nil)
	if err != nil {
		t.Logf("ticker (market closed?): %v", err)
	} else if tk.Bid <= 0 || tk.Ask < tk.Bid {
		t.Fatalf("ticker %+v", tk)
	}
	ks, err := exg.FetchOHLCV("EUR/USD", "1h", 0, 5, nil)
	if err != nil || len(ks) == 0 {
		t.Fatalf("ohlcv %v %v", err, ks)
	}
	if _, err = exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchPositions(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchSwapRates([]string{"EUR/USD"}, nil); err != nil {
		t.Fatal(err)
	}
}
