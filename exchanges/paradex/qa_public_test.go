package paradex

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// History from since is one sample per funding period, read from the v2 market summary history (recorded response).
// https://docs.paradex.trade/api/prod/markets-v-2/get-markets-summary-history
func TestFundingHistoryIsOneRowPerPeriod(t *testing.T) {
	stub := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(banexgtest.Fixture(t, "summary_history_8h.json"))
	})
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostApiV2] = stub.URL
	const symbol, period = "BTC/USD:USDC", fundingPeriodMs
	m := &banexg.Market{ID: "BTC-USD-PERP", Symbol: symbol, Type: banexg.MarketLinear, Linear: true, Swap: true, Contract: true}
	exg.Markets = banexg.MarketMap{symbol: m}
	exg.MarketsById = banexg.MarketArrMap{m.ID: {m}}
	const since = int64(1797811197554) // just after the first recorded sample
	rows, err := exg.FetchFundingRateHistory(symbol, since, 0, map[string]interface{}{banexg.ParamUntil: int64(1797811200000) + 2*period})
	if err != nil {
		t.Fatal(err)
	}
	reqs := stub.Reqs()
	if len(reqs) != 1 || !strings.Contains(reqs[0].Query, "resolution=8h") || !strings.Contains(reqs[0].Query, "start=1797782400000") {
		t.Fatalf("requests %+v", reqs)
	}
	if len(rows) != 2 || rows[0].Timestamp != 1797839998421 || rows[0].FundingRate != 0.000082516435 {
		t.Fatalf("rows %d %+v", len(rows), rows[0])
	}
}
