package bex

import (
	"strconv"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Gate refuses klines older than 10000 points and funding older than 180 days: since is moved into the window.
func TestGateOldRangesStartAtTheWindow(t *testing.T) {
	day := int64(24 * 3600 * 1000)
	old := time.Now().UnixMilli() - 400*day
	f, sent := wireVenue(t, "gate", "linear", `[]`)
	if _, err := f.FetchOHLCV("BTC/USDT:USDT", "1m", old, 10, nil); err != nil {
		t.Fatal(err)
	}
	from, _ := strconv.ParseInt((*sent)[0].Query().Get("from"), 10, 64)
	if age := time.Now().Unix() - from; age > 10000*60 || age < 9000*60 {
		t.Errorf("kline from is %d minutes old", age/60)
	}
	// a range wholly before the window has nothing to ask for
	rows, err := f.FetchOHLCV("BTC/USDT:USDT", "1m", old, 10, map[string]interface{}{banexg.ParamUntil: old + day})
	if err != nil || len(rows) != 0 || len(*sent) != 1 {
		t.Errorf("expired range: %v %v requests=%d", rows, err, len(*sent))
	}
	history := f.(interface {
		FetchFundingRateHistory(string, int64, int, map[string]interface{}) ([]*banexg.FundingRate, *errs.Error)
	})
	if _, err := history.FetchFundingRateHistory("BTC/USDT:USDT", old, 0, nil); err != nil {
		t.Fatal(err)
	}
	from, _ = strconv.ParseInt((*sent)[1].Query().Get("from"), 10, 64)
	if age := time.Now().Unix() - from; age > 180*86400 || age < 179*86400 {
		t.Errorf("funding from is %d days old", age/86400)
	}
}

func TestHyperliquidKlinesKeepTheLimit(t *testing.T) {
	const hour = int64(3600000)
	base := (time.Now().UnixMilli()/hour - 10) * hour // inside the latest 5000 candles
	bar := func(i int64) string {
		return `{"t":` + strconv.FormatInt(base+i*hour, 10) + `,"o":"1","h":"1","l":"1","c":"1","v":"1","n":1}`
	}
	f, _ := wireVenue(t, "hyperliquid", "linear", "["+bar(0)+","+bar(1)+","+bar(2)+"]")
	for since, first := range map[int64]int64{base: base, 0: base + hour} {
		rows, err := f.FetchOHLCV("BTC/USDT:USDT", "1h", since, 2, map[string]interface{}{banexg.ParamUntil: base + 2*hour})
		if err != nil || len(rows) != 2 || rows[0].Time != first {
			t.Errorf("since %d: %d rows, %v", since, len(rows), err)
		}
	}
}

// One book summary request per settlement currency answers every perpetual.
func TestDeribitBulkFundingRates(t *testing.T) {
	f, sent := wireVenue(t, "deribit", "linear", `{"jsonrpc":"2.0","result":[{"instrument_name":"BTC-USDT","mark_price":47047.93,"creation_timestamp":1798054180003,"current_funding":5.999e-05,"estimated_delivery_price":47033.35,"funding_8h":2.436e-05}]}`)
	v := f.(interface {
		GetExg() *banexg.Exchange
		FetchFundingRates([]string, map[string]interface{}) ([]*banexg.FundingRateCur, *errs.Error)
	})
	m := v.GetExg().Markets["BTC/USDT:USDT"]
	m.Active, m.Settle = true, "USDT"
	rows, err := v.FetchFundingRates(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	got := rows[0]
	if got.FundingRate != 2.436e-05 || got.MarkPrice != 47047.93 || got.IndexPrice != 47033.35 || got.Timestamp != 1798054180003 {
		t.Errorf("%+v", got)
	}
	if len(*sent) != 1 || (*sent)[0].Query().Get("currency") != "USDT" {
		t.Errorf("requests: %v", *sent)
	}
}
