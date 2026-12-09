package deribit

import (
	"os"
	"sort"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live smoke tests hit Deribit's public endpoints (no keys). Run with BANEXG_LIVE=1; add DERIBIT_ENV=test to
// run them against test.deribit.com instead of production.
func liveExchange(t *testing.T) *Deribit {
	t.Helper()
	if os.Getenv("BANEXG_LIVE") != "1" {
		t.Skip("set BANEXG_LIVE=1 to run live public endpoint tests")
	}
	log.Setup("info", "")
	var opts map[string]interface{}
	if os.Getenv("DERIBIT_ENV") == "test" {
		opts = map[string]interface{}{banexg.OptEnv: "test"}
	}
	exg, err := retry(func() (*Deribit, *errs.Error) { return New(opts) })
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	mustOk(t, "load markets", func() (banexg.MarketMap, *errs.Error) { return exg.LoadMarkets(false, nil) })
	return exg
}

const (
	symInvPerp = "BTC/USD:BTC"
	symLinPerp = "BTC/USDC:USDC"
	symSpot    = "BTC/USDC"
)

// nearOption picks the liquid-ish active option of a type with the nearest expiry that is more than a day away.
func nearOption(t *testing.T, exg *Deribit, inverse bool) *banexg.Market {
	t.Helper()
	var opts []*banexg.Market
	for _, m := range exg.Markets {
		if m.Option && m.Active && m.Inverse == inverse && m.Base == "BTC" && m.Expiry > time.Now().UnixMilli()+36*3600*1000 {
			opts = append(opts, m)
		}
	}
	if len(opts) == 0 {
		t.Fatalf("no BTC option found (inverse=%v)", inverse)
	}
	sort.Slice(opts, func(i, j int) bool {
		if opts[i].Expiry != opts[j].Expiry {
			return opts[i].Expiry < opts[j].Expiry
		}
		return opts[i].Strike < opts[j].Strike
	})
	return opts[len(opts)/2]
}

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	count := map[string]int{}
	for _, m := range exg.Markets {
		count[m.Type]++
	}
	t.Logf("markets by type: %v", count)
	for _, typ := range []string{"spot", "linear", "inverse", "option"} {
		if count[typ] == 0 {
			t.Fatalf("no %s markets", typ)
		}
	}
	for _, sym := range []string{symInvPerp, symLinPerp, symSpot} {
		m, err := exg.GetMarket(sym)
		if err != nil || !m.Active || m.Precision.Price <= 0 || m.Precision.Amount <= 0 {
			t.Fatalf("%s: %v %+v", sym, err, m)
		}
		t.Logf("%s id=%s type=%s linear=%v inverse=%v settle=%s prec=%+v", sym, m.ID, m.Type, m.Linear, m.Inverse, m.Settle, *m.Precision)
	}
	inv, lin := nearOption(t, exg, true), nearOption(t, exg, false)
	t.Logf("inverse option %s id=%s strike=%v type=%s expiry=%s", inv.Symbol, inv.ID, inv.Strike, inv.OptionType, inv.ExpiryDatetime)
	t.Logf("linear option %s id=%s strike=%v type=%s settle=%s", lin.Symbol, lin.ID, lin.Strike, lin.OptionType, lin.Settle)
	if inv.Strike <= 0 || inv.OptionType == "" || inv.Expiry == 0 || inv.Settle != "BTC" || !inv.Inverse {
		t.Fatalf("inverse option fields: %+v", inv)
	}
	if lin.Settle != "USDC" || !lin.Linear {
		t.Fatalf("linear option fields: %+v", lin)
	}
}

func TestLive_TickersOHLCVBook(t *testing.T) {
	exg := liveExchange(t)
	opt := nearOption(t, exg, true)
	for _, sym := range []string{symInvPerp, symLinPerp, symSpot, opt.Symbol} {
		tk, err := exg.FetchTicker(sym, nil)
		if err != nil || tk.Last <= 0 && sym != opt.Symbol || tk.MarkPrice <= 0 || tk.Bid <= 0 && sym != opt.Symbol || tk.Ask < tk.Bid { // an idle option has no last price
			t.Fatalf("ticker %s: %v %+v", sym, err, tk)
		}
		t.Logf("ticker %s last=%v bid=%v ask=%v baseVol=%v quoteVol=%v pct=%v mark=%v", sym, tk.Last, tk.Bid, tk.Ask, tk.BaseVolume, tk.QuoteVolume, tk.Percentage, tk.MarkPrice)
		if sym == symSpot && os.Getenv("DERIBIT_ENV") == "test" {
			continue // the testnet BTC_USDC spot market is routed to Coinbase: no chart data
		}
		ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
		if err != nil || len(ks) < 1 || ks[len(ks)-1].High < ks[len(ks)-1].Low {
			if sym != opt.Symbol {
				t.Fatalf("ohlcv %s: %v %v", sym, err, ks)
			}
		}
		if sym == opt.Symbol {
			continue
		}
		since := time.Now().Add(-48*time.Hour).UnixMilli() / 3600000 * 3600000
		ks, err = exg.FetchOHLCV(sym, "1h", since, 0, nil)
		if err != nil || len(ks) < 40 || ks[0].Time != since || ks[0].Time >= ks[len(ks)-1].Time {
			t.Fatalf("ohlcv since %s: %v len=%d", sym, err, len(ks))
		}
		ob, err := exg.FetchOrderBook(sym, 5, nil)
		if err != nil || ob.Asks.Depth == 0 || ob.Bids.Price[0] >= ob.Asks.Price[0] || ob.Nonce == 0 {
			t.Fatalf("book %s: %v %+v", sym, err, ob)
		}
		t.Logf("book %s bid=%v/%v ask=%v/%v change_id=%d", sym, ob.Bids.Price[0], ob.Bids.Size[0], ob.Asks.Price[0], ob.Asks.Size[0], ob.Nonce)
	}
	tk, err := exg.FetchTicker(opt.Symbol, nil)
	if err != nil || tk.Info.Map()["greeks"] == nil || tk.Info.Map()["mark_iv"] == nil {
		t.Fatalf("option ticker greeks/iv in Info: %v %v", err, tk)
	}
	t.Logf("option %s mark=%v iv=%v greeks=%v underlying=%v", opt.Symbol, tk.MarkPrice, tk.Info.Map()["mark_iv"], tk.Info.Map()["greeks"], tk.Info.Map()["underlying_price"])
	all, err := exg.FetchTickers(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketInverse})
	if err != nil || len(all) < 5 {
		t.Fatalf("all inverse tickers: %v len=%d", err, len(all))
	}
	opts, err := exg.FetchTickers([]string{opt.Symbol, symInvPerp, symLinPerp, symSpot, "ETH/USD:ETH", "ETH/USDC:USDC", "ETH/USDC", "SOL/USDC:USDC", "XRP/USDC:USDC"}, nil)
	if err != nil || len(opts) != 9 {
		t.Fatalf("tickers by summary: %v len=%d", err, len(opts))
	}
	px, err := banexgtest.PriceMap(exg, symSpot, nil)
	if err != nil || px[symSpot] <= 0 {
		t.Fatalf("ticker price: %v %v", err, px)
	}
}

func TestLive_Funding(t *testing.T) {
	exg := liveExchange(t)
	fr, err := exg.FetchFundingRate(symInvPerp, nil)
	if err != nil || fr.MarkPrice <= 0 {
		t.Fatalf("funding rate: %v %+v", err, fr)
	}
	t.Logf("funding %+v", *fr)
	all, err := exg.FetchFundingRates([]string{symInvPerp, symLinPerp}, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("funding rates: %v %v", err, all)
	}
	his, err := exg.FetchFundingRateHistory(symInvPerp, time.Now().Add(-5*24*time.Hour).UnixMilli(), 0, nil)
	if err != nil || len(his) < 10 || his[0].Timestamp > his[len(his)-1].Timestamp {
		t.Fatalf("funding history: %v len=%d", err, len(his))
	}
	t.Logf("funding history n=%d first=%+v", len(his), *his[0])
}

// An unauthenticated private call must come back as a mapped error, not a panic or raw body.
func TestLive_PrivateWithoutKeys(t *testing.T) {
	exg := liveExchange(t)
	_, err := exg.FetchBalance(nil)
	if err == nil {
		t.Fatal("expected an error without credentials")
	}
	t.Logf("balance without keys: %v", err)
}

func TestLive_Ws(t *testing.T) {
	exg := liveExchange(t)
	defer exg.Close()
	opt := nearOption(t, exg, true)
	books, err := exg.WatchOrderBooks([]string{symInvPerp, opt.Symbol}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{symInvPerp}, nil)
	if err != nil {
		t.Fatal(err)
	}
	candles, err := exg.WatchOHLCVs([][2]string{{symInvPerp, "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{symInvPerp, opt.Symbol}, nil)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(40 * time.Second)
	updates := map[string]int{}
	var gotT, gotC, gotM bool
	for !(gotT && gotC && gotM && updates[symInvPerp] >= 20) {
		select {
		case b := <-books:
			if snap := b.Snapshot(1); len(snap.Bids) > 0 && len(snap.Asks) > 0 && snap.Bids[0][0] >= snap.Asks[0][0] { // the push keeps being updated
				t.Fatalf("crossed book %s: %v / %v", b.Symbol, snap.Bids[0][0], snap.Asks[0][0])
			}
			updates[b.Symbol]++
		case tr := <-trades:
			gotT = tr.Symbol == symInvPerp && tr.Price > 0 && tr.Amount > 0 && (tr.Side == "buy" || tr.Side == "sell")
		case c := <-candles:
			gotC = c.Symbol == symInvPerp && c.TimeFrame == "1m" && c.Close > 0
		case m := <-marks:
			gotM = m[symInvPerp] > 0 || m[opt.Symbol] > 0
		case <-timeout:
			t.Fatalf("ws timeout: books=%v trades=%v candles=%v mark=%v", updates, gotT, gotC, gotM)
		}
	}
	t.Logf("ws book updates %v", updates)
	if err := exg.UnWatchTrades([]string{symInvPerp}, nil); err != nil {
		t.Fatal(err)
	}
	if err := exg.UnWatchOrderBooks([]string{symInvPerp, opt.Symbol}, nil); err != nil {
		t.Fatal(err)
	}
}
