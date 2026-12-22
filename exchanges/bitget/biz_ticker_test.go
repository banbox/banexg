package bitget

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

func TestFetchTickerSpotAndMix(t *testing.T) {
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/spot/market/tickers") {
			_, _ = w.Write([]byte(ok(`[{"open":"100","symbol":"BTCUSDT","high24h":"120","low24h":"90","lastPr":"110","quoteVolume":"5000","baseVolume":"50","bidPr":"109","askPr":"111","bidSz":"1","askSz":"2","ts":"1700000000001"}]`)))
			return
		}
		if r.URL.Query().Get("productType") != "usdt-futures" || r.URL.Query().Get("symbol") != "BTCUSDT" {
			t.Errorf("bad mix ticker query: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(ok(`[{"symbol":"BTCUSDT","lastPr":"46667.2","askPr":"46667.4","bidPr":"46667.3","bidSz":"0.5","askSz":"0.1","high24h":"47299.8","low24h":"40845.4","ts":"1700000000002","baseVolume":"87065.7","quoteVolume":"3821574965.4","indexPrice":"46694.34","markPrice":"46672.9","open24h":"41108.8","deliveryStartTime":null}]`)))
	}, MethodSpotGetTickers, MethodMixGetTicker)
	seedMarkets(exg)
	spot, err := exg.FetchTicker("BTC/USDT", nil)
	if err != nil || spot.Symbol != "BTC/USDT" || spot.Last != 110 || spot.Open != 100 || spot.PreviousClose != 100 || spot.Percentage != 10 || spot.QuoteVolume != 5000 {
		t.Fatalf("spot ticker: %v %+v", err, spot)
	}
	mix, err := exg.FetchTicker("BTC/USDT:USDT", nil)
	if err != nil || mix.Symbol != "BTC/USDT:USDT" || mix.MarkPrice != 46672.9 || mix.IndexPrice != 46694.34 || mix.TimeStamp != 1700000000002 || mix.PreviousClose != 41108.8 || mix.Change < 5558.39 || mix.Change > 5558.41 {
		t.Fatalf("mix ticker: %v %+v", err, mix)
	}
}

func TestFetchTickersFiltersAndLastPrices(t *testing.T) {
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(ok(`[{"symbol":"BTCUSDT","lastPr":"100","open24h":"90"},{"symbol":"ETHUSDT","lastPr":"10","open24h":"9"}]`)))
	}, MethodMixGetTickers)
	seedMarkets(exg)
	exg.Markets["ETH/USDT:USDT"] = &banexg.Market{ID: "ETHUSDT", Symbol: "ETH/USDT:USDT", Type: banexg.MarketLinear, Contract: true}
	exg.MarketsById["ETHUSDT"] = []*banexg.Market{exg.Markets["ETH/USDT:USDT"]}
	exg.SetMarketType(banexg.MarketLinear, "")
	lasts, err := banexg.LastPrices(exg, []string{"ETH/USDT:USDT"}, nil)
	if err != nil || len(lasts) != 1 || lasts[0].Symbol != "ETH/USDT:USDT" || lasts[0].Price != 10 {
		t.Fatalf("last prices: %v %+v", err, lasts)
	}
	prices, err := banexgtest.PriceMap(exg, "", map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || len(prices) != 2 || prices["BTC/USDT:USDT"] != 100 {
		t.Fatalf("ticker price: %v %v", err, prices)
	}
}

func TestOrderBookNumericLevels(t *testing.T) {
	var gotQuery string
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		if strings.Contains(r.URL.Path, "merge-depth") {
			// merge-depth sends JSON numbers, not strings
			_, _ = w.Write([]byte(ok(`{"asks":[[46683.0,0.3811],[46683.1,0.0002],[46683.6,0.0007]],"bids":[[46682.9,1.5],[46682.0,2]],"ts":"1700000000003","scale":"0.1"}`)))
			return
		}
		_, _ = w.Write([]byte(ok(`{"asks":[["100.5","1.5"],["101","2"]],"bids":[["100","3"]],"ts":"1700000000004"}`)))
	}, MethodSpotGetOrderbook, MethodMixGetMergeDepth)
	seedMarkets(exg)
	ob, err := exg.FetchOrderBook("BTC/USDT:USDT", 2, nil)
	if err != nil {
		t.Fatalf("mix book: %v", err)
	}
	if !strings.Contains(gotQuery, "limit=5") || !strings.Contains(gotQuery, "productType=usdt-futures") {
		t.Fatalf("limit 2 must map to 5: %s", gotQuery)
	}
	if len(ob.Asks.Price) != 2 || ob.Asks.Price[0] != 46683 || ob.Asks.Size[1] != 0.0002 || ob.Bids.Price[0] != 46682.9 || ob.TimeStamp != 1700000000003 {
		t.Fatalf("mix book parse: %+v %+v", ob.Asks, ob.Bids)
	}
	ob, err = exg.FetchOrderBook("BTC/USDT", 0, nil)
	if err != nil || ob.Asks.Price[0] != 100.5 || ob.Asks.Size[0] != 1.5 || ob.Bids.Price[0] != 100 || ob.Symbol != "BTC/USDT" {
		t.Fatalf("spot book: %v %+v", err, ob)
	}
	for limit, want := range map[int]string{0: "max", 1: "1", 5: "5", 6: "15", 16: "50", 51: "max"} {
		if got := mixDepthLimit(limit); got != want {
			t.Fatalf("mixDepthLimit(%d)=%s want %s", limit, got, want)
		}
	}
}

func TestParseOHLCV(t *testing.T) {
	klines := parseOHLCV([][]string{
		{"1700003600000", "2", "3", "1", "2.5", "10", "25"},
		{"1700000000000", "1", "2", "0.5", "1.5", "8", "12", "13"},
		{"bad"},
	})
	if len(klines) != 2 || klines[0].Time != 1700000000000 || klines[0].Quote != 13 || klines[1].Quote != 25 || klines[1].Volume != 10 {
		t.Fatalf("parse ohlcv: %+v", klines)
	}
}

// candleServer serves one candle per timeframe step inside the requested window and records the queries.
func candleServer(t *testing.T, base, tfMS int64, queries *[]map[string]string, mu *sync.Mutex) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := map[string]string{"path": r.URL.Path}
		for k := range r.URL.Query() {
			q[k] = r.URL.Query().Get(k)
		}
		mu.Lock()
		*queries = append(*queries, q)
		mu.Unlock()
		var start, end int64 = -1, 1 << 60
		recent := !strings.Contains(r.URL.Path, "history")
		if v := q["startTime"]; v != "" {
			fmt.Sscan(v, &start)
		}
		if v := q["endTime"]; v != "" {
			fmt.Sscan(v, &end)
		}
		limit := 1000
		fmt.Sscan(q["limit"], &limit)
		var rows []string
		for ts := base; ts < base+400*tfMS; ts += tfMS {
			if (recent && ts > start && ts <= end) || (!recent && ts < end) {
				rows = append(rows, fmt.Sprintf(`["%d","1","2","0.5","1.5","3","4"]`, ts))
			}
		}
		if len(rows) > limit {
			rows = rows[len(rows)-limit:]
		}
		_, _ = w.Write([]byte(ok("[" + strings.Join(rows, ",") + "]")))
	}
}

func TestFetchOHLCVPagesForwardThroughHistory(t *testing.T) {
	var queries []map[string]string
	var mu sync.Mutex
	const tf = int64(3600000)
	exg := newMockBitget(t, candleServer(t, 1700000000000, tf, &queries, &mu), MethodMixGetCandles, MethodMixGetHistoryCandles)
	seedMarkets(exg)
	since := int64(1700000000000)
	// since is years old: only the history endpoint may be used, in pages of 200
	klines, err := exg.FetchOHLCV("BTC/USDT:USDT", "1h", since, 350, nil)
	if err != nil {
		t.Fatalf("fetch ohlcv: %v", err)
	}
	if len(klines) != 350 || klines[0].Time != since || klines[349].Time != since+349*tf {
		t.Fatalf("paged klines: n=%d first=%d last=%d", len(klines), klines[0].Time, klines[len(klines)-1].Time)
	}
	if len(queries) != 2 {
		t.Fatalf("expected 2 history pages, got %v", queries)
	}
	for _, q := range queries {
		if !strings.HasSuffix(q["path"], "/mix/market/history-candles") || q["granularity"] != "1H" || q["productType"] != "usdt-futures" || q["symbol"] != "BTCUSDT" {
			t.Fatalf("bad history query: %v", q)
		}
	}
	if queries[0]["limit"] != "200" || queries[0]["endTime"] != fmt.Sprint(since+200*tf) || queries[1]["limit"] != "150" {
		t.Fatalf("bad paging: %v", queries)
	}
}

func TestFetchOHLCVRecentUsesExclusiveStartInclusiveEnd(t *testing.T) {
	var queries []map[string]string
	var mu sync.Mutex
	const tf = int64(60000)
	now := time.Now().UnixMilli()
	base := now - now%tf - 100*tf
	exg := newMockBitget(t, candleServer(t, base, tf, &queries, &mu), MethodSpotGetCandles, MethodSpotGetHistoryCandles)
	seedMarkets(exg)
	since := base + 10*tf
	klines, err := exg.FetchOHLCV("BTC/USDT", "1m", since, 20, nil)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	// the recent endpoint takes an exclusive startTime and an inclusive endTime: [since, since+20tf)
	if len(klines) != 20 || klines[0].Time != since || klines[19].Time != since+19*tf {
		t.Fatalf("window klines: n=%d %+v", len(klines), klines[0])
	}
	q := queries[0]
	if !strings.HasSuffix(q["path"], "/spot/market/candles") || q["startTime"] != fmt.Sprint(since-1) ||
		q["endTime"] != fmt.Sprint(since+20*tf-1) || q["granularity"] != "1min" {
		t.Fatalf("bad recent query: %v", q)
	}
	// without since the latest candles are requested without a start
	queries = nil
	if _, err := exg.FetchOHLCV("BTC/USDT", "1m", 0, 7, nil); err != nil {
		t.Fatalf("fetch latest: %v", err)
	}
	if _, has := queries[0]["startTime"]; has || queries[0]["limit"] != "7" {
		t.Fatalf("bad latest query: %v", queries[0])
	}
}

func TestFetchOHLCVRejectsBadInput(t *testing.T) {
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {})
	seedMarkets(exg)
	if _, err := exg.FetchOHLCV("BTC/USDT", "7m", 0, 5, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("expected invalid timeframe, got %v", err)
	}
	if _, err := exg.FetchOHLCV("BTC/USDT", "1h", 0, 5, map[string]interface{}{banexg.ParamPriceType: "mark"}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("spot mark klines must be unsupported, got %v", err)
	}
	if _, err := exg.FetchOHLCV("BTC/USDT:USDT", "1h", 0, 5, map[string]interface{}{banexg.ParamPriceType: "premiumIndex"}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("premiumIndex must be unsupported, got %v", err)
	}
	if got, _ := granularity(exg.Markets["BTC/USDT"], "1d"); got != "1Dutc" {
		t.Fatalf("spot granularity: %s", got)
	}
	if got, _ := granularity(exg.Markets["BTC/USDT:USDT"], "1d"); got != "1Dutc" {
		t.Fatalf("mix granularity: %s", got)
	}
	// candles of 6h and longer must open on UTC boundaries, not on Bitget's default UTC+8 ones
	for _, mar := range []string{"BTC/USDT", "BTC/USDT:USDT"} {
		for tf, want := range map[string]string{"6h": "6Hutc", "12h": "12Hutc", "1d": "1Dutc", "1w": "1Wutc"} {
			if got, _ := granularity(exg.Markets[mar], tf); got != want {
				t.Fatalf("%s %s granularity: %s, want %s", mar, tf, got, want)
			}
		}
	}
}

func TestFundingRates(t *testing.T) {
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if strings.HasSuffix(r.URL.Path, "current-fund-rate") {
			data := `[{"symbol":"BTCUSDT","fundingRate":"-0.000078","fundingRateInterval":"8","nextUpdate":"1700028800000","minFundingRate":"-0.003","maxFundingRate":"0.003"}]`
			_, _ = w.Write([]byte(ok(data)))
			return
		}
		// history: newest first, 100 rows per page, 150 rows in total
		page := 1
		fmt.Sscan(q.Get("pageNo"), &page)
		var rows []string
		for i := (page - 1) * 100; i < min(page*100, 150); i++ {
			rows = append(rows, fmt.Sprintf(`{"symbol":"BTCUSDT","fundingRate":"0.0001","fundingTime":"%d"}`, 1700000000000+int64(149-i)*28800000))
		}
		_, _ = w.Write([]byte(ok("[" + strings.Join(rows, ",") + "]")))
	}, MethodMixGetCurrentFundRate, MethodMixGetHistoryFundRate)
	seedMarkets(exg)
	cur, err := exg.FetchFundingRate("BTC/USDT:USDT", nil)
	if err != nil || cur.FundingRate != -0.000078 || cur.NextFundingTimestamp != 1700028800000 || cur.Interval != "8h" || cur.Symbol != "BTC/USDT:USDT" {
		t.Fatalf("funding rate: %v %+v", err, cur)
	}
	if _, err := exg.FetchFundingRate("BTC/USDT", nil); err == nil {
		t.Fatalf("spot funding rate must fail")
	}
	rates, err := exg.FetchFundingRates([]string{"BTC/USDT:USDT"}, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || len(rates) != 1 {
		t.Fatalf("funding rates: %v %+v", err, rates)
	}
	hist, err := exg.FetchFundingRateHistory("BTC/USDT:USDT", 0, 120, map[string]interface{}{banexg.ParamNoCache: true})
	if err != nil || len(hist) != 120 || hist[0].Timestamp >= hist[119].Timestamp || hist[119].Timestamp != 1700000000000+149*28800000 {
		t.Fatalf("history limit: %v n=%d", err, len(hist))
	}
	since := 1700000000000 + 100*int64(28800000)
	hist, err = exg.FetchFundingRateHistory("BTC/USDT:USDT", since, 0, map[string]interface{}{banexg.ParamNoCache: true})
	if err != nil || len(hist) != 50 || hist[0].Timestamp != since {
		t.Fatalf("history since: %v n=%d", err, len(hist))
	}
}
