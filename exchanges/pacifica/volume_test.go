package pacifica

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// One minute of the public API: the candle reported v=3.56496 n=28 while its 28 trade rows were 14 matches
// (a fulfill_taker and a fulfill_maker row each) of 1.78248 in total.
func TestVolumeCountsEachMatchOnce(t *testing.T) {
	c, _, err := utils.DecodeItem[candle]([]byte(`{"t":1798005240000,"T":1798005299999,"s":"BTC","i":"1m","o":"47075","c":"47072","h":"47084","l":"47060","v":"3.56496","n":28}`))
	if err != nil {
		t.Fatal(err)
	}
	if k := candleToKline(c); k.Volume != 1.78248 || k.TradeNum != 14 {
		t.Fatalf("kline: %+v", k)
	}
	tk := parseTicker(&banexg.Market{Symbol: "BTC/USDC:USDC"}, &price{Mid: 47000, Volume24h: 307846604})
	if tk.QuoteVolume != 153923302 {
		t.Fatalf("ticker: %v", tk.QuoteVolume)
	}
}
