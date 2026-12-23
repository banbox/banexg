package binance

import (
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

func checkBalance(t *testing.T, b *banexg.Balances, code string, free, used, total float64) {
	t.Helper()
	a := b.Assets[code]
	near := func(x, y float64) bool { return math.Abs(x-y) < 1e-9 }
	if a == nil || !near(a.Free, free) || !near(a.Used, used) || !near(a.Total, total) || b.Free[code] != a.Free || b.Used[code] != a.Used || b.Total[code] != a.Total {
		t.Fatalf("want %v/%v/%v, got %+v maps %v/%v/%v", free, used, total, a, b.Free[code], b.Used[code], b.Total[code])
	}
}

// The live USD-M ACCOUNT_UPDATE shape carries only wallet balances; the push must be a consistent snapshot.
func TestAccountUpdatePushesConsistentBalance(t *testing.T) {
	status := http.StatusOK
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"assets":[{"asset":"USDT","availableBalance":"48","initialMargin":"5","marginBalance":"53","walletBalance":"53","unrealizedProfit":"0"}],"positions":[]}`))
	})
	e.Hosts.Prod[HostFApiPrivateV2] = e.Hosts.Prod[HostFApiPrivate]
	client := &banexg.WsClient{MarketType: banexg.MarketLinear}
	acc, err := e.GetAccount("")
	if err != nil {
		t.Fatal(err)
	}
	start := (&banexg.Balances{Assets: map[string]*banexg.Asset{"USDT": {Code: "USDT", Free: 50, Used: 4, Total: 54}}}).Init()
	acc.MarBalances[banexg.MarketLinear] = start
	chanKey := client.Prefix("balance")
	out := banexg.GetWsOutChan(e.Exchange, chanKey, func(n int) chan *banexg.Balances { return make(chan *banexg.Balances, n) }, nil)
	update := func() *banexg.Balances {
		e.handleAccountUpdate(client, map[string]string{"E": "7", "a": `{"m":"ORDER","B":[{"a":"USDT","wb":"52","cw":"52","bc":"0"}],"P":[]}`})
		select {
		case b := <-out:
			return b
		case <-time.After(5 * time.Second):
			t.Fatal("no balance push")
			return nil
		}
	}
	checkBalance(t, update(), "USDT", 48, 5, 53)
	// without a snapshot the estimate moves Free and Total by the wallet change
	status = http.StatusBadRequest
	checkBalance(t, update(), "USDT", 47, 5, 52)
	checkBalance(t, start, "USDT", 50, 4, 54) // published objects are not rewritten
}

func TestSpotBalancePushKeepsIdentity(t *testing.T) {
	e := completeOrderExchange(t, func(http.ResponseWriter, *http.Request) {})
	client := &banexg.WsClient{MarketType: banexg.MarketSpot}
	out := banexg.GetWsOutChan(e.Exchange, client.Prefix("balance"), func(n int) chan *banexg.Balances { return make(chan *banexg.Balances, n) }, nil)
	e.handleBalance(client, map[string]string{"e": "outboundAccountPosition", "E": "1", "B": `[{"a":"USDT","f":"10","l":"2"}]`})
	first := <-out
	checkBalance(t, first, "USDT", 10, 2, 12)
	e.handleBalance(client, map[string]string{"e": "balanceUpdate", "E": "2", "a": "USDT", "d": "5"})
	checkBalance(t, <-out, "USDT", 15, 2, 17)
	checkBalance(t, first, "USDT", 10, 2, 12)
}
