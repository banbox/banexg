package bybit

import (
	"testing"

	"github.com/banbox/banexg"
)

// Public answer of 2026-12-23: turnover24h (721.8) is 15000 DOGE at the 0.048 index price, not the premium of
// about 0.002 per DOGE.
func TestOptionTickerHasNoQuoteVolume(t *testing.T) {
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	item := &OptionTicker{}
	item.Symbol, item.LastPrice, item.Volume24h, item.Turnover24h = "DOGE-23DEC26-0.047-C-USDT", "0.00247", "15000", "721.803136"
	tk := item.ToStdTicker(e, banexg.MarketOption, nil)
	if tk.BaseVolume != 15000 || tk.QuoteVolume != 0 {
		t.Fatalf("base %v quote %v", tk.BaseVolume, tk.QuoteVolume)
	}
}
