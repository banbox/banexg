package htx

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/banbox/banexg"
)

// Captured from the coin-margined BTC-USD (1 contract = 100 USD): amount is BTC, vol counts contracts.
func TestInverseVolumeUnits(t *testing.T) {
	exg, err := New(map[string]interface{}{})
	if err != nil {
		t.Fatal(err)
	}
	market := &banexg.Market{Symbol: "BTC/USD:BTC", Type: banexg.MarketInverse, Contract: true, Inverse: true, ContractSize: 100}
	client := &banexg.WsClient{MarketType: banexg.MarketInverse}
	out := banexg.GetWsOutChan(exg.Exchange, client.Prefix("candle"), func(n int) chan *banexg.PairTFKline {
		return make(chan *banexg.PairTFKline, n)
	}, map[string]interface{}{})
	exg.handleWsKline(client, market, "1min", &wsMsg{Tick: json.RawMessage(
		`{"id":1797974760,"open":47599.7,"close":47655.0,"high":47655.0,"low":47599.7,"amount":13.988053963589008,"vol":6666,"count":46}`)})
	// Volume = amount; Quote = 6666 x 100
	if k := <-out; math.Abs(k.Volume-13.988053963589008) > 1e-12 || k.Quote != 666600 {
		t.Fatalf("ws: %+v", k)
	}
}
