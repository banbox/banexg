package bex

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

type wireFunc func(*http.Request) (*http.Response, error)

func (f wireFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// For a swap market, every venue either asks its own endpoint for the mark/index/premium series or answers
// CodeNotSupport without sending anything: trade candles are never returned in place of another series.
// want maps a price type to a fragment of the request (URL or body); a type that is absent is not offered.
func TestKlinePriceTypeContract(t *testing.T) {
	type w = map[string]string
	cases := map[string]w{
		"binance":     {"mark": "markPriceKlines", "index": "indexPriceKlines", "premiumIndex": "premiumIndexKlines"},
		"aster":       {"mark": "markPriceKlines", "index": "indexPriceKlines", "premiumIndex": "premiumIndexKlines"},
		"bybit":       {"mark": "mark-price-kline", "index": "index-price-kline", "premiumIndex": "premium-index-price-kline"},
		"okx":         {"mark": "mark-price-candles", "index": "index-candles"},
		"gate":        {"mark": "mark_BTC", "index": "index_BTC"},
		"bitget":      {"mark": "history-mark-candles", "index": "history-index-candles"},
		"kraken":      {"mark": "/mark/", "index": "/spot/"},
		"backpack":    {"mark": "priceType=Mark", "index": "priceType=Index"},
		"extended":    {"mark": "mark-prices", "index": "index-prices"},
		"htx":         {"mark": "linear_swap_mark_price_kline", "index": "index/market/history/index", "premiumIndex": "linear_swap_premium_index_kline"},
		"mexc":        {"mark": "kline/fair_price/", "index": "kline/index_price/"},
		"bingx":       {"mark": "markPriceKlines"},
		"paradex":     {"mark": "price_kind=mark", "index": "price_kind=underlying"},
		"grvt":        {"mark": `"MARK"`, "index": `"INDEX"`},
		"edgex":       {"mark": "priceType=MARK_PRICE", "index": "priceType=INDEX_PRICE"},
		"pacifica":    {"mark": "kline/mark"},
		"kucoin":      {},
		"cryptocom":   {},
		"deribit":     {},
		"hyperliquid": {},
		"lighter":     {},
		"dydx":        {},
		"coinbase":    {},
	}
	const symbol = "BTC/USDT:USDT"
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			v, err := New(name, map[string]interface{}{banexg.OptProxy: "no"})
			if err != nil {
				t.Fatal(err)
			}
			exg := v.(interface{ GetExg() *banexg.Exchange }).GetExg()
			var sent []string
			exg.HttpClient = &http.Client{Transport: wireFunc(func(r *http.Request) (*http.Response, error) {
				line := r.URL.String()
				if r.Body != nil {
					body, _ := io.ReadAll(r.Body)
					line += " " + string(body)
				}
				sent = append(sent, line)
				return &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
			})}
			exg.EnableRateLimit = banexg.BoolFalse
			market := &banexg.Market{ID: "BTC", Symbol: symbol, Base: "BTC", Quote: "USDT", Settle: "USDT", BaseID: "BTC",
				QuoteID: "USDT", Type: banexg.MarketLinear, Linear: true, Swap: true, Contract: true}
			exg.Markets = banexg.MarketMap{symbol: market}
			exg.MarketsById = banexg.MarketArrMap{"BTC": {market}}
			fetch := func(params map[string]interface{}) *errs.Error {
				sent = nil
				params[banexg.ParamRetry] = 1
				_, err := v.(banexg.OHLCVFetcher).FetchOHLCV(symbol, "1h", 1700000000000, 3, params)
				return err
			}
			for _, kind := range []string{"mark", "index", "premiumIndex"} {
				err := fetch(map[string]interface{}{banexg.ParamPriceType: kind})
				if part, ok := want[kind]; ok {
					if len(sent) == 0 || !strings.Contains(sent[0], part) {
						t.Errorf("%s: want %q, sent %v err %v", kind, part, sent, err)
					}
				} else if err == nil || err.Code != errs.CodeNotSupport || len(sent) != 0 {
					t.Errorf("%s: want NotSupport and no request, sent %v err %v", kind, sent, err)
				}
			}
			if err := fetch(map[string]interface{}{"price": "mark"}); err == nil || err.Code != errs.CodeParamInvalid || len(sent) != 0 {
				t.Errorf("old key price: sent %v err %v", sent, err)
			}
		})
	}
}
