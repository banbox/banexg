package bybit

import (
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// Option trades are subscribed per base coin: dropping one contract keeps the topic of the others.
func TestUnWatchOptionTradesKeepsSharedTopic(t *testing.T) {
	ws := banexgtest.NewWs(t, nil)
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptMarketType: banexg.MarketOption,
		banexg.OptHosts: map[string]interface{}{HostWsPublicOption: ws.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer exg.Close()
	symbols := []string{"BTC/USDT:USDT-10DEC26-42000-P", "BTC/USDT:USDT-10DEC26-54000-C"}
	for i, id := range []string{"BTC-10DEC26-42000-P-USDT", "BTC-10DEC26-54000-C-USDT"} {
		seedMarketWithBase(exg, id, symbols[i], banexg.MarketOption, "BTC")
		exg.Markets[symbols[i]].Option = true
	}
	if _, err = exg.WatchTrades(symbols, nil); err != nil {
		t.Fatal(err)
	}
	// the key order of the marshalled frame varies
	if got := ws.Next(t); !strings.Contains(got, `"op":"subscribe"`) || !strings.Contains(got, `["publicTrade.BTC"]`) {
		t.Fatalf("subscribe: %s", got)
	}
	if err = exg.UnWatchTrades(symbols[:1], nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // long enough for a wrongly sent unsubscribe to arrive
	if frames := ws.Msgs(); len(frames) != 1 {
		t.Fatalf("the first contract must not unsubscribe the shared topic: %q", frames)
	}
	if err = exg.UnWatchTrades(symbols[1:], nil); err != nil {
		t.Fatal(err)
	}
	if got := ws.Next(t); !strings.Contains(got, `"unsubscribe"`) || !strings.Contains(got, "publicTrade.BTC") {
		t.Fatalf("unsubscribe: %s", got)
	}
}
