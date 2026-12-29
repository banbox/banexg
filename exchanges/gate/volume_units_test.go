package gate

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/banbox/banexg"
)

// Captured contract candles: v counts contracts, sum (REST) and a (push) are the turnover in settle/quote value.
func TestContractCandleVolumeUnits(t *testing.T) {
	linear := &banexg.Market{Contract: true, Linear: true, ContractSize: 0.0001}
	inverse := &banexg.Market{Contract: true, Inverse: true, ContractSize: 1}
	cases := []struct {
		raw           string
		market        *banexg.Market
		volume, quote float64
	}{
		// linear push: 2128638 x 0.0001 BTC, turnover a = USDT
		{`{"t":1797974520,"c":"47663","h":"47684.1","l":"47431.6","o":"47450.6","a":"10117178.00522","n":"1m_BTC_USDT","w":false,"v":2128638}`,
			linear, 212.8638, 10117178.00522},
		// inverse REST: 4486 contracts of 1 USD; Volume = 4486 / ((47231.8+47160.1+47224.9)/3)
		{`{"o":"47160.1","v":4486,"t":1797974340,"c":"47224.9","l":"47160.1","h":"47231.8","sum":"4486"}`,
			inverse, 0.09503110, 4486},
		// inverse push: 5049 / ((47630.6+47450+47628.2)/3)
		{`{"t":1797974520,"c":"47628.2","h":"47630.6","l":"47450","o":"47450","a":"5049","n":"1m_BTC_USD","w":false,"v":5049}`,
			inverse, 0.10613930, 5049},
	}
	for _, c := range cases {
		var r FutCandle
		if err := json.Unmarshal([]byte(c.raw), &r); err != nil {
			t.Fatal(err)
		}
		k := futCandleToKline(&r, c.market)
		if math.Abs(k.Volume-c.volume) > 1e-7 || math.Abs(k.Quote-c.quote) > 1e-7 {
			t.Fatalf("volume/quote = %v/%v, want %v/%v", k.Volume, k.Quote, c.volume, c.quote)
		}
	}
}
