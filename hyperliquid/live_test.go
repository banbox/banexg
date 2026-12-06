package hyperliquid

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
)

// Live smoke tests hit the public mainnet API (no keys, read-only). Run with BANEXG_LIVE=1.
func liveExg(t *testing.T) *Hyperliquid {
	t.Helper()
	if os.Getenv("BANEXG_LIVE") != "1" {
		t.Skip("set BANEXG_LIVE=1 to run live Hyperliquid tests")
	}
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptMarketType: banexg.MarketLinear, banexg.OptContractType: banexg.MarketSwap})
	if err != nil {
		t.Fatal(err)
	}
	return exg
}

func TestLivePublicRest(t *testing.T) {
	exg := liveExg(t)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	btc, ok := markets["BTC/USDC:USDC"]
	if !ok || !btc.Swap || btc.Info["asset"] != 0 {
		t.Fatalf("BTC perp missing: %+v", btc)
	}
	spot, ok := markets["PURR/USDC"]
	if !ok || !spot.Spot || marketAsset(spot) != spotAssetBase {
		t.Fatalf("PURR spot missing: %+v", spot)
	}
	t.Logf("%d markets", len(markets))

	tk, err := exg.FetchTicker("BTC/USDC:USDC", nil)
	if err != nil || tk.Last <= 0 || tk.MarkPrice <= 0 {
		t.Fatalf("ticker %+v %v", tk, err)
	}
	sp, err := exg.FetchTicker("PURR/USDC", map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || sp.Last <= 0 {
		t.Fatalf("spot ticker %+v %v", sp, err)
	}
	prices, err := exg.FetchTickerPrice("ETH/USDC:USDC", nil)
	if err != nil || prices["ETH/USDC:USDC"] <= 0 {
		t.Fatalf("price %v %v", prices, err)
	}
	book, err := exg.FetchOrderBook("BTC/USDC:USDC", 5, nil)
	if err != nil || len(book.Bids.Price) != 5 || book.Bids.Price[0] >= book.Asks.Price[0] {
		t.Fatalf("book %+v %v", book, err)
	}
	// more than one 5000-candle page is not needed here; 1h over the last 3 days
	now := time.Now().UnixMilli()
	kl, err := exg.FetchOHLCV("BTC/USDC:USDC", "1h", now-72*3600*1000, 0, nil)
	if err != nil || len(kl) < 60 {
		t.Fatalf("ohlcv %d %v", len(kl), err)
	}
	if kl[0].Time%(3600*1000) != 0 || kl[0].Time < now-73*3600*1000 {
		t.Fatalf("candle open time must be hour aligned: %d", kl[0].Time)
	}
	for i := 1; i < len(kl); i++ {
		if kl[i].Time != kl[i-1].Time+3600*1000 {
			t.Fatalf("candle gap at %d", i)
		}
	}
	fr, err := exg.FetchFundingRate("BTC/USDC:USDC", nil)
	if err != nil || fr.Interval != "1h" {
		t.Fatalf("funding %+v %v", fr, err)
	}
	hist, err := exg.FetchFundingRateHistory("BTC/USDC:USDC", now-48*3600*1000, 24, nil)
	if err != nil || len(hist) < 20 {
		t.Fatalf("funding hist %d %v", len(hist), err)
	}
	if mm, err := exg.CalcMaintMargin("BTC/USDC:USDC", 1e6); err != nil || mm <= 0 {
		t.Fatalf("maint margin %v %v", mm, err)
	}
}

func TestLivePublicWs(t *testing.T) {
	exg := liveExg(t)
	defer exg.Close()
	books, err := exg.WatchOrderBooks([]string{"BTC/USDC:USDC"}, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	trades, err := exg.WatchTrades([]string{"BTC/USDC:USDC"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	marks, err := exg.WatchMarkPrices([]string{"BTC/USDC:USDC"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	klines, err := exg.WatchOHLCVs([][2]string{{"BTC/USDC:USDC", "1m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(40 * time.Second)
	var gotBook, gotTrade, gotMark, gotKline bool
	for !(gotBook && gotTrade && gotMark && gotKline) {
		select {
		case b := <-books:
			gotBook = len(b.Bids.Price) == 5 && b.Symbol == "BTC/USDC:USDC"
		case tr := <-trades:
			gotTrade = tr.Price > 0 && tr.Amount > 0
		case m := <-marks:
			gotMark = m["BTC/USDC:USDC"] > 0
		case k := <-klines:
			gotKline = k.Close > 0 && k.TimeFrame == "1m"
		case <-timeout:
			t.Fatalf("ws timeout book=%v trade=%v mark=%v kline=%v", gotBook, gotTrade, gotMark, gotKline)
		}
	}
	if err := exg.UnWatchOrderBooks([]string{"BTC/USDC:USDC"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := exg.UnWatchTrades([]string{"BTC/USDC:USDC"}, nil); err != nil {
		t.Fatal(err)
	}
	// spot symbols are addressed through the market param while in contract mode
	spotBooks, err := exg.WatchOrderBooks([]string{"PURR/USDC"}, 3, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-spotBooks:
		if b.Symbol != "PURR/USDC" {
			t.Fatalf("spot book %+v", b)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no spot book")
	}
}

// TestLiveTestnetThrowawayWallet uses a random wallet on the testnet: read-only info queries work for
// any address, and a signed order from the unfunded wallet is rejected with an error naming the
// address the server recovered from our signature, which proves the signing path end to end.
// Nothing is placed or funded.
func TestLiveTestnetThrowawayWallet(t *testing.T) {
	if os.Getenv("BANEXG_LIVE") != "1" {
		t.Skip("set BANEXG_LIVE=1 to run live Hyperliquid tests")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(raw)
	w, werr := onchain.NewWallet(key)
	if werr != nil {
		t.Fatal(werr)
	}
	exg, err := New(map[string]interface{}{banexg.OptProxy: "no", banexg.OptEnv: "test", banexg.OptApiSecret: key,
		banexg.OptMarketType: banexg.MarketLinear, banexg.OptContractType: banexg.MarketSwap})
	if err != nil {
		t.Fatal(err)
	}
	defer exg.Close()
	if exg.WalletAddress() != w.Address() || exg.AccountAddress() != w.Address() {
		t.Fatalf("addresses %s %s", exg.WalletAddress(), exg.AccountAddress())
	}
	bal, err := exg.FetchBalance(nil)
	if err != nil || bal.Total[usdc] != 0 {
		t.Fatalf("balance %+v %v", bal, err)
	}
	if pos, err := exg.FetchPositions(nil, nil); err != nil || len(pos) != 0 {
		t.Fatalf("positions %v %v", pos, err)
	}
	if od, err := exg.FetchOpenOrders("", 0, 0, nil); err != nil || len(od) != 0 {
		t.Fatalf("open orders %v %v", od, err)
	}
	if od, err := exg.FetchOrders("", 0, 0, nil); err != nil || len(od) != 0 {
		t.Fatalf("orders %v %v", od, err)
	}
	if _, err := exg.FetchOrder("BTC/USDC:USDC", "1", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("expect order not found, got %v", err)
	}
	if inc, err := exg.FetchIncomeHistory("", "", 0, 0, nil); err != nil || len(inc) != 0 {
		t.Fatalf("income %v %v", inc, err)
	}
	// signed L1 action: far from the market so that it could never execute even if the wallet were funded
	_, err = exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.01, 1000, nil)
	if err == nil || err.Code != errs.CodeAccKeyError || !strings.Contains(err.Short(), w.Address()) {
		t.Fatalf("expect unknown-wallet rejection naming %s, got %v", w.Address(), err)
	}
	// signed user action (EIP-712 typed data)
	_, err = exg.TransferInternal(usdc, 1, "spot", "perp", nil)
	if err == nil || !strings.Contains(err.Short(), w.Address()) {
		t.Fatalf("unfunded transfer should be rejected naming %s, got %v", w.Address(), err)
	}
	// private ws: first snapshot of the account state arrives for any address
	bals, err := exg.WatchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-bals:
		if b.Total[usdc] != 0 {
			t.Fatalf("ws balance %+v", b)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no ws balance snapshot")
	}
}
