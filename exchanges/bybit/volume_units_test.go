package bybit

import (
	"encoding/json"
	"testing"

	"github.com/banbox/banexg"
)

// Captured from the public endpoints of the inverse BTCUSD: volume counts 1 USD contracts, turnover is BTC
// (1879293 USD / 39.6979068 BTC = 47340 USD/BTC), so Volume = turnover and Quote = volume.
func TestInverseVolumeUnits(t *testing.T) {
	rest := parseBybitOHLCV([][]string{{"1797974460000", "47339.1", "47421.1", "47288.7", "47408.9", "1879293", "39.6979068"}}, true)
	if rest[0].Volume != 39.6979068 || rest[0].Quote != 1879293 {
		t.Fatalf("rest: %+v", rest[0])
	}
	var item map[string]interface{}
	if err := json.Unmarshal([]byte(`{"start":1797974760000,"end":1797974819999,"interval":"1","open":"47565.9","close":"47849.4","high":"47849.4","low":"47525.4","volume":"1974896","turnover":"41.35343746","confirm":false}`), &item); err != nil {
		t.Fatal(err)
	}
	if k := parseBybitWsKlineItem(item, true); k.Volume != 41.35343746 || k.Quote != 1974896 {
		t.Fatalf("ws: %+v", k)
	}
	exg, err := New(map[string]interface{}{})
	if err != nil {
		t.Fatal(err)
	}
	tk := (&ContractTicker{BaseTicker: BaseTicker{Symbol: "BTCUSD", LastPrice: "47408.90", Volume24h: "288175901.0000",
		Turnover24h: "6336.3667"}}).ToStdTicker(exg, banexg.MarketInverse, nil)
	if tk.BaseVolume != 6336.3667 || tk.QuoteVolume != 288175901 {
		t.Fatalf("ticker: %v/%v", tk.BaseVolume, tk.QuoteVolume)
	}
}
