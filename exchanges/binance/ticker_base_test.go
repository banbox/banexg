package binance

import (
	"encoding/json"
	"math"
	"testing"
)

// Live responses of /api/v3/ticker/24hr and /eapi/v1/ticker (2026-12): change is relative to the 24h-ago open price,
// and the option percent is a fraction.
func TestTickerChangeBaseIsOpen(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	var spot SpotTicker24hr
	raw := `{"symbol":"BTCUSDT","priceChange":"1014.80000000","priceChangePercent":"2.181","weightedAvgPrice":"47422.84","prevClosePrice":"46522.74000000","lastPrice":"47537.53000000","bidPrice":"47537.53","bidQty":"1","askPrice":"47537.54","askQty":"1","openPrice":"46522.73000000","highPrice":"48266.67","lowPrice":"46066.66","volume":"31651.03","quoteVolume":"1500982466.71","closeTime":1796740009012}`
	if err := json.Unmarshal([]byte(raw), &spot); err != nil {
		t.Fatal(err)
	}
	tk := spot.ToStdTicker(exg, "spot", nil)
	if tk.PreviousClose != 46522.73 || tk.Open != tk.PreviousClose || math.Abs(tk.Last-tk.PreviousClose-tk.Change) > 1e-6 {
		t.Fatalf("spot ticker base: %+v", tk)
	}
	var opt OptionTicker
	raw = `{"symbol":"BTC-261225-85000-C","priceChange":"5","priceChangePercent":"0.333","lastPrice":"20","open":"15","volume":"1.27","amount":"27.7","closeTime":1796723750507}`
	if err := json.Unmarshal([]byte(raw), &opt); err != nil {
		t.Fatal(err)
	}
	otk := opt.ToStdTicker(exg, "option", nil)
	if otk.PreviousClose != 15 || math.Abs(otk.Percentage-33.3) > 1e-9 {
		t.Fatalf("option ticker: %+v", otk)
	}
}
