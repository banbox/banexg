package dydx

import (
	"encoding/hex"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"google.golang.org/protobuf/encoding/protowire"
)

func TestMarkets(t *testing.T) {
	exg := newTestExg(t, newFakeNode(t), nil)
	if len(exg.Markets) != 3 { // BTC ETH DOGE; MATIC is FINAL_SETTLEMENT
		t.Fatalf("markets: %d", len(exg.Markets))
	}
	m, err := exg.GetMarket("BTC/USDC:USDC")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "BTC-USD" || !m.Linear || !m.Swap || !m.Active || m.Base != "BTC" || m.Quote != usdc || m.Settle != usdc ||
		m.Precision.Price != 1 || m.Precision.Amount != 0.0001 || m.Limits.Amount.Min != 0.0001 || m.Limits.Leverage.Max != 50 {
		t.Fatalf("bad market %+v", m)
	}
	if infoNum(m, "atomicResolution") != -10 || infoNum(m, "quantumConversionExponent") != -9 || infoNum(m, "stepBaseQuantums") != 1000000 ||
		infoNum(m, "subticksPerTick") != 100000 || infoNum(m, "clobPairId") != 0 {
		t.Fatalf("clob parameters lost: %v", m.Info)
	}
	if eth, _ := exg.GetMarket("ETH/USDC:USDC"); infoNum(eth, "clobPairId") != 1 || infoNum(eth, "atomicResolution") != -9 {
		t.Fatalf("eth info %v", eth.Info)
	}
	if got := exg.MarketsById["BTC-USD"]; len(got) != 1 {
		t.Fatalf("by id %v", got)
	}
}

func TestTickersFundingBook(t *testing.T) {
	f := newFakeNode(t)
	exg := newTestExg(t, f, nil)
	tk, err := exg.FetchTicker("BTC/USDC:USDC", nil)
	if err != nil {
		t.Fatal(err)
	}
	// oracle 47427.85771, change -659.28002 -> open 48087.13773; book 47614/47xxx; last trade price of trades.json
	if tk.Bid <= 0 || tk.Ask <= tk.Bid || tk.Last != 47512 || math.Abs(tk.Open-(47427.85771+659.28002)) > 1e-6 ||
		math.Abs(tk.Percentage-(-659.28002/(47427.85771+659.28002)*100)) > 1e-9 || tk.MarkPrice != 47427.85771 || tk.QuoteVolume != 1579001.9804 {
		t.Fatalf("ticker %+v", tk)
	}
	all, err := exg.FetchTickers(nil, nil)
	if err != nil || len(all) != 3 || all[0].Symbol != "BTC/USDC:USDC" || all[0].Last != 47427.85771 {
		t.Fatalf("tickers %v %+v", err, all)
	}
	one, err := exg.FetchTickers([]string{"ETH/USDC:USDC"}, nil)
	if err != nil || len(one) != 1 || one[0].Symbol != "ETH/USDC:USDC" {
		t.Fatalf("tickers %v %+v", err, one)
	}
	fr, err := exg.FetchFundingRate("BTC/USDC:USDC", nil)
	if err != nil || fr.FundingRate != 0.00000003125 || fr.Interval != "1h" || fr.FundingTimestamp%3600000 != 0 || fr.FundingTimestamp <= fr.Timestamp {
		t.Fatalf("funding %v %+v", err, fr)
	}
	hist, err := exg.FetchFundingRateHistory("BTC/USDC:USDC", 0, 3, nil)
	if err != nil || len(hist) != 3 || hist[0].Timestamp >= hist[2].Timestamp || hist[2].Timestamp != parseTime("2026-12-08T06:00:00.032Z") {
		t.Fatalf("history %v %+v", err, hist)
	}
	ob, err := exg.FetchOrderBook("BTC/USDC:USDC", 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	bp, bs := ob.Bids.Level(0)
	ap, _ := ob.Asks.Level(0)
	if bp != 47444 || bs != 0.1823 || ap <= bp || len(ob.Bids.Price) != 3 || ob.Bids.Price[0] <= ob.Bids.Price[1] {
		t.Fatalf("book %+v %+v", ob.Bids, ob.Asks)
	}
}

// candleHandler serves candles of a 1 minute grid like the Indexer: the newest `limit` candles in [fromISO, toISO], newest first.
func candleHandler(path string, q url.Values) (string, bool) {
	if !strings.HasPrefix(path, "candles/") {
		return "", false
	}
	const step = int64(60000)
	hi := time.Now().UnixMilli() / step * step
	if v := q.Get("toISO"); v != "" {
		hi = min(hi, parseTime(v)/step*step)
	}
	lo := int64(0)
	if v := q.Get("fromISO"); v != "" {
		lo = (parseTime(v) + step - 1) / step * step
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	var rows []string
	for ts := hi; ts >= lo && len(rows) < limit; ts -= step {
		rows = append(rows, fmt.Sprintf(`{"startedAt":%q,"ticker":"BTC-USD","resolution":"1MIN","low":"1","high":"3","open":"2","close":"2.5","baseTokenVolume":"4","usdVolume":"8","trades":5}`,
			isoOf(ts)))
	}
	return `{"candles":[` + strings.Join(rows, ",") + `]}`, true
}

func TestOHLCVWindowsAndPaging(t *testing.T) {
	f := newFakeNode(t)
	f.handler = candleHandler
	exg := newTestExg(t, f, nil)
	const sym = "BTC/USDC:USDC"
	since := time.Now().Add(-100 * time.Hour).Truncate(time.Minute).UnixMilli()
	// more candles than one request returns: since + limit select the oldest `limit` candles of the range
	ks, err := exg.FetchOHLCV(sym, "1m", since, 2500, nil)
	if err != nil || len(ks) != 2500 || ks[0].Time != since || ks[2499].Time != since+2499*60000 {
		t.Fatalf("since window: %v n=%d", err, len(ks))
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].Time-ks[i-1].Time != 60000 {
			t.Fatalf("gap at %d", i)
		}
	}
	if k := ks[0]; k.Open != 2 || k.High != 3 || k.Low != 1 || k.Close != 2.5 || k.Volume != 4 || k.Quote != 8 || k.TradeNum != 5 {
		t.Fatalf("kline %+v", k)
	}
	if got := f.count("candles/perpetualMarkets/BTC-USD"); got != 3 {
		t.Fatalf("expected 3 requests (1000+1000+500), got %d", got)
	}
	if q := f.lastQuery("candles/perpetualMarkets/BTC-USD"); q.Get("resolution") != "1MIN" || q.Get("fromISO") != isoOf(since) || q.Get("limit") != "500" {
		t.Fatalf("last query %v", q)
	}
	// without since: the latest candles, ascending, even though the server answers newest first
	last, err := exg.FetchOHLCV(sym, "1m", 0, 1200, nil)
	if err != nil || len(last) != 1200 || last[1199].Time <= last[0].Time || last[1199].Time-last[0].Time != 1199*60000 {
		t.Fatalf("latest: %v %d", err, len(last))
	}
	until := since + 10*60000
	win, err := exg.FetchOHLCV(sym, "1m", since, 100, map[string]interface{}{banexg.ParamUntil: until})
	if err != nil || len(win) != 10 || win[9].Time != until-60000 {
		t.Fatalf("until is exclusive: %v %d", err, len(win))
	}
	if _, err = exg.FetchOHLCV(sym, "2m", 0, 10, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("unsupported timeframe: %v", err)
	}
}

func TestFundingHistoryPaging(t *testing.T) {
	f := newFakeNode(t)
	// hourly rows, newest first, honoring effectiveBeforeOrAt and limit
	base := time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC).UnixMilli()
	f.handler = func(path string, q url.Values) (string, bool) {
		if path != "historicalFunding/BTC-USD" {
			return "", false
		}
		hi := base
		if v := q.Get("effectiveBeforeOrAt"); v != "" {
			hi = min(hi, parseTime(v))
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		var rows []string
		for ts := hi / 3600000 * 3600000; len(rows) < limit && ts > base-400*3600000; ts -= 3600000 {
			rows = append(rows, fmt.Sprintf(`{"ticker":"BTC-USD","rate":"0.0000%d","price":"1","effectiveAtHeight":"1","effectiveAt":%q}`, len(rows)%10, isoOf(ts)))
		}
		return `{"historicalFunding":[` + strings.Join(rows, ",") + `]}`, true
	}
	exg := newTestExg(t, f, nil)
	since := base - 249*3600000
	rows, err := exg.FetchFundingRateHistory("BTC/USDC:USDC", since, 1000, nil)
	if err != nil || len(rows) != 250 || rows[0].Timestamp != since || rows[249].Timestamp != base {
		t.Fatalf("paging: %v n=%d", err, len(rows))
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].Timestamp-rows[i-1].Timestamp != 3600000 {
			t.Fatalf("gap at %d", i)
		}
	}
	if f.count("historicalFunding/BTC-USD") < 3 {
		t.Fatalf("expected paged requests, got %d", f.count("historicalFunding/BTC-USD"))
	}
	latest, err := exg.FetchFundingRateHistory("BTC/USDC:USDC", 0, 150, nil)
	if err != nil || len(latest) != 150 || latest[149].Timestamp != base {
		t.Fatalf("latest: %v %d", err, len(latest))
	}
}

func TestBalancePositions(t *testing.T) {
	f := newFakeNode(t)
	exg := newTestExg(t, f, nil)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := bal.Assets[usdc]
	if a.Total != 1234.5 || a.Free != 1000.25 || math.Abs(a.Used-234.25) > 1e-9 || a.UPol != -3.2 || bal.Total[usdc] != 1234.5 {
		t.Fatalf("balance %+v", a)
	}
	if q := f.lastQuery("addresses/" + loadVectors(t).Address + "/subaccountNumber/0"); q == nil {
		t.Fatal("subaccount of the key address not requested")
	}
	if _, err = exg.FetchBalance(map[string]interface{}{ParamSubaccount: 128}); err != nil {
		t.Fatal(err)
	}
	if f.count("addresses/"+loadVectors(t).Address+"/subaccountNumber/128") != 1 {
		t.Fatal("ParamSubaccount not used")
	}
	ps, err := exg.FetchPositions(nil, nil)
	if err != nil || len(ps) != 2 {
		t.Fatalf("positions %v %d", err, len(ps))
	}
	// the size of a short is already negative on the wire (ccxt negates it again)
	btc, eth := ps[0], ps[1]
	if btc.Symbol != "BTC/USDC:USDC" || btc.Side != banexg.PosSideShort || btc.Contracts != 0.407 || btc.EntryPrice < 118692 ||
		btc.UnrealizedPnl != -57.26681734000000000000037 || btc.MarkPrice != 47427.85771 || math.Abs(btc.Notional-0.407*47427.85771) > 1e-6 {
		t.Fatalf("short %+v", btc)
	}
	if math.Abs(btc.InitialMargin-btc.Notional*0.02) > 1e-9 || math.Abs(btc.MaintMargin-btc.Notional*0.012) > 1e-9 || btc.MarginMode != banexg.MarginCross {
		t.Fatalf("margin %+v", btc)
	}
	if eth.Side != banexg.PosSideLong || eth.Contracts != 2.5 || eth.EntryPrice != 2500 {
		t.Fatalf("long %+v", eth)
	}
	if q := f.lastQuery("perpetualPositions"); q.Get("status") != "OPEN" || q.Get("subaccountNumber") != "0" {
		t.Fatalf("query %v", q)
	}
	only, err := exg.FetchPositions([]string{"ETH/USDC:USDC"}, nil)
	if err != nil || len(only) != 1 || only[0].Symbol != "ETH/USDC:USDC" {
		t.Fatalf("filter %v %v", err, only)
	}
	// isolated markets use isolated margin
	m, _ := exg.GetMarket("DOGE/USDC:USDC")
	m.Info = banexg.InfoOf(map[string]interface{}{"marketType": "ISOLATED"})
	if p := exg.parsePosition(&position{Market: "DOGE-USD", Side: "LONG", Size: 10, EntryPrice: 0.1}, nil, 0.1); !p.Isolated || p.MarginMode != banexg.MarginIsolated {
		t.Fatalf("isolated %+v", p)
	}
}

func TestOrdersAndFills(t *testing.T) {
	f := newFakeNode(t)
	exg := newTestExg(t, f, nil)
	ods, err := exg.FetchOrders("", 0, 0, nil)
	if err != nil || len(ods) != 3 {
		t.Fatalf("orders %v %d", err, len(ods))
	}
	if q := f.lastQuery("orders"); q.Get("limit") != "100" || q.Get("status") != "" || q.Get("subaccountNumber") != "0" {
		t.Fatalf("query %v", q)
	}
	for i := 1; i < len(ods); i++ {
		if ods[i].Timestamp < ods[i-1].Timestamp {
			t.Fatal("orders must be ascending")
		}
	}
	// fixture rows: MOVE canceled (unknown market), DOGE filled, ETH canceled with a partial fill that is post only
	byID := map[string]*banexg.Order{}
	for _, o := range ods {
		byID[o.ID] = o
	}
	doge := byID["c43195c0-a9bb-58e4-9c06-22065872bbd4"]
	if doge.Status != banexg.OdStatusFilled || doge.Side != banexg.OdSideSell || doge.Amount != 100 || doge.Filled != 100 || doge.Remaining != 0 ||
		doge.Price != 0.3921 || doge.ClientOrderID != "2905862131" || doge.Type != banexg.OdTypeLimit || doge.TimeInForce != banexg.TimeInForceGTC ||
		doge.Symbol != "DOGE/USDC:USDC" || doge.Timestamp != parseTime("2025-01-05T00:49:10.695Z") {
		t.Fatalf("doge %+v", doge)
	}
	eth := byID["7eaebeef-77bf-5f7f-9699-a123939719ba"]
	if eth.Status != banexg.OdStatusCanceled || eth.Filled != 0.002 || eth.Remaining != 0.008 || !eth.PostOnly || eth.TimeInForce != banexg.TimeInForcePO || eth.Type != banexg.OdTypeLimit {
		t.Fatalf("eth %+v", eth)
	}
	if byID["8429d098-17ee-5aa8-8cb8-f0b0a8a5778f"].Symbol != "MOVE-USD" { // not in the catalog: raw ticker
		t.Fatal("unknown market must keep the raw ticker")
	}
	if _, err = exg.FetchOpenOrders("BTC/USDC:USDC", 0, 5, nil); err != nil {
		t.Fatal(err)
	}
	if q := f.lastQuery("orders"); q.Get("status") != "OPEN,UNTRIGGERED,BEST_EFFORT_OPENED" || q.Get("ticker") != "BTC-USD" || q.Get("limit") != "5" {
		t.Fatalf("open orders query %v", q)
	}
	if since, _ := exg.FetchOrders("", parseTime("2025-01-01T00:00:00Z"), 0, nil); len(since) != 2 {
		t.Fatalf("since filter %d", len(since))
	}
	one, err := exg.FetchOrder("DOGE/USDC:USDC", "c43195c0-a9bb-58e4-9c06-22065872bbd4", nil)
	if err != nil || one.Status != banexg.OdStatusFilled {
		t.Fatalf("order %v %+v", err, one)
	}
	if _, err = exg.FetchOrder("", "11111111-1111-1111-1111-111111111111", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("missing order: %v", err)
	}
	cases := map[string]string{"OPEN": banexg.OdStatusOpen, "UNTRIGGERED": banexg.OdStatusOpen, "BEST_EFFORT_OPENED": banexg.OdStatusOpen,
		"FILLED": banexg.OdStatusFilled, "CANCELED": banexg.OdStatusCanceled, "BEST_EFFORT_CANCELED": banexg.OdStatusCanceling}
	for st, want := range cases {
		if got := orderStatus(&order{Status: st}); got != want {
			t.Errorf("status %s: %s want %s", st, got, want)
		}
	}
	if orderStatus(&order{Status: "OPEN", TotalFilled: 1}) != banexg.OdStatusPartFilled {
		t.Error("partially filled open order")
	}
	fills, err := exg.FetchMyTrades("", 0, 0, nil)
	if err != nil || len(fills) != 2 {
		t.Fatalf("fills %v %d", err, len(fills))
	}
	if fills[0].Timestamp >= fills[1].Timestamp || fills[1].Symbol != "DOGE/USDC:USDC" || fills[1].Maker || fills[1].Side != banexg.OdSideBuy || fills[1].Amount != 100 ||
		fills[1].Price != 0.39069 || math.Abs(fills[1].Cost-39.069) > 1e-9 || fills[1].Fee.Cost != 0.009768 || fills[1].Fee.Currency != usdc ||
		fills[1].Order != "b3382252-d3cc-52a0-8f9c-14b2be738723" {
		t.Fatalf("fills %+v %+v", fills[0], fills[1])
	}
	if fills[1].PosSide != banexg.PosSideBoth {
		t.Fatalf("one-way fill must report posSide both: %+v", fills[1])
	}
	if q := f.lastQuery("fills"); q.Get("market") != "" || q.Get("marketType") != "" {
		t.Fatalf("marketType needs a market: %v", q)
	}
	if _, err = exg.FetchMyTrades("BTC/USDC:USDC", 0, 5, nil); err != nil {
		t.Fatal(err)
	}
	if q := f.lastQuery("fills"); q.Get("market") != "BTC-USD" || q.Get("marketType") != "PERPETUAL" {
		t.Fatalf("fills query %v", q)
	}
}

func TestOrderUUIDMatchesIndexer(t *testing.T) {
	// real data of the Indexer: order c43195c0... of dydx17udq... subaccount 0, clientId 2905862131, clob pair 10 (DOGE), flags 64
	const owner = "dydx17udqjp3nveac2qwytd4u3q4j7kv9hnm8y0n7yh"
	if got := uuid5(owner + "-0"); got != "762ca1ad-9ad4-5d20-99b7-5a9c119964d1" {
		t.Fatalf("subaccount uuid %s", got)
	}
	id := &orderID{Owner: owner, Subaccount: 0, ClientID: 2905862131, ClobPairID: 10, Flags: flagLongTerm}
	if got := orderUUID(id); got != "c43195c0-a9bb-58e4-9c06-22065872bbd4" {
		t.Fatalf("order uuid %s", got)
	}
	id = &orderID{Owner: owner, ClientID: 3213853575, ClobPairID: 1, Flags: flagLongTerm}
	if got := orderUUID(id); got != "7eaebeef-77bf-5f7f-9699-a123939719ba" {
		t.Fatalf("order uuid %s", got)
	}
}

func TestQuantumsAndSubticks(t *testing.T) {
	exg := newTestExg(t, newFakeNode(t), nil)
	btc, _ := exg.GetMarket("BTC/USDC:USDC")
	eth, _ := exg.GetMarket("ETH/USDC:USDC")
	doge, _ := exg.GetMarket("DOGE/USDC:USDC")
	cases := []struct {
		m    *banexg.Market
		size float64
		want uint64
	}{{btc, 0.01, 100000000}, {btc, 1, 10000000000}, {btc, 0.0001, 1000000}, {btc, 0.00019, 1000000}, {eth, 0.25, 250000000}, {doge, 100, 1000000}}
	for _, c := range cases {
		if got, err := quantumsOf(c.m, c.size); err != nil || got != c.want {
			t.Errorf("%s size %v: %d %v want %d", c.m.ID, c.size, got, err, c.want)
		}
	}
	// 0.41 BTC: the float arithmetic of the official python client gives 4099000000, the exact one 4100000000
	if got, _ := quantumsOf(btc, 0.41); got != 4100000000 {
		t.Errorf("0.41 BTC: %d", got)
	}
	if raw := 0.41 * 1e10; math.Floor(raw/1e6)*1e6 == 4100000000 {
		t.Log("float arithmetic is exact on this platform for 0.41")
	}
	if _, err := quantumsOf(btc, 0.00009); err == nil {
		t.Error("below the minimum step must fail")
	}
	prices := []struct {
		m     *banexg.Market
		price float64
		want  uint64
	}{{btc, 47000, 4700000000}, {btc, 47000.9, 4700000000}, {eth, 2561.8, 2561800000}, {doge, 0.39069, 39069000000}}
	for _, c := range prices {
		if got, err := subticksOf(c.m, c.price); err != nil || got != c.want {
			t.Errorf("%s price %v: %d %v want %d", c.m.ID, c.price, got, err, c.want)
		}
	}
	if _, err := subticksOf(btc, 0.5); err == nil {
		t.Error("below one tick must fail")
	}
}

func TestOrderSpecRules(t *testing.T) {
	exg := newTestExg(t, newFakeNode(t), nil)
	v := loadVectors(t)
	id := &ident{name: "default", address: v.Address}
	btc, _ := exg.GetMarket("BTC/USDC:USDC")
	oracle := func() (float64, *errs.Error) { return 50000, nil }
	spec := func(odType, side string, amount, price float64, args map[string]interface{}) (*orderSpec, *errs.Error) {
		return exg.newOrderSpec(id, 0, btc, odType, side, amount, price, args, 1000, 1700000000, oracle)
	}
	// default limit: long-term, GTBT now + 30 days, good til time not block
	s, err := spec("limit", "buy", 0.01, 47000, nil)
	if err != nil || s.msg.ID.Flags != flagLongTerm || s.msg.GoodTilTime != 1700000000+defGoodTilSecs || s.msg.GoodTilBlock != 0 || s.msg.TimeInForce != tifUnspecified ||
		s.msg.Side != sideBuy || s.msg.ClientMetadata != 0 || s.msg.ReduceOnly {
		t.Fatalf("limit %+v %v", s, err)
	}
	if s.uuid != orderUUID(&s.msg.ID) || s.sent.flags != flagLongTerm || s.msg.ID.ClientID == 0 {
		t.Fatalf("ids %+v", s)
	}
	// IOC limit is short-term (GTB = height + 15)
	if s, err = spec("limit", "sell", 0.01, 47000, map[string]interface{}{banexg.ParamTimeInForce: "IOC"}); err != nil || s.msg.ID.Flags != flagShortTerm ||
		s.msg.GoodTilBlock != 1015 || s.msg.TimeInForce != tifIOC || s.msg.Side != sideSell {
		t.Fatalf("ioc %+v %v", s, err)
	}
	if s, err = spec("limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamTimeInForce: "FOK"}); err != nil || s.msg.TimeInForce != tifFOK || s.msg.ID.Flags != flagShortTerm {
		t.Fatalf("fok %+v %v", s, err)
	}
	// post only (all spellings), reduce only, explicit short term, own client id and block
	for _, args := range []map[string]interface{}{{banexg.ParamPostOnly: true}, {banexg.ParamTimeInForce: "PO"}, {banexg.ParamTimeInForce: "GTX"}} {
		if s, err = spec("limit", "buy", 0.01, 47000, args); err != nil || s.msg.TimeInForce != tifPostOnly || s.tif != banexg.TimeInForcePO {
			t.Fatalf("post only %v %+v %v", args, s, err)
		}
	}
	if s, err = spec("limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamPostOnly: true}); err != nil || s.msg.TimeInForce != tifPostOnly {
		t.Fatalf("limit_maker %+v %v", s, err)
	}
	s, err = spec("limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamReduceOnly: true, ParamShortTerm: true, banexg.ParamClientOrderId: "77", ParamGoodTilBlock: 1234})
	if err != nil || !s.msg.ReduceOnly || s.msg.ID.Flags != flagShortTerm || s.msg.ID.ClientID != 77 || s.msg.GoodTilBlock != 1234 || s.sent.clientID != 77 {
		t.Fatalf("flags %+v %v", s, err)
	}
	// market: IOC, short-term, metadata 1, protection price oracle +- slippage, rounded to the tick
	if s, err = spec("market", "buy", 0.01, 0, nil); err != nil || s.msg.TimeInForce != tifIOC || s.msg.ClientMetadata != 1 || s.msg.ID.Flags != flagShortTerm ||
		s.msg.Subticks != 5250000000 {
		t.Fatalf("market buy %+v %v", s, err)
	}
	if s, err = spec("market", "sell", 0.01, 0, map[string]interface{}{banexg.ParamSlippage: 0.1}); err != nil || s.msg.Subticks != 4500000000 || s.msg.Side != sideSell {
		t.Fatalf("market sell %+v %v", s, err)
	}
	if s, err = spec("market", "buy", 0.01, 51700, nil); err != nil || s.msg.Subticks != 5170000000 {
		t.Fatalf("market with explicit price %+v %v", s, err)
	}
	bad := []struct {
		name string
		odT  string
		side string
		amt  float64
		px   float64
		args map[string]interface{}
		code int
	}{
		{"conditional", "limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamTriggerPrice: 1.0}, errs.CodeNotSupport},
		{"stop loss", "limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamStopLossPrice: 1.0}, errs.CodeNotSupport},
		{"order type", "stop_limit", "buy", 0.01, 47000, nil, errs.CodeNotSupport},
		{"side", "limit", "hold", 0.01, 47000, nil, errs.CodeParamInvalid},
		{"no price", "limit", "buy", 0.01, 0, nil, errs.CodeParamInvalid},
		{"tiny amount", "limit", "buy", 0.00001, 47000, nil, errs.CodePrecisionViolation},
		{"tif", "limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamTimeInForce: "GTD"}, errs.CodeNotSupport},
		{"post only ioc", "limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamPostOnly: true, banexg.ParamTimeInForce: "IOC"}, errs.CodeParamInvalid},
		{"post only market", "market", "buy", 0.01, 0, map[string]interface{}{banexg.ParamPostOnly: true}, errs.CodeParamInvalid},
		{"client id", "limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamClientOrderId: "abc"}, errs.CodeParamInvalid},
		{"client id range", "limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamClientOrderId: "4294967296"}, errs.CodeParamInvalid},
		{"lifetime", "limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamGoodTillDate: int64(1700000000+maxGoodTilSecs+1) * 1000}, errs.CodeParamInvalid},
	}
	for _, c := range bad {
		if _, err := spec(c.odT, c.side, c.amt, c.px, c.args); err == nil || err.Code != c.code {
			t.Errorf("%s: want code %d, got %v", c.name, c.code, err)
		}
	}
}

// txSequence reads the sequence of the single signer of an encoded TxRaw.
func txSequence(t *testing.T, tx string) uint64 {
	t.Helper()
	field := func(b []byte, num protowire.Number) []byte {
		for len(b) > 0 {
			n, typ, l := protowire.ConsumeTag(b)
			b = b[l:]
			var v []byte
			switch typ {
			case protowire.BytesType:
				v, l = protowire.ConsumeBytes(b)
			case protowire.VarintType:
				var x uint64
				x, l = protowire.ConsumeVarint(b)
				v = protowire.AppendVarint(nil, x)
			default:
				t.Fatalf("unexpected wire type %d", typ)
			}
			b = b[l:]
			if n == num {
				return v
			}
		}
		return nil
	}
	signer := field(field([]byte(tx), 2), 1)
	seq, _ := protowire.ConsumeVarint(field(signer, 3))
	return seq
}

// The whole CreateOrder path must produce the transaction bytes of the official client.
func TestCreateOrderMatchesOfficialBytes(t *testing.T) {
	v := loadVectors(t)
	f := newFakeNode(t)
	exg := newTestExg(t, f, nil)
	want := func(name string) string { return v.Cases[name].TxRaw }
	// A: short-term limit buy 0.01 BTC @ 47000 (IOC would be short-term too; the vector uses shortTerm + unspecified TIF)
	f.height = "117060285"
	od, err := exg.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 47000, map[string]interface{}{
		banexg.ParamClientOrderId: "123456789", ParamShortTerm: true})
	if err != nil {
		t.Fatal(err)
	}
	txs := f.txs()
	if len(txs) != 1 || hex.EncodeToString([]byte(txs[0])) != want("short_limit_buy") {
		t.Fatalf("short limit buy bytes:\n got %x\nwant %s", txs, want("short_limit_buy"))
	}
	wantID := orderUUID(&orderID{Owner: v.Address, ClientID: 123456789})
	if od.ID != wantID || od.ClientOrderID != "123456789" || od.Status != banexg.OdStatusOpen || od.Info.Map()["txhash"] != "ABC123" || od.Amount != 0.01 || od.Price != 47000 {
		t.Fatalf("order %+v", od)
	}
	// C: market buy 1 BTC with price protection 51700, client id 2^32-1, block height + 15
	f.height = "117060300"
	if _, err = exg.CreateOrder("BTC/USDC:USDC", "market", "buy", 1, 51700, map[string]interface{}{banexg.ParamClientOrderId: "4294967295"}); err != nil {
		t.Fatal(err)
	}
	if txs = f.txs(); len(txs) != 2 || hex.EncodeToString([]byte(txs[1])) != want("short_market_buy") {
		t.Fatalf("market buy bytes:\n got %x\nwant %s", txs[len(txs)-1], want("short_market_buy"))
	}
	// short-term transactions do not need (or consume) a sequence: the account is read once
	if n := f.count("cosmos/auth/v1beta1/account_info/" + v.Address); n != 1 {
		t.Fatalf("account_info requests: %d", n)
	}
	// D: cancel of the short-term order of A by client id
	f.height = "117060295"
	if _, err = exg.CancelOrder("", "BTC/USDC:USDC", map[string]interface{}{banexg.ParamClientOrderId: "123456789", ParamOrderFlags: 0}); err != nil {
		t.Fatal(err)
	}
	if txs = f.txs(); len(txs) != 3 || hex.EncodeToString([]byte(txs[2])) != want("cancel_short") {
		t.Fatalf("cancel bytes:\n got %x\nwant %s", txs[len(txs)-1], want("cancel_short"))
	}
	// cancel of an order placed by this process needs only its id: A is known, so the cancel is short-term, id unchanged
	f.height = "117060295"
	if c, err := exg.CancelOrder(od.ID, "BTC/USDC:USDC", nil); err != nil || c.ID != od.ID || c.Status != banexg.OdStatusCanceling || c.Symbol != "BTC/USDC:USDC" {
		t.Fatalf("cancel by id: %v %+v", err, c)
	}
	if txs = f.txs(); hex.EncodeToString([]byte(txs[3])) != want("cancel_short") {
		t.Fatal("cancel by id bytes differ")
	}
}

func TestSequenceHandling(t *testing.T) {
	f := newFakeNode(t)
	exg := newTestExg(t, f, nil)
	place := func(cid string) (*banexg.Order, *errs.Error) {
		return exg.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 47000, map[string]interface{}{banexg.ParamClientOrderId: cid})
	}
	// long-term orders consume sequences: the second uses 18 although the node still reports 17 (mempool)
	for i, want := range []uint64{17, 18, 19} {
		if _, err := place(strconv.Itoa(i + 1)); err != nil {
			t.Fatal(err)
		}
		if txs := f.txs(); txSequence(t, txs[len(txs)-1]) != want {
			t.Fatalf("tx %d sequence %d want %d", i, txSequence(t, txs[len(txs)-1]), want)
		}
	}
	// a short-term order does not move the sequence
	if _, err := exg.CreateOrder("BTC/USDC:USDC", "market", "buy", 0.01, 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := place("4"); err != nil {
		t.Fatal(err)
	}
	if txs := f.txs(); txSequence(t, txs[len(txs)-1]) != 20 {
		t.Fatalf("sequence after short-term: %d", txSequence(t, txs[len(txs)-1]))
	}
	// the node expects another sequence: retried once with it
	f2 := newFakeNode(t)
	f2.txReply = func(n int) string {
		if n == 1 {
			return `{"tx_response":{"txhash":"","code":32,"codespace":"sdk","raw_log":"account sequence mismatch, expected 25, got 17: incorrect account sequence"}}`
		}
		return `{"tx_response":{"txhash":"OK","code":0,"raw_log":"[]"}}`
	}
	exg2 := newTestExg(t, f2, nil)
	od, err := exg2.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 47000, nil)
	if err != nil || od.Info.Map()["txhash"] != "OK" {
		t.Fatalf("retry: %v %+v", err, od)
	}
	txs := f2.txs()
	if len(txs) != 2 || txSequence(t, txs[0]) != 17 || txSequence(t, txs[1]) != 25 {
		t.Fatalf("retry sequences: %d txs", len(txs))
	}
	// a rejected transaction is an error and forces a fresh account read next time
	f3 := newFakeNode(t)
	f3.txReply = func(n int) string {
		return `{"tx_response":{"txhash":"","code":1111,"codespace":"clob","raw_log":"Subticks must be a multiple of the ClobPair's SubticksPerTick"}}`
	}
	exg3 := newTestExg(t, f3, nil)
	if _, err = exg3.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 47000, nil); err == nil || err.Code != errs.CodePrecisionViolation {
		t.Fatalf("rejected tx: %v", err)
	}
	if _, err = exg3.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 47000, nil); err == nil || f3.count("cosmos/auth/v1beta1/account_info/"+loadVectors(t).Address) != 2 {
		t.Fatalf("account must be reloaded after a rejection: %d", f3.count("cosmos/auth/v1beta1/account_info/"+loadVectors(t).Address))
	}
}

func TestCancelLooksUpIndexer(t *testing.T) {
	v := loadVectors(t)
	f := newFakeNode(t)
	exg := newTestExg(t, f, nil)
	// an order of another session: flags, client id and clob pair come from the Indexer order
	f.bodies["orders/aaaaaaaa-0000-0000-0000-000000000000"] = `{"id":"aaaaaaaa-0000-0000-0000-000000000000","clientId":"2905862131","clobPairId":"10","orderFlags":"64","goodTilBlockTime":"2030-01-01T00:00:00.000Z","subaccountNumber":0,"ticker":"DOGE-USD","side":"BUY","size":"1","price":"1","status":"OPEN"}`
	c, err := exg.CancelOrder("aaaaaaaa-0000-0000-0000-000000000000", "DOGE/USDC:USDC", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := orderUUID(&orderID{Owner: v.Address, ClientID: 2905862131, ClobPairID: 10, Flags: flagLongTerm})
	if c.ID != want || c.Symbol != "DOGE/USDC:USDC" {
		t.Fatalf("cancel %+v want id %s", c, want)
	}
	txs := f.txs()
	if len(txs) != 1 || !strings.Contains(txs[0], "/dydxprotocol.clob.MsgCancelOrder") {
		t.Fatal("no cancel broadcast")
	}
	if _, err = exg.CancelOrder("bbbbbbbb-0000-0000-0000-000000000000", "DOGE/USDC:USDC", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("unknown order: %v", err)
	}
}

func TestIdentity(t *testing.T) {
	v := loadVectors(t)
	f := newFakeNode(t)
	// mnemonic secret
	ex1 := newTestExg(t, f, map[string]interface{}{banexg.OptApiSecret: v.Mnemonics[0].Mnemonic})
	if id, err := ex1.identity(""); err != nil || id.address != v.Mnemonics[0].Address || id.key == nil {
		t.Fatalf("mnemonic identity %v %+v", err, id)
	}
	// read-only account by address
	ex2 := newTestExg(t, f, map[string]interface{}{banexg.OptApiSecret: "", banexg.OptApiKey: v.Address})
	id, err := ex2.identity("")
	if err != nil || id.key != nil || id.address != v.Address {
		t.Fatalf("read-only identity %v %+v", err, id)
	}
	if _, err = ex2.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 47000, nil); err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("read-only trade: %v", err)
	}
	if _, err = ex2.CancelOrder("x", "BTC/USDC:USDC", nil); err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("read-only cancel: %v", err)
	}
	// ApiKey of another address than the key: permissioned keys are not supported
	ex3 := newTestExg(t, f, map[string]interface{}{banexg.OptApiKey: v.Mnemonics[0].Address})
	if _, err = ex3.identity(""); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("address mismatch: %v", err)
	}
	ex4 := newTestExg(t, f, map[string]interface{}{banexg.OptApiSecret: "", banexg.OptApiKey: "dydx1notanaddress"})
	if _, err = ex4.identity(""); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("invalid uid: %v", err)
	}
	ex5 := newTestExg(t, f, map[string]interface{}{banexg.OptApiSecret: "zz"})
	if _, err = ex5.identity(""); err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("invalid secret: %v", err)
	}
	// NoTrade accounts may not broadcast
	ex6 := newTestExg(t, f, nil)
	acc, _ := ex6.GetAccount("")
	acc.NoTrade = true
	if _, err = ex6.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 47000, nil); err == nil || err.Code != errs.CodeNoTrade {
		t.Fatalf("no trade account: %v", err)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		status  int
		body    string
		risky   bool
		want    int
		wantNil bool
	}{
		{404, `{"errors":[{"msg":"Unable to find order id abc"}]}`, false, errs.CodeOrderNotFound, false},
		{404, `{"errors":[{"msg":"No subaccount found with address x and subaccountNumber 0"}]}`, false, errs.CodeDataNotFound, false},
		{400, `{"errors":[{"msg":"market must be provided if marketType is provided"}]}`, false, errs.CodeExchangeError, false},
		{404, `{"code":5,"message":"account dydx1x not found","details":[]}`, false, errs.CodeDataNotFound, false},
		{503, `<html>`, false, 0, true},
		{400, `not json`, false, 0, true},
	}
	for i, c := range cases {
		err := mapHTTPError(&banexg.Entry{Risky: c.risky}, c.status, c.body)
		if c.wantNil != (err == nil) || err != nil && err.Code != c.want {
			t.Errorf("case %d: %v want code %d nil=%v", i, err, c.want, c.wantNil)
		}
	}
	tx := map[string]int{
		"account sequence mismatch, expected 5, got 4: incorrect account sequence": errs.CodeInvalidRequest,
		"Subticks must be a multiple of the ClobPair's SubticksPerTick":            errs.CodePrecisionViolation,
		"Order Id already exists":       errs.CodeDuplicateRequest,
		"insufficient funds":            errs.CodeInsufficientMargin,
		"signature verification failed": errs.CodeSignFail,
		"something unknown":             errs.CodeOrderRejected,
	}
	for log, want := range tx {
		if got := txError("clob", 7, log); got.Code != want {
			t.Errorf("%q: code %d want %d", log, got.Code, want)
		}
	}
	if !seqMismatch("account sequence mismatch, expected 5") || seqMismatch("ok") {
		t.Error("seqMismatch")
	}
}
