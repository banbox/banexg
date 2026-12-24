package bingx

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// The spot history endpoint opens months at UTC+8 whatever timeZone says (live, 2026-12), so older months are built
// from 4h candles on the calendar. https://bingx-api.github.io/docs-v3/#/en/info (spot /openApi/market/his/v1/kline)
func TestSpotOldMonthsOpenOnTheCalendar(t *testing.T) {
	const fourHours = int64(4 * 3600 * 1000)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	klines := func(r *banexgtest.Req) banexgtest.Reply {
		q, _ := url.ParseQuery(r.Query)
		if iv := q.Get("interval"); iv != "4h" {
			t.Errorf("asked for %s", iv)
		}
		from, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
		to, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
		var rows []string
		for ts := (from + fourHours - 1) / fourHours * fourHours; ts <= to && len(rows) < 1000; ts += fourHours {
			rows = append(rows, fmt.Sprintf(`[%d,"1","2","0.5","1.5","1",%d,"1"]`, ts, ts+fourHours-1))
		}
		return banexgtest.OK(`{"code":0,"data":[` + strings.Join(rows, ",") + `]}`)
	}
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		switch r.Path {
		case "/openApi/spot/v1/common/symbols":
			return banexgtest.OK(banexgtest.Fixture(t, "spot_symbols.json"))
		case "/openApi/swap/v2/quote/contracts":
			return banexgtest.OK(banexgtest.Fixture(t, "contracts.json"))
		}
		return klines(r)
	})
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Hosts.Prod[HostRest] = srv.URL
	res, err := e.FetchOHLCV("BTC/USDT", "1M", start, 3, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, k := range res {
		got = append(got, fmt.Sprintf("%s %.0f", time.UnixMilli(k.Time).UTC().Format("01-02 15:04"), k.Volume))
	}
	// January, February and March, each made of all its 4h candles
	if want := "01-01 00:00 186,02-01 00:00 168,03-01 00:00 186"; strings.Join(got, ",") != want {
		t.Fatalf("got %v", got)
	}
}
