package alpaca

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
)

// Live tests run against the Alpaca PAPER trading environment only (paper-api.alpaca.markets; market data is shared).
// They need BANEXG_LIVE=1 and a paper key pair in APCA_API_KEY_ID / APCA_API_SECRET_KEY, otherwise they skip.
// The exchange is always created with OptEnv=test and every test refuses to run if the trade host is not paper.
// Nothing depends on a fill within a time limit: orders are queued/canceled outside trading hours, and the fill
// check is skipped when the market does not execute the order. All orders are canceled and positions closed at the end.
func liveExchange(t *testing.T) *Alpaca {
	t.Helper()
	banexgtest.LiveOnly(t, "APCA_API_KEY_ID", "APCA_API_SECRET_KEY")
	key, secret := os.Getenv("APCA_API_KEY_ID"), os.Getenv("APCA_API_SECRET_KEY")
	return newPaper(t, key, secret, true)
}

func newPaper(t *testing.T, key, secret string, load bool) *Alpaca {
	t.Helper()
	log.Setup("info", "")
	exg, err := New(map[string]interface{}{banexg.OptApiKey: key, banexg.OptApiSecret: secret, banexg.OptEnv: "test"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if host := exg.GetHost(HostTrade); host != "https://paper-api.alpaca.markets" {
		t.Fatalf("live tests must use the paper trading host, got %s", host)
	}
	if load {
		retry(t, "load markets", func() (banexg.MarketMap, *errs.Error) { return exg.LoadMarkets(false, nil) })
	}
	t.Cleanup(func() { _ = exg.Close() })
	return exg
}

// retry runs fn, and once more after a transient connection failure.
func retry[T any](t *testing.T, name string, fn func() (T, *errs.Error)) T {
	t.Helper()
	res, err := banexgtest.RetryOnce(t, fn)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func wantCode(t *testing.T, name string, err *errs.Error, code int) {
	t.Helper()
	if err == nil || err.Code != code {
		t.Errorf("%s: want error code %d, got %v", name, code, err)
	}
}

func TestLive_Markets(t *testing.T) {
	exg := liveExchange(t)
	if len(exg.Markets) < 5000 {
		t.Fatalf("markets: %d", len(exg.Markets))
	}
	for sym, mic := range map[string]string{"AAPL.US": "XNAS", "SPY.US": "ARCX", "BRK.B.US": "XNYS"} {
		m, err := exg.GetMarket(sym)
		if err != nil || !m.Active || m.ExgReal != mic || m.TimeZone != banexg.TZNewYork || len(m.Sessions) != 1 || m.Info.Map()["fractionable"] != true {
			t.Fatalf("%s: %v %+v", sym, err, m)
		}
	}
	inactive := 0
	for _, m := range exg.Markets {
		if !m.Active {
			inactive++
		}
		if m.ExgReal == "" || strings.Contains(m.ExgReal, " ") {
			t.Fatalf("bad exchange: %+v", m)
		}
	}
	t.Logf("markets %d (%d not tradable)", len(exg.Markets), inactive)
}

func TestLive_MarketData(t *testing.T) {
	exg := liveExchange(t)
	tk := retry(t, "ticker", func() (*banexg.Ticker, *errs.Error) { return exg.FetchTicker("AAPL.US", nil) })
	if tk.Last <= 0 || tk.PreviousClose <= 0 || tk.High < tk.Low {
		t.Fatalf("ticker: %+v", tk)
	}
	ob := retry(t, "book", func() (*banexg.OrderBook, *errs.Error) { return exg.FetchOrderBook("AAPL.US", 1, nil) })
	if bid, bs := ob.Bids.Level(0); bid <= 0 || bs <= 0 {
		t.Fatalf("book: %v %v", bid, bs)
	}
	for _, tf := range []string{"1m", "5m", "15m", "1h", "4h", "1d", "1w", "1M"} {
		ks := retry(t, "ohlcv "+tf, func() ([]*banexg.Kline, *errs.Error) { return exg.FetchOHLCV("AAPL.US", tf, 0, 5, nil) })
		if len(ks) != 5 || ks[0].Time >= ks[4].Time || ks[4].High < ks[4].Low || ks[4].Volume <= 0 {
			t.Fatalf("ohlcv %s: %+v", tf, ks)
		}
	}
	// since/until/limit, and the 2020-08-31 4-for-1 split of AAPL for the adjust modes
	since, until := banexg.DateMS("2020-08-25", banexg.NYLoc), banexg.DateMS("2020-09-02", banexg.NYLoc)
	closes := func(adjust string) []float64 {
		ks := retry(t, "adjust "+adjust, func() ([]*banexg.Kline, *errs.Error) {
			return exg.FetchOHLCV("AAPL.US", "1d", since, 0, map[string]interface{}{"until": until, banexg.ParamAdjust: adjust})
		})
		res := make([]float64, len(ks))
		for i, k := range ks {
			res[i] = k.Close
		}
		return res
	}
	raw, pre, post := closes(""), closes(banexg.AdjPre), closes(banexg.AdjPost)
	if len(raw) < 6 || len(pre) != len(raw) || len(post) != len(raw) || raw[0] < 490 || pre[0] > 125 || post[0] != raw[0] || post[len(post)-1] < 500 {
		t.Fatalf("adjust: raw %v pre %v post %v", raw, pre, post)
	}
	ks := retry(t, "since limit", func() ([]*banexg.Kline, *errs.Error) { return exg.FetchOHLCV("AAPL.US", "1d", since, 3, nil) })
	if len(ks) != 3 || ks[0].Time != raw0Time(t, exg, since) {
		t.Fatalf("since+limit: %+v", ks)
	}
	// more than one page of 1m bars: ascending, no duplicates
	days := retry(t, "paged", func() ([]*banexg.Kline, *errs.Error) {
		return exg.FetchOHLCV("SPY.US", "1m", time.Now().AddDate(0, 0, -30).UnixMilli(), 0, nil)
	})
	if len(days) <= barsPageMax {
		t.Fatalf("paging not exercised: %d bars", len(days))
	}
	for i := 1; i < len(days); i++ {
		if days[i].Time <= days[i-1].Time {
			t.Fatalf("bars not strictly ascending at %d", i)
		}
	}
	_, err := exg.FetchOHLCV("AAPL.US", "7m", 0, 1, map[string]interface{}{"feed": "iex"})
	if err != nil {
		t.Fatalf("7m: %v", err)
	}
	_, err = exg.FetchOHLCV("AAPL.US", "1d", 0, 1, map[string]interface{}{"feed": "sip"})
	t.Logf("sip feed with a free key: %v", err) // a free key cannot query the latest 15 minutes of sip data
}

func raw0Time(t *testing.T, exg *Alpaca, since int64) int64 {
	ks := retry(t, "first bar", func() ([]*banexg.Kline, *errs.Error) { return exg.FetchOHLCV("AAPL.US", "1d", since, 1, nil) })
	return ks[0].Time
}

func TestLive_CalendarAndCorpActions(t *testing.T) {
	exg := liveExchange(t)
	days := retry(t, "calendar", func() ([]*banexg.TradingDay, *errs.Error) {
		return exg.FetchCalendar("AAPL.US", banexg.DateMS("2026-11-25", banexg.NYLoc), banexg.DateMS("2026-12-01", banexg.NYLoc), nil)
	})
	if len(days) != 4 || !days[1].HalfDay || days[0].HalfDay || len(days[0].Sessions) < 3 || days[1].Date != "2026-11-27" { // 2026-11-26 is Thanksgiving
		t.Fatalf("calendar: %+v", days)
	}
	acts := retry(t, "corp actions", func() ([]*banexg.CorpAction, *errs.Error) {
		return exg.FetchCorpActions("AAPL.US", banexg.DateMS("2020-01-01", banexg.NYLoc), banexg.DateMS("2021-01-01", banexg.NYLoc), nil)
	})
	splits, divs := 0, 0
	for _, a := range acts {
		if a.Type == banexg.CorpSplit && a.Ratio == 4 { // 4-for-1 on 2020-08-31
			splits++
		}
		if a.Type == banexg.CorpDividend && a.Cash > 0 {
			divs++
		}
	}
	if splits != 1 || divs < 3 {
		t.Fatalf("aapl 2020 actions: %+v", acts)
	}
}

func TestLive_Account(t *testing.T) {
	exg := liveExchange(t)
	bal := retry(t, "balance", func() (*banexg.Balances, *errs.Error) { return exg.FetchBalance(nil) })
	if bal.Total["USD"] <= 0 || bal.Free["USD"] <= 0 || bal.Info.Map()["buying_power"] == nil {
		t.Fatalf("balance: %+v", bal)
	}
	retry(t, "positions", func() ([]*banexg.Position, *errs.Error) { return exg.FetchPositions(nil, nil) })
	retry(t, "open orders", func() ([]*banexg.Order, *errs.Error) { return exg.FetchOpenOrders("", 0, 0, nil) })
	_, err := newPaper(t, "bogus", "bogus", false).FetchBalance(nil)
	wantCode(t, "bad key", err, errs.CodeAccKeyError)
}

// flatten cancels every open order and closes every position with market orders.
func flatten(t *testing.T, exg *Alpaca) {
	t.Helper()
	ods, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil {
		t.Errorf("flatten orders: %v", err)
		return
	}
	for _, o := range ods {
		if _, err = exg.CancelOrder(o.ID, o.Symbol, nil); err != nil {
			t.Errorf("flatten cancel %s: %v", o.ID, err)
		}
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil {
		t.Errorf("flatten positions: %v", err)
		return
	}
	for _, p := range pos {
		side := banexg.OdSideSell
		if p.Side == banexg.PosSideShort {
			side = banexg.OdSideBuy
		}
		if _, err = exg.CreateOrder(p.Symbol, banexg.OdTypeMarket, side, p.Contracts, 0, nil); err != nil {
			t.Errorf("flatten close %s: %v", p.Symbol, err)
		}
	}
}

// waitOrder polls an order until its status is one of want.
func waitOrder(t *testing.T, exg *Alpaca, symbol, id string, want ...string) *banexg.Order {
	t.Helper()
	var od *banexg.Order
	for i := 0; i < 20; i++ {
		od = retry(t, "fetch order", func() (*banexg.Order, *errs.Error) { return exg.FetchOrder(symbol, id, nil) })
		for _, s := range want {
			if od.Status == s {
				return od
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("order %s stays %s, want %v", id, od.Status, want)
	return nil
}

func TestLive_Orders(t *testing.T) {
	exg := liveExchange(t)
	flatten(t, exg)
	t.Cleanup(func() { flatten(t, exg) })
	const sym = "SPY.US"
	tk := retry(t, "ticker", func() (*banexg.Ticker, *errs.Error) { return exg.FetchTicker(sym, nil) })
	low, high := roundPrice(tk.Last*0.5), roundPrice(tk.Last*1.5) // never marketable
	started := time.Now().UnixMilli() - 5000
	nonce := time.Now().UnixNano()
	ext := map[string]interface{}{banexg.ParamSession: banexg.OrdSessionExt}
	cases := []struct {
		name, typ, side string
		amount, price   float64
		params          map[string]interface{}
		wantType        string
	}{
		{"limit-day", banexg.OdTypeLimit, "buy", 1, low, nil, banexg.OdTypeLimit},
		{"limit-gtc", banexg.OdTypeLimit, "buy", 1, low, map[string]interface{}{banexg.ParamTimeInForce: "GTC"}, banexg.OdTypeLimit},
		{"limit-opg", banexg.OdTypeLimit, "buy", 1, low, map[string]interface{}{banexg.ParamTimeInForce: "OPG"}, banexg.OdTypeLimit},
		{"limit-cls", banexg.OdTypeLimit, "buy", 1, low, map[string]interface{}{banexg.ParamTimeInForce: "CLS"}, banexg.OdTypeLimit},
		{"limit-fok", banexg.OdTypeLimit, "buy", 1, low, map[string]interface{}{banexg.ParamTimeInForce: "FOK"}, banexg.OdTypeLimit},
		{"limit-ext", banexg.OdTypeLimit, "buy", 1, low, ext, banexg.OdTypeLimit},
		{"limit-frac", banexg.OdTypeLimit, "buy", 0.5, low, nil, banexg.OdTypeLimit},
		{"market-opg", banexg.OdTypeMarket, "buy", 1, 0, map[string]interface{}{banexg.ParamTimeInForce: "OPG"}, banexg.OdTypeMarket},
		{"stop", banexg.OdTypeStopMarket, "buy", 1, 0, map[string]interface{}{banexg.ParamTriggerPrice: high}, banexg.OdTypeStopMarket},
		{"stop-limit", banexg.OdTypeStopLimit, "buy", 1, high + 5, map[string]interface{}{banexg.ParamTriggerPrice: high}, banexg.OdTypeStopLimit},
		{"trail-percent", banexg.OdTypeTrailingStopMarket, "buy", 1, 0, map[string]interface{}{banexg.ParamCallbackRate: 5.0}, banexg.OdTypeTrailingStopMarket},
		{"trail-price", banexg.OdTypeTrailingStopMarket, "buy", 1, 0, map[string]interface{}{banexg.ParamTrailingDistance: 10.0}, banexg.OdTypeTrailingStopMarket},
	}
	var created []string
	for i, c := range cases {
		params := map[string]interface{}{banexg.ParamClientOrderId: fmt.Sprintf("bx%d-%d", nonce, i)}
		for k, v := range c.params {
			params[k] = v
		}
		od := retry(t, c.name, func() (*banexg.Order, *errs.Error) {
			return exg.CreateOrder(sym, c.typ, c.side, c.amount, c.price, params)
		})
		got := waitOrder(t, exg, sym, od.ID, banexg.OdStatusOpen)
		if got.Type != c.wantType || got.Side != c.side || got.Symbol != sym || got.Amount != c.amount || got.ClientOrderID != params[banexg.ParamClientOrderId] {
			t.Errorf("%s: %+v", c.name, got)
		}
		if byCid := retry(t, c.name+" by cid", func() (*banexg.Order, *errs.Error) {
			return exg.FetchOrder(sym, "", map[string]interface{}{banexg.ParamClientOrderId: got.ClientOrderID})
		}); byCid.ID != od.ID {
			t.Errorf("%s: fetch by client id gives %s, want %s", c.name, byCid.ID, od.ID)
		}
		created = append(created, od.ID)
	}
	// dollar amount order (market, day): queued outside trading hours, filled inside
	cost := retry(t, "notional", func() (*banexg.Order, *errs.Error) {
		return exg.CreateOrder(sym, banexg.OdTypeMarket, "buy", 0, 0, map[string]interface{}{banexg.ParamCost: 2.0})
	})
	created = append(created, cost.ID)
	open := retry(t, "open orders", func() ([]*banexg.Order, *errs.Error) { return exg.FetchOpenOrders(sym, 0, 0, nil) })
	if len(open) < len(cases) {
		t.Errorf("open orders %d < created %d", len(open), len(cases))
	}
	all := retry(t, "orders", func() ([]*banexg.Order, *errs.Error) { return exg.FetchOrders(sym, started, 0, nil) })
	if len(all) < len(created) || all[0].Timestamp > all[len(all)-1].Timestamp {
		t.Errorf("orders since: %d, created %d", len(all), len(created))
	}
	two := retry(t, "orders limit", func() ([]*banexg.Order, *errs.Error) { return exg.FetchOrders(sym, started, 2, nil) })
	if len(two) != 2 || two[0].ID != all[0].ID {
		t.Errorf("orders limit: %+v", two)
	}
	// replace: a new id, the old order is gone
	first := created[0]
	edited := retry(t, "edit", func() (*banexg.Order, *errs.Error) { return exg.EditOrder(sym, first, "buy", 2, low+1, nil) })
	if edited.ID == first || edited.Amount != 2 || edited.Price != low+1 {
		t.Errorf("edit: %+v", edited)
	}
	waitOrder(t, exg, sym, first, banexg.OdStatusCanceled)
	waitOrder(t, exg, sym, edited.ID, banexg.OdStatusOpen)
	created[0] = edited.ID
	for _, id := range created {
		retry(t, "cancel", func() (*banexg.Order, *errs.Error) { return exg.CancelOrder(id, sym, nil) })
	}
	for _, id := range created {
		if od := waitOrder(t, exg, sym, id, banexg.OdStatusCanceled, banexg.OdStatusFilled); od.Status == banexg.OdStatusFilled {
			t.Logf("order %s filled before the cancel (market open); flatten closes the position", id)
		}
	}
}

func TestLive_OrderErrors(t *testing.T) {
	exg := liveExchange(t)
	t.Cleanup(func() { flatten(t, exg) })
	const sym, missing = "SPY.US", "11111111-2222-3333-4444-555555555555"
	_, err := exg.CreateOrder(sym, banexg.OdTypeLimit, "buy", 100000, 1000, nil)
	wantCode(t, "insufficient buying power", err, errs.CodeInsufficientFunds)
	_, err = exg.CreateOrder("NOPE123.US", banexg.OdTypeLimit, "buy", 1, 1, nil)
	wantCode(t, "unknown symbol", err, errs.CodeSymbolInvalid)
	_, err = exg.CreateOrder(sym, banexg.OdTypeLimit, "buy", 0, 1, nil)
	wantCode(t, "zero quantity", err, errs.CodeParamInvalid)
	_, err = exg.CancelOrder(missing, sym, nil)
	wantCode(t, "cancel missing", err, errs.CodeOrderNotFound)
	_, err = exg.FetchOrder(sym, missing, nil)
	wantCode(t, "fetch missing", err, errs.CodeOrderNotFound)
	_, err = exg.EditOrder(sym, missing, "buy", 2, 300, nil)
	wantCode(t, "edit missing", err, errs.CodeOrderNotFound)
	cid := fmt.Sprintf("bxdup%d", time.Now().UnixNano())
	dup := map[string]interface{}{banexg.ParamClientOrderId: cid}
	od := retry(t, "first", func() (*banexg.Order, *errs.Error) {
		return exg.CreateOrder(sym, banexg.OdTypeLimit, "buy", 1, 100, dup)
	})
	_, err = exg.CreateOrder(sym, banexg.OdTypeLimit, "buy", 1, 100, dup)
	wantCode(t, "duplicate client id", err, errs.CodeDuplicateRequest)
	_, err = exg.CreateOrder(sym, banexg.OdTypeLimit, "sell", 1, 1000, nil)
	wantCode(t, "short sell while a buy is open", err, errs.CodeOrderRejected)
	_, err = exg.CancelOrder(od.ID, sym, nil)
	if err != nil {
		t.Errorf("cancel: %v", err)
	}
	// server side rejects of requests the adapter would not build itself
	var inactive, whole string
	for _, m := range exg.Markets {
		if !m.Active && inactive == "" {
			inactive = m.ID
		} else if m.Active && m.Limits.Cost.Min == 0 && whole == "" {
			whole = m.ID
		}
	}
	post := func(symbol, qty string) *errs.Error {
		_, err := exg.RequestData("t", MethodPostOrder, map[string]interface{}{
			"symbol": symbol, "side": "buy", "type": "limit", "limit_price": "1.00", "time_in_force": "day", "qty": qty})
		return err
	}
	wantCode(t, "asset not found", post("NOPE123", "1"), errs.CodeSymbolInvalid)
	wantCode(t, "asset not tradable", post(inactive, "1"), errs.CodeMarketUnavailable)
	wantCode(t, "not fractionable", post(whole, "0.5"), errs.CodePrecisionViolation)
	wantCode(t, "qty zero", post("SPY", "0"), errs.CodeParamInvalid)
	// a market order outside the regular session is queued, not rejected; ioc is rejected outside market hours
	ioc := map[string]interface{}{banexg.ParamTimeInForce: "IOC"}
	if o, err := exg.CreateOrder(sym, banexg.OdTypeLimit, "buy", 1, 100, ioc); err != nil {
		wantCode(t, "ioc outside market hours", err, errs.CodeOrderRejected)
	} else {
		t.Logf("market open: ioc order accepted (%s)", o.Status)
	}
}

// TestLive_FillAndTradeUpdates places a marketable extended-hours limit order and checks the fill, the position,
// the closing order and the trade_updates events. The fill part is skipped when the market does not execute (closed).
func TestLive_FillAndTradeUpdates(t *testing.T) {
	exg := liveExchange(t)
	flatten(t, exg)
	t.Cleanup(func() { flatten(t, exg) })
	const sym = "SPY.US"
	events := retry(t, "watch my trades", func() (chan *banexg.MyTrade, *errs.Error) { return exg.WatchMyTrades(nil) })
	time.Sleep(2 * time.Second) // let the authorization and listen messages pass
	next := func(want func(*banexg.MyTrade) bool, wait time.Duration) *banexg.MyTrade {
		for deadline := time.After(wait); ; {
			select {
			case mt := <-events:
				if want(mt) {
					return mt
				}
			case <-deadline:
				return nil
			}
		}
	}
	tk := retry(t, "ticker", func() (*banexg.Ticker, *errs.Error) { return exg.FetchTicker(sym, nil) })
	od := retry(t, "order", func() (*banexg.Order, *errs.Error) {
		return exg.CreateOrder(sym, banexg.OdTypeLimit, "buy", 1, tk.Last*0.5, nil)
	})
	retry(t, "cancel", func() (*banexg.Order, *errs.Error) { return exg.CancelOrder(od.ID, sym, nil) })
	if ev := next(func(m *banexg.MyTrade) bool { return m.Order == od.ID }, 10*time.Second); ev == nil || ev.State != banexg.OdStatusCanceled || ev.Symbol != sym || ev.ClientID != od.ClientOrderID {
		t.Fatalf("canceled event: %+v", ev)
	}
	// marketable limit within extended hours: buy then sell back; the status is final after a few seconds at most
	trade := func(side string, px float64) *banexg.Order {
		o := retry(t, side, func() (*banexg.Order, *errs.Error) {
			return exg.CreateOrder(sym, banexg.OdTypeLimit, side, 1, px, map[string]interface{}{banexg.ParamSession: banexg.OrdSessionExt})
		})
		for i := 0; i < 12 && o.Status == banexg.OdStatusOpen; i++ {
			time.Sleep(500 * time.Millisecond)
			o = retry(t, "fetch "+side, func() (*banexg.Order, *errs.Error) { return exg.FetchOrder(sym, o.ID, nil) })
		}
		return o
	}
	buy := trade("buy", roundPrice(tk.Last*1.02))
	if buy.Status != banexg.OdStatusFilled {
		t.Skipf("the market did not execute the order (status %s): fill checks skipped", buy.Status)
	}
	if buy.Filled != 1 || buy.Average <= 0 {
		t.Errorf("filled order: %+v", buy)
	}
	if ev := next(func(m *banexg.MyTrade) bool { return m.Order == buy.ID && m.State == banexg.OdStatusFilled }, 10*time.Second); ev == nil || ev.Side != "buy" || ev.Amount != 1 || ev.Price != buy.Average {
		t.Errorf("fill event: %+v", ev)
	}
	pos := retry(t, "positions", func() ([]*banexg.Position, *errs.Error) { return exg.FetchPositions([]string{sym}, nil) })
	if len(pos) != 1 || pos[0].Side != banexg.PosSideLong || pos[0].Contracts != 1 || pos[0].EntryPrice != buy.Average || pos[0].Symbol != sym {
		t.Errorf("position: %+v", pos)
	}
	sell := trade("sell", roundPrice(tk.Last*0.98))
	if sell.Status != banexg.OdStatusFilled {
		t.Errorf("closing order: %+v", sell)
	}
	if ev := next(func(m *banexg.MyTrade) bool { return m.Order == sell.ID && m.State == banexg.OdStatusFilled }, 10*time.Second); ev == nil || ev.Side != "sell" {
		t.Errorf("closing fill event: %+v", ev)
	}
}

// addFake registers FAKEPACA, the symbol of Alpaca's test stream (wss://stream.data.alpaca.markets/v2/test).
func addFake(exg *Alpaca) {
	m := *exg.Markets["SPY.US"]
	m.ID, m.Symbol, m.Base, m.BaseID = "FAKEPACA", "FAKEPACA.US", "FAKEPACA", "FAKEPACA"
	exg.Markets[m.Symbol] = &m
	exg.MarketsByIdLock.Lock()
	exg.MarketsById[m.ID] = []*banexg.Market{&m}
	exg.MarketsByIdLock.Unlock()
}

// TestLive_DataStream uses the test stream (FAKEPACA quotes and trades every 5 s, a bar per minute): authentication,
// subscribe, unsubscribe and the recovery after a dropped connection. The server allows one connection per credential.
func TestLive_DataStream(t *testing.T) {
	exg := liveExchange(t)
	addFake(exg)
	const sym = "FAKEPACA.US"
	p := map[string]interface{}{banexg.ParamFeed: "test"}
	trades := retry(t, "watch trades", func() (chan *banexg.Trade, *errs.Error) { return exg.WatchTrades([]string{sym}, p) })
	books := retry(t, "watch books", func() (chan *banexg.OrderBook, *errs.Error) { return exg.WatchOrderBooks([]string{sym}, 1, p) })
	bars := retry(t, "watch bars", func() (chan *banexg.PairTFKline, *errs.Error) {
		return exg.WatchOHLCVs([][2]string{{sym, "1m"}}, p)
	})
	if tr := banexgtest.Recv(t, trades, 20*time.Second); tr.Symbol != sym || tr.Price <= 0 || tr.Amount <= 0 || tr.Timestamp == 0 {
		t.Fatalf("trade: %+v", tr)
	}
	if bk := banexgtest.Recv(t, books, 20*time.Second); bk.Symbol != sym || bk.TimeStamp == 0 {
		t.Fatalf("book: %+v", bk)
	} else if bid, bs := bk.Bids.Level(0); bid <= 0 || bs <= 0 {
		t.Fatalf("book level: %v %v", bid, bs)
	}
	if b := banexgtest.Recv(t, bars, 90*time.Second); b.Symbol != sym || b.TimeFrame != "1m" || b.High < b.Low || b.Time%60000 != 0 {
		t.Fatalf("bar: %+v", b)
	}
	// a dropped connection reconnects, authenticates again and restores the subscriptions
	client, err := exg.GetClient(exg.GetHost(HostWsData)+"/test", banexg.MarketSpot, exg.GetAccName(map[string]interface{}{}))
	if err != nil {
		t.Fatal(err)
	}
	conns, lock := client.LockConns()
	for _, c := range conns {
		if ws, ok := c.WsConn.(*banexg.WebSocket); ok {
			go func() { _ = ws.ReConnect() }()
		}
	}
	lock.Unlock()
	drain(trades)
	if tr := banexgtest.Recv(t, trades, 30*time.Second); tr.Symbol != sym {
		t.Fatalf("trade after reconnect: %+v", tr)
	}
	// unsubscribing the trades channel closes it while quotes continue
	if err := exg.UnWatchTrades([]string{sym}, p); err != nil {
		t.Fatal(err)
	}
	for open := true; open; {
		select {
		case _, open = <-trades:
		case <-time.After(5 * time.Second):
			t.Fatal("trades channel not closed after unsubscribe")
		}
	}
	drain(books)
	banexgtest.Recv(t, books, 20*time.Second)
}

// recv waits for one value of a stream channel.
func drain[T any](ch chan T) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}
