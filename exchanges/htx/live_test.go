package htx

import (
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit HTX's public endpoints (no keys). Run with BANEXG_LIVE=1.
func liveExchange(t *testing.T) *HTX {
	t.Helper()
	banexgtest.LiveOnly(t)
	log.Setup("info", "")
	exg, err := New(nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatalf("load markets: %v", err)
	}
	return exg
}

const (
	symSpot = "BTC/USDT"
	symLin  = "BTC/USDT:USDT"
)

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symLin} {
		m, err := exg.GetMarket(sym)
		if err != nil || m.ID == "" || !m.Active || m.Precision.Price <= 0 {
			t.Fatalf("%s: %+v %v", sym, m, err)
		}
		t.Logf("%s id=%s cs=%v prec=%+v amt=%+v", sym, m.ID, m.ContractSize, *m.Precision, m.Limits.Amount)
	}
	t.Logf("total markets: %d", len(exg.Markets))
}

func TestLive_TickersOHLCVBook(t *testing.T) {
	exg := liveExchange(t)
	for _, sym := range []string{symSpot, symLin} {
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask <= 0 {
			t.Fatalf("%s ticker %+v %v", sym, tk, err)
		}
		ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].Close <= 0 {
			t.Fatalf("%s ohlcv %v %v", sym, ks, err)
		}
		ks, err = exg.FetchOHLCV(sym, "1h", ks[0].Time, 3, nil)
		if err != nil || len(ks) == 0 || len(ks) > 3 {
			t.Fatalf("%s ohlcv since %v %v", sym, ks, err)
		}
		book, err := exg.FetchOrderBook(sym, 5, nil)
		if err != nil || len(book.Bids.Price) != 5 || len(book.Asks.Price) != 5 || book.Bids.Price[0] >= book.Asks.Price[0] {
			t.Fatalf("%s book %+v %v", sym, book, err)
		}
		t.Logf("%s last=%v bid=%v/%v ask=%v/%v klines=%d", sym, tk.Last, tk.Bid, tk.BidVolume, tk.Ask, tk.AskVolume, len(ks))
	}
	all, err := exg.FetchTickers(nil, map[string]interface{}{"market": "linear"})
	if err != nil || len(all) < 100 {
		t.Fatalf("linear tickers %d %v", len(all), err)
	}
}

func TestLive_Funding(t *testing.T) {
	exg := liveExchange(t)
	fr, err := exg.FetchFundingRate(symLin, nil)
	if err != nil || fr.FundingTimestamp <= 0 || fr.NextFundingTimestamp <= fr.FundingTimestamp {
		t.Fatalf("funding %+v %v", fr, err)
	}
	hist, err := exg.FetchFundingRateHistory(symLin, 0, 5, nil)
	if err != nil || len(hist) != 5 || hist[0].Timestamp >= hist[4].Timestamp {
		t.Fatalf("history %v %v", hist, err)
	}
	all, err := exg.FetchFundingRates(nil, nil)
	if err != nil || len(all) < 100 {
		t.Fatalf("all funding %d %v", len(all), err)
	}
}

// TestLive_BadKey shows that signed requests reach the private endpoints and are rejected as key errors.
func TestLive_BadKey(t *testing.T) {
	liveExchange(t) // skip unless live tests are enabled
	exg, err := New(map[string]interface{}{"ApiKey": "badkey", "ApiSecret": "badsecret"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = exg.FetchBalance(nil)
	t.Logf("spot balance: %v", err)
	if err == nil {
		t.Fatal("expected error")
	}
	_, err = exg.FetchBalance(map[string]interface{}{"market": "linear"})
	t.Logf("linear balance: %v", err)
	if err == nil {
		t.Fatal("expected error")
	}
}

const symInv = "BTC/USD:BTC"

// TestLive_Inverse covers the public data of coin-margined swaps, including the public streams.
func TestLive_Inverse(t *testing.T) {
	banexgtest.LiveOnly(t)
	exg, err := New(map[string]interface{}{banexg.OptCareMarkets: []string{banexg.MarketInverse}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	m, err := exg.GetMarket(symInv)
	if err != nil || !m.Inverse || m.ContractSize != 100 || !m.Active {
		t.Fatalf("market %+v %v", m, err)
	}
	tk, err := exg.FetchTicker(symInv, nil)
	if err != nil || tk.Last <= 0 || tk.Bid <= 0 || tk.Ask <= tk.Bid || tk.BaseVolume <= 0 {
		t.Fatalf("ticker %+v %v", tk, err)
	}
	ks, err := exg.FetchOHLCV(symInv, "1h", 0, 5, nil)
	if err != nil || len(ks) != 5 || ks[4].Close <= 0 || ks[4].Quote != ks[4].Volume*100 {
		t.Fatalf("klines %v %v", ks, err)
	}
	book, err := exg.FetchOrderBook(symInv, 5, nil)
	if err != nil || len(book.Bids.Price) != 5 || book.Bids.Price[0] >= book.Asks.Price[0] {
		t.Fatalf("book %+v %v", book, err)
	}
	fr, err := exg.FetchFundingRate(symInv, nil)
	if err != nil || fr.FundingTimestamp <= 0 {
		t.Fatalf("funding %+v %v", fr, err)
	}
	books, err := exg.WatchOrderBooks([]string{symInv}, 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := banexgtest.Recv(t, books); b.Symbol != symInv || len(b.Bids.Price) == 0 {
		t.Fatalf("ws book %+v", b)
	}
	trades, err := exg.WatchTrades([]string{symInv}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tr := banexgtest.Recv(t, trades, 60*time.Second); tr.Symbol != symInv || tr.Amount < 1 || tr.Cost != tr.Amount*100 {
		t.Fatalf("ws trade %+v", tr)
	}
	t.Logf("%s last=%v funding=%v", symInv, tk.Last, fr.FundingRate)
}

// TestLive_BadKeyPrivate shows that the legacy inverse endpoints and V5 algo endpoints are reached with signed
// requests, and logs how both private streams answer a login with a bad key.
func TestLive_BadKeyPrivate(t *testing.T) {
	liveExchange(t)
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "badkey", banexg.OptApiSecret: "badsecret",
		banexg.OptCareMarkets: []string{banexg.MarketSpot, banexg.MarketLinear, banexg.MarketInverse}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = exg.FetchOpenOrders(symInv, 0, 0, nil)
	t.Logf("inverse open orders: %v", err)
	if err == nil {
		t.Fatal("expected error")
	}
	_, err = exg.FetchOpenOrders(symLin, 0, 0, map[string]interface{}{banexg.ParamAlgoOrder: true})
	t.Logf("linear algo open orders: %v", err)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, mt := range []string{banexg.MarketSpot, banexg.MarketLinear} {
		if _, err = exg.WatchMyTrades(map[string]interface{}{banexg.ParamMarket: mt}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(4 * time.Second) // the login answers are logged by the handler
}
