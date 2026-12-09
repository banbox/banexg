package binance

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
)

// USD-M algo endpoint takes activatePrice; activationPrice is silently ignored by Binance.
func TestCreateAlgoOrderUsesActivatePrice(t *testing.T) {
	var form url.Values
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.Form
		_, _ = w.Write([]byte(`{"algoId":1,"clientAlgoId":"c","algoType":"CONDITIONAL","orderType":"TRAILING_STOP_MARKET","symbol":"BTCUSDT","side":"SELL","algoStatus":"NEW"}`))
	})
	market := e.Markets["BTC/USDT:USDT"]
	market.Precision = &banexg.Precision{Price: 0.1, Amount: 0.001, ModePrice: banexg.PrecModeTickSize, ModeAmount: banexg.PrecModeTickSize}
	args := map[string]interface{}{"type": "TRAILING_STOP_MARKET", "callbackRate": 1.0, banexg.ParamActivationPrice: 50000.0}
	if _, err := e.createAlgoOrder(market, args, 1); err != nil {
		t.Fatal(err)
	}
	if form.Get("activatePrice") == "" || form.Has("activationPrice") {
		t.Fatalf("unexpected form: %v", form)
	}
}

func TestFetchBalanceIsolatedJoinsSymbols(t *testing.T) {
	var got string
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query().Get("symbols")
		_, _ = w.Write([]byte(`{"assets":[]}`))
	})
	e.MarketType = banexg.MarketMargin
	e.Hosts.Prod[HostSApi] = e.Hosts.Prod[HostFApiPrivate]
	e.Markets["BTC/USDT"] = &banexg.Market{ID: "BTCUSDT", Symbol: "BTC/USDT", Type: banexg.MarketMargin, Spot: true, Margin: true}
	e.Markets["ETH/USDT"] = &banexg.Market{ID: "ETHUSDT", Symbol: "ETH/USDT", Type: banexg.MarketMargin, Spot: true, Margin: true}
	_, err := e.FetchBalance(map[string]interface{}{
		banexg.ParamMarket: banexg.MarketMargin, banexg.ParamMarginMode: banexg.MarginIsolated,
		"symbols": []string{"BTC/USDT", "ETH/USDT"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "BTCUSDT,ETHUSDT" {
		t.Fatalf("symbols=%q", got)
	}
}

func TestEditOrderAppliesPrecision(t *testing.T) {
	var form url.Values
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.Form
		_, _ = w.Write([]byte(`{"orderId":1,"symbol":"BTCUSDT","status":"NEW","type":"LIMIT","side":"BUY"}`))
	})
	e.Markets["BTC/USDT:USDT"].Precision = &banexg.Precision{Price: 0.1, Amount: 0.001, ModePrice: banexg.PrecModeTickSize, ModeAmount: banexg.PrecModeTickSize}
	if _, err := e.EditOrder("BTC/USDT:USDT", "1", "buy", 0.1+0.2, 100.30000000000001, nil); err != nil {
		t.Fatal(err)
	}
	if form.Get("quantity") != "0.3" || form.Get("price") != "100.3" {
		t.Fatalf("unexpected form: %v", form)
	}
}

func TestAccountUpdatePositionsFollowRestConvention(t *testing.T) {
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {})
	e.MarketsById = banexg.MarketArrMap{"BTCUSDT": []*banexg.Market{e.Markets["BTC/USDT:USDT"]}}
	if _, err := e.GetAccount(""); err != nil {
		t.Fatal(err)
	}
	client := &banexg.WsClient{AccName: "", MarketType: banexg.MarketLinear}
	update := func(pa string) {
		e.handleAccountUpdate(client, map[string]string{"E": "1", "a": `{"m":"ORDER","B":[],"P":[{"s":"BTCUSDT","pa":"` + pa + `","ep":"100","up":"0","mt":"cross","iw":"0","ps":"BOTH"}]}`})
	}
	acc, _ := e.GetAccount("")
	check := func(side string, contracts float64) {
		t.Helper()
		pos := acc.MarPositions[banexg.MarketLinear]
		if len(pos) != 1 || pos[0].Side != side || pos[0].Contracts != contracts || pos[0].Hedged {
			t.Fatalf("want %s %v, got %+v", side, contracts, pos)
		}
	}
	update("-0.5")
	check(banexg.PosSideShort, 0.5)
	update("0.2") // flip in one-way mode must replace, not duplicate
	check(banexg.PosSideLong, 0.2)
}

func TestParseMyTradeSpotBaseFeeQuoteCost(t *testing.T) {
	tr := parseMyTrade(map[string]string{"s": "BTCUSDT", "L": "50000", "l": "0.1", "n": "0.0001", "N": "BTC", "X": "FILLED", "i": "1"})
	if tr.Fee.QuoteCost != 5 {
		t.Fatalf("quote cost=%v", tr.Fee.QuoteCost)
	}
}

func TestGetLeverageUsesBracketOfNotional(t *testing.T) {
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {})
	e.LeverageBrackets = map[string]*SymbolLvgBrackets{"BTC/USDT:USDT": {Brackets: []*LvgBracket{
		{BaseLvgBracket: BaseLvgBracket{InitialLeverage: 125}, Floor: 0},
		{BaseLvgBracket: BaseLvgBracket{InitialLeverage: 100}, Floor: 50000},
		{BaseLvgBracket: BaseLvgBracket{InitialLeverage: 50}, Floor: 600000},
	}}}
	for notional, want := range map[float64]float64{100: 125, 50000: 100, 700000: 50} {
		if _, got := e.GetLeverage("BTC/USDT:USDT", notional, ""); got != want {
			t.Fatalf("notional %v: max leverage %v, want %v", notional, got, want)
		}
	}
}

func TestFetchIncomeHistoryOmitsUnsetParams(t *testing.T) {
	var q url.Values
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.Query()
		_, _ = w.Write([]byte(`[]`))
	})
	if _, err := e.FetchIncomeHistory("", "BTC/USDT:USDT", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"startTime", "limit", "incomeType"} {
		if q.Has(k) {
			t.Fatalf("%s must not be sent: %v", k, q)
		}
	}
}
