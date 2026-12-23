package kucoin

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// The venue answers with the newest 100 rows of [from, to] (recorded pages): history from since needs further pages.
func TestFundingHistoryStartsAtSince(t *testing.T) {
	const since, until = int64(1794595200000), int64(1798051200000)
	stub := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		switch {
		case r.Path == "/api/v2/symbols":
			return banexgtest.OK(banexgtest.Fixture(t, "spot_symbols.json"))
		case r.Path == "/api/v1/contracts/active":
			return banexgtest.OK(banexgtest.Fixture(t, "fut_contracts.json"))
		case strings.Contains(r.Query, "to=1798051200000"):
			return banexgtest.OK(banexgtest.Fixture(t, "funding_page1.json"))
		case strings.Contains(r.Query, "to=1795190399999"):
			return banexgtest.OK(banexgtest.Fixture(t, "funding_page2.json"))
		}
		return banexgtest.OK(`{"code":"200000","data":[]}`)
	})
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostSpot], exg.Hosts.Prod[HostFutures] = stub.URL, stub.URL
	rows, err := exg.FetchFundingRateHistory("BTC/USDT:USDT", since, 0, map[string]interface{}{banexg.ParamUntil: until})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 120 || rows[0].Timestamp-since > 8*3600*1000 || rows[len(rows)-1].Timestamp > until {
		t.Fatalf("n=%d first=%d", len(rows), rows[0].Timestamp-since)
	}
	first, err := exg.FetchFundingRateHistory("BTC/USDT:USDT", since, 3, map[string]interface{}{banexg.ParamUntil: until})
	if err != nil || len(first) != 3 || first[0].Timestamp != rows[0].Timestamp {
		t.Fatalf("limit: %v %d", err, len(first))
	}
}
