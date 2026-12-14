package grvt

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	orderJSON = `{"order_id":"0x0100000100fa5f6f5f2f8d3d84f4f7b1","sub_account_id":"8289849667772468","is_market":false,"time_in_force":"GOOD_TILL_TIME","post_only":false,"reduce_only":true,
	"legs":[{"instrument":"BTC_USDT_Perp","size":"0.5","limit_price":"47000.0","is_buying_asset":true}],
	"signature":{"signer":"0xee2060eecac18bec7f8f670d751801294911e445","r":"0x01","s":"0x02","v":28,"expiration":"1767455222801000000","nonce":"1375879248","chain_id":"0"},
	"metadata":{"client_order_id":"9223372036854775999","create_time":"1796706841500000000"},
	"state":{"status":"OPEN","reject_reason":"UNSPECIFIED","book_size":["0.3"],"traded_size":["0.2"],"update_time":"1796706842000000000","avg_fill_price":["47010.5"]}}`
	createdJSON = `{"result":{"order_id":"0x00","sub_account_id":"8289849667772468","is_market":false,"time_in_force":"GOOD_TILL_TIME","post_only":false,"reduce_only":false,
	"legs":[{"instrument":"BTC_USDT_Perp","size":"0.5","limit_price":"47000.0","is_buying_asset":true}],
	"signature":{"signer":"0xee","r":"0x01","s":"0x02","v":28,"expiration":"1767455222801000000","nonce":1375879248},
	"metadata":{"client_order_id":"9223372036854775999","create_time":"0"},
	"state":{"status":"PENDING","reject_reason":"UNSPECIFIED","book_size":["0.5"],"traded_size":["0"],"update_time":"1796706841500000000","avg_fill_price":["0"]}}}`
	fillJSON = `{"event_time":"1796706843000000000","sub_account_id":"8289849667772468","instrument":"BTC_USDT_Perp","is_buyer":true,"is_taker":false,"size":"0.2","price":"47010.5",
	"realized_pnl":"0.0","fee":"-0.094","fee_rate":"-0.01","trade_id":"234328651-1","order_id":"0x0100000100fa5f6f5f2f8d3d84f4f7b1","client_order_id":"9223372036854775999","fee_currency":"USDT"}`
	positionJSON = `{"event_time":"1796706844000000000","sub_account_id":"8289849667772468","instrument":"BTC_USDT_Perp","size":"-0.4","notional":"-18800.0","entry_price":"47100.0","mark_price":"47000.0",
	"unrealized_pnl":"40.0","roi":"0.2","est_liquidation_price":"52000.0","leverage":"10","margin_type":"CROSS","isolated_im":"0","isolated_mm":"0"}`
)

func TestLoadMarkets(t *testing.T) {
	exg, s := newStub(t, false)
	markets, err := exg.LoadMarkets(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := markets["BTC_USDT_Fut_20Oct23"]; ok || len(markets) != 5 {
		t.Fatalf("only perpetuals are loaded: %d", len(markets))
	}
	btc := markets["BTC/USDT:USDT"]
	hash, dec := instrumentOf(btc)
	if btc.ID != "BTC_USDT_Perp" || !btc.Linear || !btc.Swap || !btc.Contract || btc.Type != banexg.MarketLinear || btc.Settle != "USDT" ||
		hash != "0x030501" || dec != 9 || !btc.Active || btc.ContractSize != 1 {
		t.Fatalf("btc %+v", btc)
	}
	if btc.Precision.Price != 0.1 || btc.Precision.Amount != 0.001 || btc.Precision.ModePrice != banexg.PrecModeTickSize ||
		btc.Limits.Cost.Min != 100 || btc.Limits.Amount.Min != 0.001 {
		t.Fatalf("btc precision/limits %+v %+v", btc.Precision, btc.Limits)
	}
	if markets["AAPL/USDT:USDT"].Asset != banexg.AssetStock || markets["XAU/USDT:USDT"].Asset != banexg.AssetCFD || btc.Asset != "" {
		t.Fatal("asset classes")
	}
	if old := markets["OLD/USDT:USDT"]; !old.Active || old.Status != banexg.StatusCloseOnly {
		t.Fatalf("reduce only instrument is Active with status close_only: %+v", old)
	}
	if p, err := exg.PrecPrice(btc, 47000.04); err != nil || p != 47000 {
		t.Fatalf("PrecPrice %v %v", p, err)
	}
	if a, err := exg.PrecAmount(btc, 0.12399); err != nil || math.Abs(a-0.123) > 1e-12 {
		t.Fatalf("PrecAmount %v %v", a, err)
	}
	if got := s.reqsOf("/full/all_instruments"); len(got) != 0 {
		t.Fatal("unexpected path")
	}
	body := s.reqsOf("/full/v1/all_instruments")[0].Body
	if kind, _ := body["kind"].([]interface{}); len(kind) != 1 || kind[0] != "PERPETUAL" || body["is_active"] != true {
		t.Fatalf("instruments request %v", body)
	}
}

func TestTickerBookFunding(t *testing.T) {
	exg, s := newStub(t, false)
	s.respond("/full/v1/ticker", 200, `{"result":{"event_time":"1796706841500000000","instrument":"BTC_USDT_Perp","mark_price":"47265.9","index_price":"47281.2","last_price":"47211.8","best_bid_price":"47282.7","best_bid_size":"5.9","best_ask_price":"47282.8","best_ask_size":"1.7","buy_volume_24h_b":"1068.4","sell_volume_24h_b":"1059.9","buy_volume_24h_q":"50625164","sell_volume_24h_q":"50190124","high_price":"48740.5","low_price":"46083.5","open_price":"47586.8","open_interest":"2527.4","funding_rate":"0.01","next_funding_time":"1796716800000000000"}}`)
	tk, err := exg.FetchTicker("BTC/USDT:USDT", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.TimeStamp != 1796706841500 || tk.Last != 47211.8 || tk.Bid != 47282.7 || tk.BidVolume != 5.9 || tk.High != 48740.5 ||
		math.Abs(tk.BaseVolume-2128.3) > 1e-6 || tk.MarkPrice != 47265.9 || tk.OpenInterest != 2527.4 || math.Abs(tk.Percentage-(-0.7881)) > 1e-3 {
		t.Fatalf("ticker %+v", tk)
	}
	if tk.PreviousClose != tk.Open || tk.PreviousClose <= 0 || math.Abs(tk.Change-(tk.Last-tk.PreviousClose)) > 1e-6 {
		t.Fatalf("change must be Last-PreviousClose: %+v", tk)
	}
	fr, err := exg.FetchFundingRate("BTC/USDT:USDT", nil)
	if err != nil || math.Abs(fr.FundingRate-0.0001) > 1e-12 || fr.NextFundingTimestamp != 1796716800000 || fr.Interval != "8h" {
		t.Fatalf("funding %v %+v", err, fr) // percentage points 0.01 -> fraction 0.0001
	}
	s.respond("/full/v1/book", 200, `{"result":{"event_time":"1796706842050000000","instrument":"BTC_USDT_Perp","bids":[{"price":"100.5","size":"2","num_orders":1},{"price":"100.4","size":"3","num_orders":1},{"price":"100.3","size":"1","num_orders":1}],"asks":[{"price":"100.6","size":"1.5","num_orders":1},{"price":"100.7","size":"4","num_orders":2}]}}`)
	ob, err := exg.FetchOrderBook("BTC/USDT:USDT", 2, nil)
	if err != nil || ob.TimeStamp != 1796706842050 || len(ob.Bids.Price) != 2 || ob.Bids.Price[0] != 100.5 || ob.Asks.Price[0] != 100.6 || ob.Asks.Size[1] != 4 {
		t.Fatalf("book %v %+v", err, ob)
	}
	if got := s.reqsOf("/full/v1/book")[0].Body["depth"]; got != 10.0 {
		t.Fatalf("depth for limit 2 must round up to 10, got %v", got)
	}
	if bookDepth(0) != 50 || bookDepth(11) != 50 || bookDepth(100) != 100 || bookDepth(9999) != 500 {
		t.Fatal("bookDepth")
	}
	s.respond("/full/v1/funding", 200, `{"result":[{"instrument":"BTC_USDT_Perp","funding_rate":"0.02","funding_time":"1796688000000000000"},{"instrument":"BTC_USDT_Perp","funding_rate":"-0.01","funding_time":"1796659200000000000"}]}`)
	hist, err := exg.FetchFundingRateHistory("BTC/USDT:USDT", 1796000000000, 2, nil)
	if err != nil || len(hist) != 2 || hist[0].Timestamp != 1796659200000 || math.Abs(hist[0].FundingRate+0.0001) > 1e-12 || hist[1].FundingRate != 0.0002 {
		t.Fatalf("history %v %+v", err, hist)
	}
	if st := s.reqsOf("/full/v1/funding")[0].Body["start_time"]; st != "1796000000000000000" {
		t.Fatalf("start_time %v", st)
	}
}

// candlesBody answers kline requests like the exchange: newest first, start/end inclusive (by open time).
func candlesBody(body map[string]interface{}, tfMs, first, last int64) string {
	start, _ := strconv.ParseInt(fmt.Sprint(body["start_time"]), 10, 64)
	end, _ := strconv.ParseInt(fmt.Sprint(body["end_time"]), 10, 64)
	limit := int(body["limit"].(float64))
	var rows []string
	for ts := last; ts >= first && len(rows) < limit; ts -= tfMs {
		ns := ts * maxNs
		if (start > 0 && ns < start) || (end > 0 && ns > end) {
			continue
		}
		rows = append(rows, fmt.Sprintf(`{"open_time":"%d","close_time":"%d","open":"1","close":"2","high":"3","low":"0.5","volume_b":"10","volume_q":"20","trades":7,"instrument":"BTC_USDT_Perp"}`, ns, ns+tfMs*maxNs))
	}
	return `{"result":[` + strings.Join(rows, ",") + `],"next":""}`
}

func TestFetchOHLCV(t *testing.T) {
	exg, s := newStub(t, false)
	const hour, first, last = int64(3600000), int64(1700000000000), int64(1700000000000) + 2999*3600000
	s.mu.Lock()
	s.rsp["/full/v1/kline"] = func(b map[string]interface{}) (int, string) { return 200, candlesBody(b, hour, first, last) }
	s.mu.Unlock()
	sym := "BTC/USDT:USDT"
	ks, err := exg.FetchOHLCV(sym, "1h", 0, 5, nil)
	if err != nil || len(ks) != 5 || ks[4].Time != last || ks[0].Time != last-4*hour {
		t.Fatalf("latest %v len=%d", err, len(ks))
	}
	if ks[0].Open != 1 || ks[0].High != 3 || ks[0].Low != 0.5 || ks[0].Close != 2 || ks[0].Volume != 10 || ks[0].Quote != 20 || ks[0].TradeNum != 7 {
		t.Fatalf("candle %+v", ks[0])
	}
	// a window starting at since returns exactly [since, since+limit*tf), oldest first
	since := first + 100*hour
	ks, err = exg.FetchOHLCV(sym, "1h", since, 10, nil)
	if err != nil || len(ks) != 10 || ks[0].Time != since || ks[9].Time != since+9*hour {
		t.Fatalf("since window %v %v", err, ks)
	}
	// more than the page size pages backwards without gaps or duplicates
	ks, err = exg.FetchOHLCV(sym, "1h", 0, 2500, nil)
	if err != nil || len(ks) != 2500 {
		t.Fatalf("paged %v len=%d", err, len(ks))
	}
	for i := 1; i < len(ks); i++ {
		if ks[i].Time-ks[i-1].Time != hour {
			t.Fatalf("gap at %d: %d -> %d", i, ks[i-1].Time, ks[i].Time)
		}
	}
	if _, err = exg.FetchOHLCV(sym, "7m", 0, 5, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("bad timeframe: %v", err)
	}
}

func TestSessionLoginAndRetry(t *testing.T) {
	exg, s := newStub(t, false)
	s.respond("/full/v1/account_summary", 200, `{"result":{"event_time":"1796706841500000000","settle_currency":"USDT","unrealized_pnl":"12.5","total_equity":"1012.5","initial_margin":"100","available_balance":"900",
	"spot_balances":[{"currency":"USDT","balance":"1000","available_to_transfer":"880.5"},{"currency":"ETH","balance":"2","available_to_transfer":"2"}],"positions":[]}}`)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	usdt := bal.Assets["USDT"]
	if usdt.Total != 1000 || usdt.Free != 880.5 || math.Abs(usdt.Used-119.5) > 1e-9 || usdt.UPol != 12.5 || bal.Assets["ETH"].Free != 2 || bal.Assets["ETH"].UPol != 0 {
		t.Fatalf("balance %+v %+v", usdt, bal.Assets["ETH"])
	}
	req := s.reqsOf("/full/v1/account_summary")[0]
	if req.Header.Get("Cookie") != "gravity=tok1" || req.Header.Get("X-Grvt-Account-Id") != "acct-9" || req.Body["sub_account_id"] != vecSub {
		t.Fatalf("auth headers/body: %v %v", req.Header, req.Body)
	}
	if _, err = exg.FetchBalance(nil); err != nil || s.logins != 1 {
		t.Fatalf("session must be reused: logins=%d err=%v", s.logins, err)
	}
	// a 401 renews the session once
	n := 0
	s.mu.Lock()
	s.rsp["/full/v1/positions"] = func(map[string]interface{}) (int, string) {
		if n++; n == 1 {
			return 401, `{"code":1000,"message":"You need to authenticate prior to using this functionality","status":401}`
		}
		return 200, `{"result":[` + positionJSON + `]}`
	}
	s.mu.Unlock()
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 1 || s.logins != 2 {
		t.Fatalf("retry after 401: %v %v logins=%d", err, pos, s.logins)
	}
	if h := s.reqsOf("/full/v1/positions")[1].Header.Get("Cookie"); h != "gravity=tok2" {
		t.Fatalf("renewed cookie %q", h)
	}
	p := pos[0]
	if p.Symbol != "BTC/USDT:USDT" || p.Side != banexg.PosSideShort || p.Contracts != 0.4 || p.Notional != 18800 || p.Leverage != 10 ||
		p.EntryPrice != 47100 || p.MarkPrice != 47000 || p.UnrealizedPnl != 40 || p.LiquidationPrice != 52000 || p.MarginMode != banexg.MarginCross ||
		math.Abs(p.InitialMargin-1880) > 1e-9 || p.TimeStamp != 1796706844000 {
		t.Fatalf("position %+v", p)
	}
}

func TestLoginFailure(t *testing.T) {
	exg, _ := newStub(t, false)
	acc, _ := exg.GetAccount("")
	acc.Creds.ApiKey = "wrong"
	_, err := exg.FetchBalance(nil)
	if err == nil || err.Code != errs.CodeAccKeyError || !strings.Contains(err.Message(), "Invalid Credentials") {
		t.Fatalf("expect AccKeyError with the server message, got %v", err)
	}
}

func TestMissingCreds(t *testing.T) {
	exg, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exg.FetchBalance(nil); err == nil {
		t.Fatal("expected an error without credentials")
	}
}

func TestCreateOrder(t *testing.T) {
	exg, s := newStub(t, false)
	s.respond("/full/v1/create_order", 200, createdJSON)
	od, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, "buy", 0.5004, 47000.04, map[string]interface{}{banexg.ParamClientOrderId: "9223372036854775999"})
	if err != nil {
		t.Fatal(err)
	}
	if od.ID != "9223372036854775999" || od.ClientOrderID != od.ID || od.Status != banexg.OdStatusOpen || od.Symbol != "BTC/USDT:USDT" || od.Side != "buy" || od.Amount != 0.5 || od.Price != 47000 {
		t.Fatalf("order %+v", od)
	}
	posted := s.reqsOf("/full/v1/create_order")[0].Body["order"].(map[string]interface{})
	leg := posted["legs"].([]interface{})[0].(map[string]interface{})
	if posted["sub_account_id"] != vecSub || posted["is_market"] != false || posted["time_in_force"] != "GOOD_TILL_TIME" || posted["post_only"] != false || posted["reduce_only"] != false {
		t.Fatalf("order fields %v", posted)
	}
	if leg["instrument"] != "BTC_USDT_Perp" || leg["size"] != "0.5" || leg["limit_price"] != "47000" || leg["is_buying_asset"] != true {
		t.Fatalf("leg %v", leg) // amount/price are rounded to the market tick before signing
	}
	if _, has := posted["state"]; has || posted["metadata"].(map[string]interface{})["client_order_id"] != "9223372036854775999" {
		t.Fatalf("state must be absent and the client id carried: %v", posted)
	}
	sig := posted["signature"].(map[string]interface{})
	if sig["signer"] != vecAddr || sig["nonce"].(float64) <= 0 {
		t.Fatalf("signature %v", sig)
	}
	// the posted signature must be the EIP-712 signature of the posted fields (chain 325 on mainnet)
	nonce, _ := strconv.ParseUint(fmt.Sprint(int64(sig["nonce"].(float64))), 10, 32)
	exp, _ := strconv.ParseInt(sig["expiration"].(string), 10, 64)
	in := &OrderSignInput{SubAccountID: vecSub, TimeInForce: "GOOD_TILL_TIME",
		Legs:   []OrderLeg{{Instrument: "BTC_USDT_Perp", Size: "0.5", LimitPrice: "47000", IsBuyingAsset: true}},
		Hashes: map[string]string{"BTC_USDT_Perp": "0x030501"}, Decimals: map[string]int{"BTC_USDT_Perp": 9}, Nonce: uint32(nonce), Expiration: exp}
	want, serr := SignOrder(wlt(t), in, chainIDMain)
	if serr != nil || sig["r"] != want.R || sig["s"] != want.S || int(sig["v"].(float64)) != want.V {
		t.Fatalf("signature mismatch: posted %v want %+v err=%v", sig, want, serr)
	}
	if ttl := exp - exg.MilliSeconds()*maxNs; ttl > int64(30*24*3600)*1e9 || ttl < int64(24*3600)*1e9 {
		t.Fatalf("signature expiry must stay within 30 days: %d", ttl)
	}
}

func TestCreateOrderVariants(t *testing.T) {
	exg, s := newStub(t, false)
	s.respond("/full/v1/create_order", 200, createdJSON)
	post := func(odType, tif string, extra map[string]interface{}) map[string]interface{} {
		t.Helper()
		params := map[string]interface{}{banexg.ParamTimeInForce: tif}
		for k, v := range extra {
			params[k] = v
		}
		if _, err := exg.CreateOrder("BTC/USDT:USDT", odType, "sell", 1, 47000, params); err != nil {
			t.Fatal(err)
		}
		reqs := s.reqsOf("/full/v1/create_order")
		return reqs[len(reqs)-1].Body["order"].(map[string]interface{})
	}
	if o := post("market", "", nil); o["is_market"] != true || o["legs"].([]interface{})[0].(map[string]interface{})["limit_price"] != "0" ||
		o["legs"].([]interface{})[0].(map[string]interface{})["is_buying_asset"] != false {
		t.Fatalf("market %v", o)
	}
	if o := post("limit", "IOC", nil); o["time_in_force"] != "IMMEDIATE_OR_CANCEL" {
		t.Fatalf("ioc %v", o)
	}
	if o := post("limit", "FOK", map[string]interface{}{banexg.ParamReduceOnly: true}); o["time_in_force"] != "FILL_OR_KILL" || o["reduce_only"] != true {
		t.Fatalf("fok %v", o)
	}
	if o := post("limit", "PO", nil); o["post_only"] != true || o["time_in_force"] != "GOOD_TILL_TIME" {
		t.Fatalf("po %v", o)
	}
	if o := post("limit", "", map[string]interface{}{banexg.ParamPostOnly: true}); o["post_only"] != true {
		t.Fatalf("limit_maker %v", o)
	}
	id := s.reqsOf("/full/v1/create_order")[0].Body["order"].(map[string]interface{})["metadata"].(map[string]interface{})["client_order_id"].(string)
	if n, perr := strconv.ParseUint(id, 10, 64); perr != nil || n < 1<<63 {
		t.Fatalf("generated client order id %q must be in [2^63, 2^64)", id)
	}
	bad := []struct {
		name   string
		odType string
		amount float64
		params map[string]interface{}
	}{
		{"stop order", "stop_market", 1, nil},
		{"trigger price", "limit", 1, map[string]interface{}{banexg.ParamTriggerPrice: 1.0}},
		{"bad client id", "limit", 1, map[string]interface{}{banexg.ParamClientOrderId: "abc"}},
		{"below min size", "limit", 0.0004, nil},
		{"unknown tif", "limit", 1, map[string]interface{}{banexg.ParamTimeInForce: "GTD"}},
		{"post only market", "market", 1, map[string]interface{}{banexg.ParamPostOnly: true}},
	}
	before := len(s.reqsOf("/full/v1/create_order"))
	for _, c := range bad {
		if _, err := exg.CreateOrder("BTC/USDT:USDT", c.odType, "buy", c.amount, 47000, c.params); err == nil {
			t.Errorf("%s: expected an error", c.name)
		}
	}
	if _, err := exg.CreateOrder("BTC/USDT:USDT", "limit", "hold", 1, 47000, nil); err == nil {
		t.Error("bad side accepted")
	}
	if got := len(s.reqsOf("/full/v1/create_order")); got != before {
		t.Fatalf("invalid orders must not be sent: %d -> %d", before, got)
	}
}

func TestNoTradeAccountCannotOrder(t *testing.T) {
	exg, s := newStub(t, true)
	s.respond("/full/v1/create_order", 200, createdJSON)
	_, err := exg.CreateOrder("BTC/USDT:USDT", "limit", "buy", 1, 47000, nil)
	if err == nil || err.Code != errs.CodeNoTrade || len(s.reqsOf("/full/v1/create_order")) != 0 {
		t.Fatalf("expected NoTrade before any request, got %v", err)
	}
}

func TestCancelAndFetchOrder(t *testing.T) {
	exg, s := newStub(t, false)
	s.respond("/full/v1/cancel_order", 200, `{"result":{"ack":"true"}}`)
	od, err := exg.CancelOrder("0x0100000100fa5f6f5f2f8d3d84f4f7b1", "BTC/USDT:USDT", nil)
	if err != nil || od.Status != banexg.OdStatusCanceling || od.ClientOrderID != "" {
		t.Fatalf("cancel %v %+v", err, od)
	}
	if _, err = exg.CancelOrder("9223372036854775999", "BTC/USDT:USDT", nil); err != nil {
		t.Fatal(err)
	}
	reqs := s.reqsOf("/full/v1/cancel_order")
	if reqs[0].Body["order_id"] != "0x0100000100fa5f6f5f2f8d3d84f4f7b1" || reqs[0].Body["client_order_id"] != nil ||
		reqs[1].Body["client_order_id"] != "9223372036854775999" || reqs[1].Body["order_id"] != nil {
		t.Fatalf("id kinds: %v %v", reqs[0].Body, reqs[1].Body)
	}
	s.respond("/full/v1/order", 200, `{"result":`+orderJSON+`}`)
	got, err := exg.FetchOrder("BTC/USDT:USDT", "0x0100000100fa5f6f5f2f8d3d84f4f7b1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "0x0100000100fa5f6f5f2f8d3d84f4f7b1" || got.ClientOrderID != "9223372036854775999" || got.Status != banexg.OdStatusPartFilled ||
		got.Amount != 0.5 || got.Filled != 0.2 || math.Abs(got.Remaining-0.3) > 1e-12 || got.Average != 47010.5 || got.Price != 47000 ||
		!got.ReduceOnly || got.Timestamp != 1796706841500 || got.LastUpdateTimestamp != 1796706842000 || got.Type != banexg.OdTypeLimit ||
		math.Abs(got.Cost-0.2*47010.5) > 1e-9 {
		t.Fatalf("order %+v", got)
	}
	if _, err = exg.FetchOrder("BTC/USDT:USDT", "", nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("empty id: %v", err)
	}
}

func TestOrderStatusMapping(t *testing.T) {
	cases := []struct {
		st   OrderState
		want string
	}{
		{OrderState{Status: "PENDING"}, banexg.OdStatusOpen},
		{OrderState{Status: "OPEN", TradedSize: []utils.Num{0}}, banexg.OdStatusOpen},
		{OrderState{Status: "OPEN", TradedSize: []utils.Num{0.1}}, banexg.OdStatusPartFilled},
		{OrderState{Status: "FILLED", TradedSize: []utils.Num{1}}, banexg.OdStatusFilled},
		{OrderState{Status: "REJECTED"}, banexg.OdStatusRejected},
		{OrderState{Status: "CANCELLED", RejectReason: "CLIENT_CANCEL"}, banexg.OdStatusCanceled},
		{OrderState{Status: "CANCELLED", RejectReason: "EXPIRED"}, banexg.OdStatusExpired},
	}
	for _, c := range cases {
		if got := mapStatus(c.st); got != c.want {
			t.Errorf("%+v: got %s want %s", c.st, got, c.want)
		}
	}
}

func TestOpenOrdersHistoryAndFills(t *testing.T) {
	exg, s := newStub(t, false)
	s.respond("/full/v1/open_orders", 200, `{"result":[`+orderJSON+`]}`)
	orders, err := exg.FetchOpenOrders("BTC/USDT:USDT", 0, 0, nil)
	if err != nil || len(orders) != 1 || orders[0].Symbol != "BTC/USDT:USDT" {
		t.Fatalf("open orders %v %v", err, orders)
	}
	body := s.reqsOf("/full/v1/open_orders")[0].Body
	if base, _ := body["base"].([]interface{}); len(base) != 1 || base[0] != "BTC" || body["kind"].([]interface{})[0] != "PERPETUAL" {
		t.Fatalf("symbol filter %v", body)
	}
	// history pages follow the cursor and come back ascending
	older := strings.Replace(strings.Replace(orderJSON, `"create_time":"1796706841500000000"`, `"create_time":"1796706000000000000"`, 1), "0x0100000100fa5f6f5f2f8d3d84f4f7b1", "0x02", 1)
	page := 0
	s.mu.Lock()
	s.rsp["/full/v1/order_history"] = func(b map[string]interface{}) (int, string) {
		if page++; page == 1 {
			return 200, `{"result":[` + orderJSON + `],"next":"c1"}`
		}
		if b["cursor"] != "c1" {
			return 400, `{"code":3031,"message":"bad cursor"}`
		}
		return 200, `{"result":[` + older + `],"next":""}`
	}
	s.mu.Unlock()
	hist, err := exg.FetchOrders("BTC/USDT:USDT", 1796000000000, 0, map[string]interface{}{banexg.ParamUntil: int64(1797000000000)})
	if err != nil || len(hist) != 2 || hist[0].ID != "0x02" || hist[1].Timestamp != 1796706841500 {
		t.Fatalf("history %v %+v", err, hist)
	}
	first := s.reqsOf("/full/v1/order_history")[0].Body
	if first["start_time"] != "1796000000000000000" || first["end_time"] != "1797000000000000000" || first["limit"] != 500.0 {
		t.Fatalf("history request %v", first)
	}
	s.respond("/full/v1/fill_history", 200, `{"result":[`+fillJSON+`],"next":""}`)
	trades, err := exg.FetchMyTrades("BTC/USDT:USDT", 0, 10, nil)
	if err != nil || len(trades) != 1 {
		t.Fatalf("fills %v %v", err, trades)
	}
	f := trades[0]
	if f.ID != "234328651-1" || f.Side != "buy" || !f.Maker || f.Amount != 0.2 || f.Price != 47010.5 || f.Order != "0x0100000100fa5f6f5f2f8d3d84f4f7b1" ||
		f.Fee.Cost != -0.094 || f.Fee.Currency != "USDT" || f.ClientID != "9223372036854775999" || f.Timestamp != 1796706843000 {
		t.Fatalf("fill %+v fee=%+v", f, f.Fee)
	}
	if f.PosSide != banexg.PosSideBoth {
		t.Fatalf("one-way fill must report posSide both: %+v", f)
	}
}

func TestErrorMapping(t *testing.T) {
	exg, s := newStub(t, false)
	cases := []struct {
		status int
		body   string
		code   int
	}{
		{400, `{"code":2080,"message":"Insufficient margin to create order","status":400}`, errs.CodeInsufficientMargin},
		{400, `{"code":2064,"message":"Invalid limit price tick","status":400}`, errs.CodePrecisionViolation},
		{400, `{"code":2012,"message":"Client Order ID overlaps with existing active order","status":400}`, errs.CodeDuplicateRequest},
		{400, `{"code":2400,"message":"Reduce only order with no position","status":400}`, errs.CodeReduceOnlyRejected},
		{400, `{"code":2021,"message":"Limit Order must always be supplied with a limit price","status":400}`, errs.CodeOrderRejected},
		{200, `{"code":2080,"message":"Insufficient margin","status":200}`, errs.CodeInsufficientMargin},
		{500, `oops`, errs.CodeExecutionUnknown},
		{502, `{"code":9999}`, errs.CodeExecutionUnknown},
	}
	for _, c := range cases {
		s.respond("/full/v1/create_order", c.status, c.body)
		_, err := exg.CreateOrder("BTC/USDT:USDT", "limit", "buy", 1, 47000, nil)
		if err == nil || err.Code != c.code {
			t.Errorf("%d %s: got %v want code %d", c.status, c.body, err, c.code)
		}
	}
	if err := mapHTTPError(exg.Apis[MethodCreateOrder], 429, `{"code":1006,"message":"rate limit","status":429}`); err == nil || err.Code != errs.CodeRateLimit {
		t.Errorf("rate limit: %v", err)
	}
	// a rejected request is never retried: one request per order
	if got, want := len(s.reqsOf("/full/v1/create_order")), len(cases); got != want {
		t.Errorf("create_order must not be retried: %d requests for %d orders", got, want)
	}
}

func TestClientOrderCapability(t *testing.T) {
	exg, _ := newStub(t, false)
	id, ok := banexg.BuildClientOrderID(exg, "ns", 12, "c", true)
	if n, err := strconv.ParseUint(id, 10, 64); !ok || err != nil || n < 1<<63 {
		t.Fatalf("client order id %q ok=%v", id, ok)
	}
}

// GRVT answers HTTP 404 / code 1004 for an unknown order id: the order endpoints report CodeOrderNotFound.
func TestMissingOrderIsOrderNotFound(t *testing.T) {
	exg, s := newStub(t, false)
	body := `{"code":1004,"message":"Data Not Found","status":404}`
	s.respond("/full/v1/order", 404, body)
	s.respond("/full/v1/cancel_order", 404, body)
	if _, err := exg.FetchOrder("BTC/USDT:USDT", "0x0100000100fa5f6f5f2f8d3d84f4f7b1", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("fetch: %v", err)
	}
	if _, err := exg.CancelOrder("0x0100000100fa5f6f5f2f8d3d84f4f7b1", "BTC/USDT:USDT", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("cancel: %v", err)
	}
}
