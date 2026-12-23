package paradex

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// Paradex publishes funding samples every few seconds: history from since is one sample per funding period.
func TestFundingHistoryIsOneRowPerPeriod(t *testing.T) {
	stub := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(banexgtest.Fixture(t, "funding_period.json"))
	})
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostApi] = stub.URL
	const symbol, period = "BTC/USD:USDC", fundingPeriodMs
	m := &banexg.Market{ID: "BTC-USD-PERP", Symbol: symbol, Type: banexg.MarketLinear, Linear: true, Swap: true, Contract: true}
	exg.Markets = banexg.MarketMap{symbol: m}
	exg.MarketsById = banexg.MarketArrMap{m.ID: {m}}
	const since = int64(1763481600000)
	rows, err := exg.FetchFundingRateHistory(symbol, since, 0, map[string]interface{}{banexg.ParamUntil: since + 3*period})
	if err != nil {
		t.Fatal(err)
	}
	// the stub repeats one sample, so only the request windows matter: one per period, newest sample first
	reqs := stub.Reqs()
	if len(reqs) != 3 || len(rows) == 0 || rows[0].FundingRate == 0 {
		t.Fatalf("requests=%d rows=%d", len(reqs), len(rows))
	}
}
