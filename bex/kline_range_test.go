package bex

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

// wireVenue is a venue with one BTC market whose requests are recorded and answered with body.
func wireVenue(t *testing.T, name, marketType, body string) (banexg.OHLCVFetcher, *[]*url.URL) {
	t.Helper()
	v, err := New(name, map[string]interface{}{banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	exg := v.(interface{ GetExg() *banexg.Exchange }).GetExg()
	sent := new([]*url.URL)
	exg.HttpClient = &http.Client{Transport: wireFunc(func(r *http.Request) (*http.Response, error) {
		*sent = append(*sent, r.URL)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	exg.EnableRateLimit = banexg.BoolFalse
	symbol := "BTC/USDT:USDT"
	if marketType == banexg.MarketSpot {
		symbol = "BTC/USDT"
	}
	m := &banexg.Market{ID: "BTC-USDT", Symbol: symbol, Base: "BTC", Quote: "USDT", BaseID: "BTC", QuoteID: "USDT", Type: marketType,
		Spot: marketType == banexg.MarketSpot, Linear: marketType == banexg.MarketLinear,
		Swap: marketType == banexg.MarketLinear, Contract: marketType == banexg.MarketLinear}
	exg.Markets = banexg.MarketMap{symbol: m}
	exg.MarketsById = banexg.MarketArrMap{m.ID: {m}}
	return v.(banexg.OHLCVFetcher), sent
}

// Venues that answer with the newest rows of a range need every forward page to end `count` bars after its start,
// otherwise the history from since is skipped or the request refused.
func TestKlineRequestsAreBoundedFromSince(t *testing.T) {
	const hour, since = int64(3600000), int64(1700000000000) / 3600000 * 3600000
	for _, c := range []struct {
		name, market, path, body, start, end string
		unit                                 int64 // ms per unit of the venue's time params
		last                                 int64 // offset of the last instant asked, in ms after since
	}{
		{"cryptocom", "spot", "get-candlestick", `{"code":0,"result":{"data":[]}}`, "start_ts", "end_ts", 1, 3*hour - 1},
		{"bingx", "linear", "swap/v3/quote/klines", `{"code":0,"data":[]}`, "startTime", "endTime", 1, 3*hour - 1},
		{"bingx", "spot", "market/his/v1/kline", `{"code":0,"data":[]}`, "startTime", "endTime", 1, 3*hour - 1},
		{"htx", "linear", "linear-swap-ex/market/history/kline", `{"status":"ok","data":[]}`, "from", "to", 1000, 3 * hour},
	} {
		f, sent := wireVenue(t, c.name, c.market, c.body)
		symbol := "BTC/USDT:USDT"
		if c.market == banexg.MarketSpot {
			symbol = "BTC/USDT"
		}
		if _, err := f.FetchOHLCV(symbol, "1h", since, 3, map[string]interface{}{banexg.ParamUntil: since + 100*hour}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		u := (*sent)[0]
		q := u.Query()
		from, _ := strconv.ParseInt(q.Get(c.start), 10, 64)
		to, _ := strconv.ParseInt(q.Get(c.end), 10, 64)
		if !strings.Contains(u.Path, c.path) || from*c.unit != since || to*c.unit != since+c.last/c.unit*c.unit {
			t.Errorf("%s %s: %s", c.name, c.market, u)
		}
	}
}

// HTX refused a lone until (from=0) and a limit of 2000 or more.
func TestHtxKlineRangeArguments(t *testing.T) {
	f, sent := wireVenue(t, "htx", "linear", `{"status":"ok","data":[]}`)
	const until = int64(1700000000000)
	for _, limit := range []int{10, 3000} {
		if _, err := f.FetchOHLCV("BTC/USDT:USDT", "1h", 0, limit, map[string]interface{}{banexg.ParamUntil: until}); err != nil {
			t.Fatal(err)
		}
		q := (*sent)[len(*sent)-1].Query()
		from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
		if q.Get("to") != strconv.FormatInt(until/1000, 10) || from <= 0 || (until/1000-from)/3600 > 1999 {
			t.Errorf("limit %d: %v", limit, q)
		}
	}
	if _, err := f.FetchOHLCV("BTC/USDT:USDT", "1d", 0, 2, nil); err != nil {
		t.Fatal(err)
	}
	if got := (*sent)[len(*sent)-1].Query().Get("period"); got != "1dayutc" {
		t.Errorf("daily period %s: the plain one opens at 16:00 UTC", got)
	}
}

// Deribit and BingX spot history open their own days away from 00:00 UTC, so days are built from smaller candles.
func TestDailyKlinesBuiltFromSmallerCandles(t *testing.T) {
	for _, c := range []struct{ name, market, body, key, want string }{
		{"deribit", "linear", `{"jsonrpc":"2.0","result":{"ticks":[],"open":[],"high":[],"low":[],"close":[],"volume":[],"cost":[],"status":"ok"}}`, "resolution", "60"},
		{"bingx", "spot", `{"code":0,"data":[]}`, "interval", "4h"},
	} {
		f, sent := wireVenue(t, c.name, c.market, c.body)
		symbol := "BTC/USDT:USDT"
		if c.market == banexg.MarketSpot {
			symbol = "BTC/USDT"
		}
		if _, err := f.FetchOHLCV(symbol, "1d", 1700000000000, 3, nil); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := (*sent)[0].Query().Get(c.key); got != c.want {
			t.Errorf("%s: asked %s=%s", c.name, c.key, got)
		}
	}
}
