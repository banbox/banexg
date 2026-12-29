package mexc

import (
	"math"
	"testing"

	"github.com/banbox/banexg"
)

// Captured from the coin-margined BTC_USD (1 contract = 100 USD): vol counts contracts, amount is BTC.
func TestInverseVolumeUnits(t *testing.T) {
	market := &banexg.Market{Symbol: "BTC/USD:BTC", Contract: true, Inverse: true, ContractSize: 100}
	rows, err := parseFutKlines([]byte(`{"time":[1797974340],"open":[47077.4],"close":[47187.6],"high":[47196.0],"low":[47077.4],"vol":[383.0],"amount":[0.8117221832722548]}`), market)
	if err != nil {
		t.Fatal(err)
	}
	// Volume = amount; Quote = 383 x 100
	if k := rows[0]; math.Abs(k.Volume-0.8117221832722548) > 1e-12 || k.Quote != 38300 {
		t.Fatalf("klines: %+v", k)
	}
	// the push (q, a) and the 24h ticker (volume24, amount24) go through the same mapping
	if v, q := futVolumes(market, 260962, 572.8611555999374); v != 572.8611555999374 || q != 26096200 {
		t.Fatalf("ticker: %v/%v", v, q)
	}
	linear := &banexg.Market{Contract: true, Linear: true, ContractSize: 0.0001}
	if v, q := futVolumes(linear, 1151517, 5446425.8); v != 115.1517 || q != 5446425.8 {
		t.Fatalf("linear: %v/%v", v, q)
	}
}
