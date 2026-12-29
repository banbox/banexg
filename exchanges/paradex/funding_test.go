package paradex

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"testing"

	"github.com/banbox/banexg"
)

// The venue samples a continuously accruing funding every few seconds; the history reports it as hourly
// settlements: the growth of the funding index over the price (premium/rate).
func TestFundingHistoryHourlySettlements(t *testing.T) {
	const hour, base = int64(3600000), int64(1796702400000) // on the hour
	exg, s := newStub(t)
	calls := 0
	s.rsp["GET /v1/funding/data"] = func() (int, string) {
		s.mu.Lock()
		q, _ := url.ParseQuery(s.reqs[len(s.reqs)-1].Query)
		s.mu.Unlock()
		calls++
		end, _ := strconv.ParseInt(q.Get("end_at"), 10, 64)
		if q.Get("page_size") != "1" || end%hour != 0 {
			t.Errorf("unexpected query %v", q)
		}
		if end < base {
			return 200, `{"results":[]}` // not listed yet
		}
		// price 2000, 8h rate 0.0001 => premium 0.2 per unit and 8h, the index grows 0.025 per hour
		index := 100 + float64((end-base)/hour)*0.025
		return 200, fmt.Sprintf(`{"results":[{"market":"ETH-USD-PERP","funding_index":"%f","funding_premium":"0.2","funding_rate":"0.0001","funding_period_hours":8,"created_at":%d}]}`, index, end-1000)
	}
	const sym = "ETH/USD:USDC"
	rates, err := exg.FetchFundingRateHistory(sym, base-hour, 0, map[string]interface{}{banexg.ParamUntil: base + 3*hour + 5})
	if err != nil || len(rates) != 3 {
		t.Fatalf("funding %v %v", err, rates)
	}
	for i, r := range rates {
		if r.Timestamp != base+int64(i+1)*hour || math.Abs(r.FundingRate-0.025/2000) > 1e-12 || r.Info.Get("fundingIntervalHours") != int64(1) {
			t.Fatalf("settlement %d: %+v %v", i, r, r.Info.Map())
		}
	}
	// forward paging keeps the oldest, without since the latest
	if rates, err = exg.FetchFundingRateHistory(sym, base+1, 1, map[string]interface{}{banexg.ParamUntil: base + 3*hour}); err != nil || len(rates) != 1 || rates[0].Timestamp != base+hour {
		t.Fatalf("since: %v %v", err, rates)
	}
	if rates, err = exg.FetchFundingRateHistory(sym, 0, 2, map[string]interface{}{banexg.ParamUntil: base + 3*hour}); err != nil || len(rates) != 2 || rates[1].Timestamp != base+3*hour {
		t.Fatalf("latest: %v %v", err, rates)
	}
	// a range without a boundary costs no request
	calls = 0
	if rates, err = exg.FetchFundingRateHistory(sym, base+1, 0, map[string]interface{}{banexg.ParamUntil: base + hour - 1}); err != nil || len(rates) != 0 || calls != 0 {
		t.Fatalf("empty range: %v %v calls=%d", err, rates, calls)
	}
}
