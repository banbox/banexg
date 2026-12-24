package binance

import (
	"net/url"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

const qaOption = "BTC/USDT:USDT-270101-57500-C"

// qaExchange has one spot, one COIN-M and one option market (option markets are also Linear) against a stub.
func qaExchange(t *testing.T, h banexgtest.Handler) (*Binance, *banexgtest.Stub) {
	t.Helper()
	stub := banexgtest.NewStub(t, h)
	e, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "key", banexg.OptApiSecret: "sec", banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	e.EnableRateLimit = banexg.BoolFalse
	for _, host := range []string{HostPublic, HostFApiPublic, HostFApiPrivate, HostDApiPublic,
		HostDApiPrivate, HostPrivate, HostSApi, HostEApiPublic, HostEApiPrivate} {
		e.Hosts.Prod[host] = stub.URL
	}
	prec := &banexg.Precision{Price: 5, Amount: 0.01, ModePrice: banexg.PrecModeTickSize, ModeAmount: banexg.PrecModeTickSize}
	e.Markets = banexg.MarketMap{
		qaOption: {ID: "BTC-270101-57500-C", Symbol: qaOption, Base: "BTC", Quote: "USDT", Settle: "USDT",
			Type: banexg.MarketOption, Option: true, Linear: true, Contract: true, Precision: prec},
		"BTC/USD:BTC": {ID: "BTCUSD_PERP", Symbol: "BTC/USD:BTC", Base: "BTC", Quote: "USD", Settle: "BTC",
			Type: banexg.MarketInverse, Inverse: true, Swap: true, Contract: true},
		"BTC/USDT": {ID: "BTCUSDT", Symbol: "BTC/USDT", Base: "BTC", Quote: "USDT", Type: banexg.MarketSpot, Spot: true},
		"ETH/USDT": {ID: "ETHUSDT", Symbol: "ETH/USDT", Base: "ETH", Quote: "USDT", Type: banexg.MarketSpot, Spot: true},
	}
	e.MarketsById = banexg.MarketArrMap{}
	for _, m := range e.Markets {
		e.MarketsById[m.ID] = []*banexg.Market{m}
	}
	return e, stub
}

func TestOptionKlinesDecodeRows(t *testing.T) {
	e, _ := qaExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(banexgtest.Fixture(t, "option_klines.json"))
	})
	rows, err := e.FetchOHLCV(qaOption, "1d", 0, 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	k := rows[0]
	if len(rows) != 3 || k.Time != 1797811200000 || k.Open != 110 || k.Low != 50 || k.Close != 55 ||
		k.Volume != 30.06 || k.Quote != 2961.7 || k.BuyVolume != 1.42 || k.TradeNum != 28 {
		t.Fatalf("rows=%d first=%+v", len(rows), k)
	}
}

func TestOptionOrderGoesToEapi(t *testing.T) {
	e, stub := qaExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(`{"orderId":1,"symbol":"BTC-270101-57500-C","status":"NEW","clientOrderId":"c1"}`)
	})
	_, err := e.CreateOrder(qaOption, banexg.OdTypeLimit, banexg.OdSideBuy, 0.01, 100, map[string]interface{}{
		banexg.ParamClientOrderId: "c1", banexg.ParamPostOnly: true, banexg.ParamRetry: 0})
	if err != nil {
		t.Fatal(err)
	}
	req := stub.Last("POST", "/order")
	q, _ := url.ParseQuery(req.Query + "&" + req.Body)
	if q.Get("clientOrderId") != "c1" || q.Has("newClientOrderId") || q.Get("type") != "LIMIT" ||
		q.Get("timeInForce") != "GTX" || q.Get("quantity") != "0.01" || q.Get("price") != "100" {
		t.Fatalf("wire: %s %s", req.Query, req.Body)
	}
	for name, p := range map[string]map[string]interface{}{
		"marginMode": {banexg.ParamMarginMode: "cross"}, "positionSide": {banexg.ParamPositionSide: "long"},
	} {
		if _, err := e.CreateOrder(qaOption, banexg.OdTypeLimit, banexg.OdSideBuy, 0.01, 100, p); err == nil || err.Code != errs.CodeNotSupport {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := e.SetLeverage(3, qaOption, nil); err == nil {
		t.Fatal("options have no leverage")
	}
	if len(stub.Reqs()) != 1 {
		t.Fatalf("refused calls must send nothing: %+v", stub.Reqs())
	}
}

// The USD-M host and the option host share the stub, so the path prefix tells them apart.
func TestOptionOrderHost(t *testing.T) {
	e, stub := qaExchange(t, func(r *banexgtest.Req) banexgtest.Reply { return banexgtest.OK(`{}`) })
	e.Hosts.Prod[HostFApiPrivate] = stub.URL + "/fapi"
	e.Hosts.Prod[HostEApiPrivate] = stub.URL + "/eapi"
	_, _ = e.CreateOrder(qaOption, banexg.OdTypeLimit, banexg.OdSideBuy, 0.01, 100, map[string]interface{}{banexg.ParamRetry: 0})
	if reqs := stub.Reqs(); len(reqs) != 1 || !strings.HasPrefix(reqs[0].Path, "/eapi/") {
		t.Fatalf("option order sent to %+v", reqs)
	}
}

func TestInverseFundingRateDecodesArray(t *testing.T) {
	e, _ := qaExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(banexgtest.Fixture(t, "dapi_premium_index.json"))
	})
	got, err := e.FetchFundingRate("BTC/USD:BTC", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Symbol != "BTC/USD:BTC" || got.FundingRate != 0.0000707 || got.MarkPrice == 0 {
		t.Fatalf("%+v", got)
	}
}

func TestFetchTickersKeepsRequestedSymbols(t *testing.T) {
	e, _ := qaExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(`[{"symbol":"BTCUSDT","lastPrice":"1"},{"symbol":"ETHUSDT","lastPrice":"2"}]`)
	})
	got, err := e.FetchTickers([]string{"ETH/USDT"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Symbol != "ETH/USDT" {
		t.Fatalf("%d tickers", len(got))
	}
}

func TestOrderBookLimitRoundedUpThenCut(t *testing.T) {
	e, stub := qaExchange(t, func(r *banexgtest.Req) banexgtest.Reply {
		return banexgtest.OK(`{"bids":[["9","1"],["8","1"],["7","1"]],"asks":[["10","1"],["11","1"],["12","1"]],"T":1}`)
	})
	for _, c := range []struct {
		symbol, want string
	}{{qaOption, "limit=10"}, {"BTC/USDT", "limit=5"}} {
		book, err := e.FetchOrderBook(c.symbol, 2, nil)
		if err != nil {
			t.Fatal(err)
		}
		if q := stub.Last("GET", "/depth").Query; !strings.Contains(q, c.want) {
			t.Fatalf("%s query %s", c.symbol, q)
		}
		if len(book.Asks.Price) != 2 || book.Asks.Price[0] != 10 || len(book.Bids.Price) != 2 || book.Bids.Price[0] != 9 {
			t.Fatalf("%s book %v %v", c.symbol, book.Asks.Price, book.Bids.Price)
		}
	}
}

func TestCredentialErrorCodes(t *testing.T) {
	for _, err := range []*errs.Error{
		newBinanceError(-2008, "Invalid Api-Key ID."),
		newBinanceError(-1000, "No agent found"),
	} {
		if err.Code != errs.CodeAccKeyError {
			t.Fatalf("%v: %s", err.Short(), err.CodeName())
		}
	}
}
