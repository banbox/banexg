package bex

import (
	"maps"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// Recorded answers of the venues' time endpoints (2026-12-23; htx spot as in its documentation), with the docs.
var timeCases = []struct {
	venue, market, body string
	want                int64
}{
	// https://www.okx.com/docs-v5/en/
	{"okx", "", `{"code":"0","data":[{"ts":"1798058708384"}],"msg":""}`, 1798058708384},
	// https://bybit-exchange.github.io/docs/v5/market/time
	{"bybit", "", `{"retCode":0,"retMsg":"OK","result":{"timeSecond":"1798058709","timeNano":"1798058709092074079","timeMicro":"1798058709092074"},"retExtInfo":{},"time":1798058709092}`, 1798058709092},
	// https://www.kucoin.com/docs-new/rest/spot-trading/market-data/get-server-time
	{"kucoin", "spot", `{"code":"200000","data":1798058709786}`, 1798058709786},
	// https://www.kucoin.com/docs-new/rest/futures-trading/market-data/get-server-time
	{"kucoin", "linear", `{"code":"200000","data":1798058712103}`, 1798058712103},
	// https://huobiapi.github.io/docs/spot/v1/en/
	{"htx", "spot", `{"data":1798057004714,"status":"ok"}`, 1798057004714},
	// https://huobiapi.github.io/docs/usdt_swap/v1/en/
	{"htx", "linear", `{"status":"ok","ts":1798058729819}`, 1798058729819},
	// https://mexcdevelop.github.io/apidocs/spot_v3_en/
	{"mexc", "spot", `{"serverTime":1798058730677}`, 1798058730677},
	// https://mexcdevelop.github.io/apidocs/contract_v1_en/
	{"mexc", "linear", `{"success":true,"code":0,"data":1798058731403}`, 1798058731403},
	// https://docs.deribit.com/api-reference/supporting/public-get_time
	{"deribit", "", `{"jsonrpc":"2.0","result":1798058733898,"usIn":1798058733898731,"usOut":1798058733898799,"usDiff":68,"testnet":false}`, 1798058733898},
	// https://api-docs.grvt.io/
	{"grvt", "", `{"server_time": 1798058734758}`, 1798058734758},
	// https://docs.backpack.exchange/
	{"backpack", "", `1798058735305`, 1798058735305},
	// https://docs.cdp.coinbase.com/api-reference/advanced-trade-api/rest-api/public/get-server-time
	{"coinbase", "", `{"iso":"2026-12-23T20:45:35Z","epochSeconds":"1798058735","epochMillis":"1798058735753"}`, 1798058735753},
	// https://docs.kraken.com/exchange/guides/futures/rest
	{"kraken", "", `{"result":"success","serverTime":"2026-12-23T20:45:36.59Z","instrumentStatus":[{"tradeable":"PF_XBTUSD","experiencingDislocation":false,"priceDislocationDirection":null,"experiencingExtremeVolatility":false,"extremeVolatilityInitialMarginMultiplier":1}]}`, 1798058736590},
	// https://www.gate.com/docs/developers/apiv4/
	{"gate", "", `{"server_time":1798058737832}`, 1798058737832},
	// https://www.bitget.com/docs/classic/rest-api
	{"bitget", "", `{"code":"00000","msg":"success","requestTime":1798058738232,"data":{"serverTime":"1798058738232"}}`, 1798058738232},
	// https://github.com/BingX-API/api-ai-skills
	{"bingx", "", `{"code":0,"msg":"","data":{"serverTime":1798058738942}}`, 1798058738942},
	// https://docs.lighter.xyz/api/system/status.md
	{"lighter", "", `{"status":200,"network_id":1,"timestamp":1798058739}`, 1798058739500},
	// https://docs.paradex.trade/api/prod/system/get-time-unix-milliseconds
	{"paradex", "", `{"server_time":"1798058739813"}`, 1798058739813},
	// https://edgex-1.gitbook.io/edgex-documentation/api-v2/public-api/metadata-api
	{"edgex", "", `{"code":"SUCCESS","data":{"timeMillis":"1798058740226"},"errorParam":null,"msg":null,"requestTime":"1798058740226","responseTime":"1798058740226","traceId":""}`, 1798058740226},
	// https://docs.dydx.xyz/indexer-client/http
	{"dydx", "", `{"iso":"2026-12-23T20:45:40.797Z","epoch":1798058740.797}`, 1798058740797},
	// no documented endpoint: info type exchangeStatus
	{"hyperliquid", "", `{"specialStatuses":null,"time":1798058741289}`, 1798058741289},
}

func TestFetchServerTime(t *testing.T) {
	for _, c := range timeCases {
		srv := banexgtest.NewStub(t, func(*banexgtest.Req) banexgtest.Reply { return banexgtest.OK(c.body) })
		plain, err := New(c.venue, map[string]interface{}{banexg.OptProxy: "no"})
		if err != nil {
			t.Fatal(c.venue, err)
		}
		hosts := maps.Clone(plain.(interface{ GetExg() *banexg.Exchange }).GetExg().Hosts.Prod)
		for key := range hosts {
			hosts[key] = srv.URL
		}
		opts := map[string]interface{}{banexg.OptProxy: "no", banexg.OptHosts: hosts}
		if c.market != "" {
			opts[banexg.OptMarketType] = c.market
		}
		v, err := New(c.venue, opts)
		if err != nil {
			t.Fatal(c.venue, err)
		}
		clock, ok := v.(banexg.ServerClockFetcher)
		if !ok {
			t.Fatalf("%s: no ServerClockFetcher", c.venue)
		}
		if got, err := clock.FetchServerTime(nil); err != nil || got != c.want {
			t.Errorf("%s %s: %d want %d, %v", c.venue, c.market, got, c.want, err)
		}
	}
}
