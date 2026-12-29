package extended

import (
	"testing"

	"github.com/banbox/banexg"
)

// The minute 1798005180000 of the public API: the candle reported v=1.74806, its 18 public trades add up to 0.87403.
func TestVolumeCountsEachMatchOnce(t *testing.T) {
	var c Candle
	if err := decodeExact([]byte(`{"o":"47050","l":"47025","h":"47055.5","c":"47025.5","v":"1.74806","T":1798005180000}`),
		map[string]interface{}{"o": &c.Open, "l": &c.Low, "h": &c.High, "c": &c.Close, "v": &c.Volume, "T": &c.Time}); err != nil {
		t.Fatal(err)
	}
	if k := c.kline(); k.Volume != 0.87403 {
		t.Fatalf("kline: %+v", k)
	}
	it := &Market{}
	it.Stats.DailyVolume, it.Stats.DailyVolumeBase = 72797064, 1569.5
	if tk := parseTicker(&banexg.Market{Symbol: "BTC/USD:USD"}, it, 0, nil); tk.BaseVolume != 784.75 || tk.QuoteVolume != 36398532 {
		t.Fatalf("ticker: %v %v", tk.BaseVolume, tk.QuoteVolume)
	}
}
