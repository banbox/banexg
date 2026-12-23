package banexg

import (
	"github.com/banbox/banexg/utils"
)

// MergeKlines builds tfMS candles from ascending candles of a smaller period, for venues whose own candles of that
// period do not open on the UTC grid (days at 00:00 UTC). Buckets without input rows are left out.
func MergeKlines(klines []*Kline, tfMS int64) []*Kline {
	var res []*Kline
	for _, k := range klines {
		open := utils.AlignTfMSecs(k.Time, tfMS)
		if n := len(res); n > 0 && res[n-1].Time == open {
			b := res[n-1]
			b.High, b.Low, b.Close = max(b.High, k.High), min(b.Low, k.Low), k.Close
			b.Volume += k.Volume
			b.Quote += k.Quote
			b.BuyVolume += k.BuyVolume
			b.TradeNum += k.TradeNum
			continue
		}
		bar := *k
		bar.Time = open
		res = append(res, &bar)
	}
	return res
}
