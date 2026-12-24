package bex

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// unreached are the venues this test cannot drive to the wire with placeholder credentials and a bare market, and
// what stops each; their own packages cover the order outcome. A venue not listed must send its order.
var unreached = map[string]string{
	"backpack": "Ed25519 seed", "coinbase": "PEM or Ed25519 key", "dydx": "address derived from the key",
	"edgex": "L2 signer key", "extended": "market l2Config", "grvt": "asset id of the market",
	"hyperliquid": "hex client order id", "kraken": "futures credentials", "lighter": "API key index",
	"pacifica": "UUID client order id", "paradex": "system config",
}

// Every venue: once an order request left and the HTTP success cannot be decoded, CreateOrder reports
// execution-unknown with *banexg.OrderUnknown, never a failure a caller would answer by placing a new order.
func TestCreateOrderUnreadableAnswer(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const symbol = "BTC/USDT:USDT"
	for _, name := range []string{"binance", "bybit", "okx", "gate", "bitget", "kucoin", "htx", "mexc", "bingx",
		"kraken", "coinbase", "cryptocom", "deribit", "backpack", "hyperliquid", "aster", "lighter", "paradex",
		"extended", "grvt", "edgex", "pacifica", "dydx"} {
		for _, body := range []string{`<html>ok</html>`, `[[1]]`} {
			v, err := New(name, map[string]interface{}{banexg.OptProxy: "no", banexg.OptTimeSync: false,
				banexg.OptApiKey: key, banexg.OptApiSecret: key, banexg.OptPassword: "p", banexg.OptUID: "1"})
			if err != nil {
				t.Logf("%s: not built: %v", name, err.Short())
				continue
			}
			trader, ok := v.(banexg.OrderTrader)
			if !ok {
				t.Fatalf("%s trades no orders", name)
			}
			exg := v.(interface{ GetExg() *banexg.Exchange }).GetExg()
			var sent []string
			exg.HttpClient = &http.Client{Transport: wireFunc(func(r *http.Request) (*http.Response, error) {
				reply := body
				// deribit places orders with GET
				if r.Method == http.MethodGet && !strings.HasSuffix(r.URL.Path, "/private/buy") {
					reply = `{}`
				} else {
					sent = append(sent, r.Method+" "+r.URL.Path)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
			})}
			exg.EnableRateLimit = banexg.BoolFalse
			market := &banexg.Market{ID: "BTCUSDT", Symbol: symbol, Base: "BTC", Quote: "USDT", Settle: "USDT",
				BaseID: "BTC", QuoteID: "USDT", SettleID: "USDT", Type: banexg.MarketLinear, Linear: true, Swap: true,
				Contract: true, ContractSize: 1, Active: true, Precision: &banexg.Precision{Price: 0.1, Amount: 0.001,
					ModePrice: banexg.PrecModeTickSize, ModeAmount: banexg.PrecModeTickSize},
				Info: banexg.NewInfo([]byte(`{"orderTypes":["LIMIT"]}`))}
			exg.Markets = banexg.MarketMap{symbol: market}
			exg.MarketsById = banexg.MarketArrMap{"BTCUSDT": {market}}
			_, err = trader.CreateOrder(symbol, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 60000,
				map[string]interface{}{banexg.ParamClientOrderId: "12345"})
			switch {
			case len(sent) == 0:
				if unreached[name] == "" {
					t.Errorf("%s: nothing sent: %v", name, short(err))
				}
			case unreached[name] != "":
				t.Errorf("%s now sends its order: drop it from unreached", name)
			case err == nil:
				t.Errorf("%s %s: success from an unreadable answer (sent %v)", name, body, sent)
			default:
				if _, ok := banexg.UnknownOrderOf(err); !ok {
					t.Errorf("%s %s: %s (sent %v)", name, body, err.Short(), sent)
				}
			}
		}
	}
}

func short(err *errs.Error) string {
	if err == nil {
		return "no error"
	}
	return err.Short()
}
