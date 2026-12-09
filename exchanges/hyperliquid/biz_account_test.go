package hyperliquid

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// Account payloads follow the shapes documented in the Hyperliquid info API.
const perpStateJSON = `{
 "marginSummary":{"accountValue":"13109.482328","totalNtlPos":"4800.5","totalRawUsd":"15000.0","totalMarginUsed":"1200.12"},
 "crossMarginSummary":{"accountValue":"13109.482328","totalNtlPos":"4800.5","totalRawUsd":"15000.0","totalMarginUsed":"1200.12"},
 "crossMaintenanceMarginUsed":"600.06","withdrawable":"11000.5","time":1700000000123,
 "assetPositions":[
  {"type":"oneWay","position":{"coin":"BTC","szi":"-0.08","entryPx":"61000.0","positionValue":"4800.0","unrealizedPnl":"80.0",
   "returnOnEquity":"0.0655","liquidationPx":"70000.5","marginUsed":"1200.0","leverage":{"type":"cross","value":4},"cumFunding":{"allTime":"1","sinceOpen":"1","sinceChange":"1"}}},
  {"type":"oneWay","position":{"coin":"ETH","szi":"2.5","entryPx":"3000.0","positionValue":"7600.0","unrealizedPnl":"100.0",
   "returnOnEquity":"0.1","liquidationPx":null,"marginUsed":"760.0","leverage":{"type":"isolated","value":10,"rawUsd":"700.0"}}},
  {"type":"oneWay","position":{"coin":"kPEPE","szi":"0.0","entryPx":null,"positionValue":"0.0","unrealizedPnl":"0.0","returnOnEquity":"0.0","liquidationPx":null,"marginUsed":"0.0","leverage":{"type":"cross","value":3}}}
 ]}`

func TestFetchBalanceAndPositions(t *testing.T) {
	f := newFake(t)
	f.info["clearinghouseState"] = perpStateJSON
	f.info["spotClearinghouseState"] = `{"balances":[{"coin":"USDC","token":0,"total":"100.5","hold":"20.25","entryNtl":"0.0"},{"coin":"HYPE","token":150,"total":"3.0","hold":"0.0","entryNtl":"60.0"}]}`
	exg := newTestExg(t, f, nil)
	bal, err := exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := bal.Assets[usdc]
	if a.Total != 13109.482328 || a.Used != 1200.12 || math.Abs(a.Free-(13109.482328-1200.12)) > 1e-9 || a.UPol != 180 ||
		bal.Total[usdc] != a.Total || bal.Info.Map()["withdrawable"] != "11000.5" || bal.TimeStamp != 1700000000123 {
		t.Fatalf("perp balance %+v %+v", a, bal)
	}
	if req := f.infoReqs[len(f.infoReqs)-1]; req["user"] != testAccount || req["dex"] != "" {
		t.Fatalf("request %v", req)
	}
	spot, err := exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || spot.Assets["USDC"].Free != 80.25 || spot.Assets["USDC"].Used != 20.25 || spot.Total["HYPE"] != 3 {
		t.Fatalf("spot balance %+v %v", spot, err)
	}
	pos, err := exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 2 {
		t.Fatalf("positions %v %v", pos, err)
	}
	short := pos[0]
	if short.Symbol != "BTC/USDC:USDC" || short.Side != banexg.PosSideShort || short.Contracts != 0.08 || short.EntryPrice != 61000 ||
		short.Leverage != 4 || short.MarginMode != banexg.MarginCross || short.Isolated || short.LiquidationPrice != 70000.5 ||
		short.Notional != 4800 || short.MarkPrice != 60000 || short.UnrealizedPnl != 80 || math.Abs(short.Percentage-6.55) > 1e-9 ||
		short.InitialMargin != 1200 || math.Abs(short.MaintMargin-4800*0.0125) > 1e-9 {
		t.Fatalf("short %+v", short)
	}
	long := pos[1]
	if long.Side != banexg.PosSideLong || !long.Isolated || long.MarginMode != banexg.MarginIsolated || long.LiquidationPrice != 0 || long.Leverage != 10 {
		t.Fatalf("long %+v", long)
	}
	one, err := exg.FetchAccountPositions([]string{"ETH/USDC:USDC"}, nil)
	if err != nil || len(one) != 1 || one[0].Symbol != "ETH/USDC:USDC" {
		t.Fatalf("filtered %v %v", one, err)
	}
	if cur, _ := exg.GetLeverage("ETH/USDC:USDC", 0, ""); cur != 0 {
		t.Logf("leverage cache is only filled by SetLeverage/ws: %v", cur)
	}
	// vault queries use the vault address
	exg = newTestExg(t, f, map[string]interface{}{OptVaultAddress: "0xABCDEFabcdef0123456789012345678901234567"})
	if _, err = exg.FetchPositions(nil, nil); err != nil {
		t.Fatal(err)
	}
	if req := f.infoReqs[len(f.infoReqs)-1]; req["user"] != "0xabcdefabcdef0123456789012345678901234567" {
		t.Fatalf("vault request %v", req)
	}
	// without ApiKey the signer address is the account
	exg = newTestExg(t, f, map[string]interface{}{banexg.OptApiKey: ""})
	if _, err = exg.FetchPositions(nil, nil); err != nil {
		t.Fatal(err)
	}
	if req := f.infoReqs[len(f.infoReqs)-1]; req["user"] != mustWallet(t).Address() {
		t.Fatalf("signer request %v", req)
	}
}

const frontendOrdersJSON = `[
 {"coin":"BTC","side":"B","limitPx":"59000.0","sz":"0.05","oid":901,"timestamp":1700000000000,"triggerCondition":"N/A","isTrigger":false,"triggerPx":"0.0",
  "children":[],"isPositionTpsl":false,"reduceOnly":false,"orderType":"Limit","origSz":"0.1","tif":"Gtc","cloid":"0x00000000000000000000000000000009"},
 {"coin":"ETH","side":"A","limitPx":"2900.0","sz":"1.0","oid":902,"timestamp":1700000001000,"triggerCondition":"Price below 2950","isTrigger":true,"triggerPx":"2950.0",
  "children":[],"isPositionTpsl":false,"reduceOnly":true,"orderType":"Stop Market","origSz":"1.0","tif":null,"cloid":null},
 {"coin":"@107","side":"B","limitPx":"20.5","sz":"10.0","oid":903,"timestamp":1700000002000,"isTrigger":false,"triggerPx":"0.0","reduceOnly":false,
  "orderType":"Limit","origSz":"10.0","tif":"Alo"}
]`

func TestFetchOrders(t *testing.T) {
	f := newFake(t)
	f.info["frontendOpenOrders"] = frontendOrdersJSON
	f.info["historicalOrders"] = `[
	 {"order":{"coin":"BTC","side":"B","limitPx":"59000.0","sz":"0.0","oid":801,"timestamp":1700000000000,"origSz":"0.1","orderType":"Limit","tif":"Gtc","reduceOnly":false,"isTrigger":false,"triggerPx":"0.0"},"status":"filled","statusTimestamp":1700000005000},
	 {"order":{"coin":"BTC","side":"A","limitPx":"61000.0","sz":"0.04","oid":802,"timestamp":1700000100000,"origSz":"0.1","orderType":"Limit","tif":"Ioc","reduceOnly":false,"isTrigger":false,"triggerPx":"0.0"},"status":"canceled","statusTimestamp":1700000101000},
	 {"order":{"coin":"ETH","side":"B","limitPx":"2000.0","sz":"1.0","oid":803,"timestamp":1700000200000,"origSz":"1.0","orderType":"Limit","tif":"Gtc","reduceOnly":false,"isTrigger":false,"triggerPx":"0.0"},"status":"perpMarginRejected","statusTimestamp":1700000200001},
	 {"order":{"coin":"ETH","side":"B","limitPx":"2000.0","sz":"1.0","oid":804,"timestamp":1700000300000,"origSz":"1.0","orderType":"Limit","tif":"Gtc","reduceOnly":false,"isTrigger":false,"triggerPx":"0.0"},"status":"selfTradeCanceled","statusTimestamp":1700000300001}]`
	exg := newTestExg(t, f, nil)
	open, err := exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil || len(open) != 3 {
		t.Fatalf("open %v %v", open, err)
	}
	o := open[0]
	if o.ID != "901" || o.Status != banexg.OdStatusPartFilled || o.Amount != 0.1 || o.Filled != 0.05 || o.Remaining != 0.05 || o.Price != 59000 ||
		o.Symbol != "BTC/USDC:USDC" || o.ClientOrderID != "0x00000000000000000000000000000009" || o.TimeInForce != "GTC" {
		t.Fatalf("limit order %+v", o)
	}
	if o.PositionSide != banexg.PosSideBoth {
		t.Fatalf("one-way order must report positionSide both: %+v", o)
	}
	sl := open[1]
	if sl.Type != banexg.OdTypeStopMarket || sl.StopLossPrice != 2950 || sl.TriggerPrice != 2950 || !sl.ReduceOnly || sl.Side != "sell" || sl.Status != banexg.OdStatusOpen {
		t.Fatalf("stop order %+v", sl)
	}
	if sp := open[2]; sp.Symbol != "HYPE/USDC" || !sp.PostOnly || sp.TimeInForce != "PO" {
		t.Fatalf("spot order %+v", sp)
	}
	if only, _ := exg.FetchOpenOrders("ETH/USDC:USDC", 0, 0, nil); len(only) != 1 || only[0].ID != "902" {
		t.Fatalf("symbol filter %v", only)
	}
	if _, err = exg.FetchOpenOrders("", 0, 2, map[string]interface{}{banexg.ParamFullSnapshot: true}); err == nil {
		t.Fatal("full snapshot beyond limit must fail")
	}
	if lim, err := exg.FetchOpenOrders("", 0, 2, nil); err != nil || len(lim) != 2 {
		t.Fatalf("limit %v %v", lim, err)
	}
	hist, err := exg.FetchOrders("", 0, 0, nil)
	if err != nil || len(hist) != 4 {
		t.Fatalf("history %v %v", hist, err)
	}
	want := []string{banexg.OdStatusFilled, banexg.OdStatusCanceled, banexg.OdStatusRejected, banexg.OdStatusCanceled}
	for i, od := range hist {
		if od.Status != want[i] {
			t.Errorf("order %s status %s want %s", od.ID, od.Status, want[i])
		}
	}
	if hist[0].Filled != 0.1 || hist[0].Remaining != 0 || hist[1].Filled != 0.06 || hist[1].LastUpdateTimestamp != 1700000101000 {
		t.Fatalf("fills %+v %+v", hist[0], hist[1])
	}
	if sel, _ := exg.FetchOrders("BTC/USDC:USDC", 1700000050000, 0, nil); len(sel) != 1 || sel[0].ID != "802" {
		t.Fatalf("since filter %v", sel)
	}
	if last, _ := exg.FetchOrders("", 0, 1, nil); len(last) != 1 || last[0].ID != "804" {
		t.Fatalf("limit keeps the newest: %v", last)
	}
}

func TestFetchOrdersDedupAndTriggered(t *testing.T) {
	f := newFake(t)
	f.info["historicalOrders"] = `[
	 {"order":{"coin":"BTC","side":"B","limitPx":"59000.0","sz":"0.1","oid":801,"timestamp":1700000000000,"origSz":"0.1","orderType":"Limit","tif":"Gtc"},"status":"open","statusTimestamp":1700000000001},
	 {"order":{"coin":"BTC","side":"B","limitPx":"59000.0","sz":"0.1","oid":801,"timestamp":1700000000000,"origSz":"0.1","orderType":"Limit","tif":"Gtc"},"status":"canceled","statusTimestamp":1700000009000},
	 {"order":{"coin":"BTC","side":"A","limitPx":"50000.0","sz":"0.1","oid":802,"timestamp":1700000100000,"origSz":"0.1","orderType":"Stop Market","isTrigger":true,"triggerPx":"51000.0"},"status":"triggered","statusTimestamp":1700000101000}]`
	exg := newTestExg(t, f, nil)
	hist, err := exg.FetchOrders("", 0, 0, nil)
	if err != nil || len(hist) != 2 {
		t.Fatalf("history %v %v", hist, err)
	}
	if hist[0].ID != "801" || hist[0].Status != banexg.OdStatusCanceled {
		t.Fatalf("latest status wins: %+v", hist[0])
	}
	if hist[1].Status != banexg.OdStatusOpen || hist[1].Filled != 0 || hist[1].Remaining != 0.1 {
		t.Fatalf("triggered is not filled: %+v", hist[1])
	}
}

func TestFetchBalanceUnifiedAccount(t *testing.T) {
	f := newFake(t)
	f.info["clearinghouseState"] = perpStateJSON
	f.info["spotClearinghouseState"] = `{"balances":[{"coin":"USDC","token":0,"total":"100.5","hold":"20.25"}]}`
	f.info["userAbstraction"] = `"unifiedAccount"`
	exg := newTestExg(t, f, nil)
	bal, err := exg.FetchBalance(nil)
	if err != nil || bal.Assets[usdc].Total != 100.5 || bal.Assets[usdc].Used != 20.25 {
		t.Fatalf("unified perp balance reads the spot collateral: %+v %v", bal, err)
	}
	f.info["userAbstraction"] = `"default"`
	if bal, err = exg.FetchBalance(nil); err != nil || bal.Assets[usdc].Total != 13109.482328 {
		t.Fatalf("standard account %+v %v", bal, err)
	}
}

func TestFetchOrderWithFills(t *testing.T) {
	f := newFake(t)
	f.info["orderStatus"] = `{"status":"order","order":{"order":{"coin":"BTC","side":"B","limitPx":"61000.0","sz":"0.0","oid":801,"timestamp":1700000000000,"origSz":"0.1",
		"orderType":"Limit","tif":"Ioc","reduceOnly":false,"isTrigger":false,"triggerPx":"0.0","cloid":"0x0000000000000000000000000000000a"},"status":"filled","statusTimestamp":1700000000500}}`
	f.info["userFillsByTime"] = `[
	 {"coin":"BTC","px":"60000.0","sz":"0.04","side":"B","time":1700000000100,"dir":"Open Long","closedPnl":"0.0","hash":"0xaa","oid":801,"crossed":true,"fee":"1.08","tid":11,"feeToken":"USDC"},
	 {"coin":"BTC","px":"60500.0","sz":"0.06","side":"B","time":1700000000200,"dir":"Open Long","closedPnl":"0.0","hash":"0xbb","oid":801,"crossed":true,"fee":"1.63","tid":12,"feeToken":"USDC"},
	 {"coin":"BTC","px":"1.0","sz":"9","side":"B","time":1700000000300,"dir":"Open Long","closedPnl":"0.0","hash":"0xcc","oid":999,"crossed":true,"fee":"5","tid":13,"feeToken":"USDC"}]`
	exg := newTestExg(t, f, nil)
	od, err := exg.FetchOrder("BTC/USDC:USDC", "801", nil)
	if err != nil {
		t.Fatal(err)
	}
	avg := (0.04*60000 + 0.06*60500) / 0.1
	if od.Status != banexg.OdStatusFilled || math.Abs(od.Average-avg) > 1e-9 || od.Filled != 0.1 || math.Abs(od.Fee.Cost-2.71) > 1e-9 ||
		od.Fee.Currency != "USDC" || od.Fee.IsMaker || od.LastTradeTimestamp != 1700000000200 || math.Abs(od.Cost-avg*0.1) > 1e-6 {
		t.Fatalf("order %+v fee %+v", od, od.Fee)
	}
	reqs := f.infoReqs
	if reqs[0]["oid"] != float64(801) {
		t.Fatalf("oid query %v", reqs[0])
	}
	// client order id queries go as strings
	if _, err = exg.FetchOrder("", "0x0000000000000000000000000000000a", nil); err != nil {
		t.Fatal(err)
	}
	if req := f.infoReqs[len(f.infoReqs)-2]; req["oid"] != "0x0000000000000000000000000000000a" {
		t.Fatalf("cloid query %v", req)
	}
	f.info["orderStatus"] = `{"status":"unknownOid"}`
	if _, err = exg.FetchOrder("", "5", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("unknown oid: %v", err)
	}
}

func TestFetchIncomeHistory(t *testing.T) {
	f := newFake(t)
	f.info["userFunding"] = `[{"time":1700000003600,"hash":"0x00","delta":{"type":"funding","coin":"BTC","usdc":"-0.5","szi":"0.1","fundingRate":"0.0000125","nSamples":null}},
	 {"time":1700000007200,"hash":"0x00","delta":{"type":"funding","coin":"ETH","usdc":"0.25","szi":"-1","fundingRate":"0.00001","nSamples":null}}]`
	f.info["userFillsByTime"] = `[{"coin":"BTC","px":"60000.0","sz":"0.1","side":"A","time":1700000005000,"dir":"Close Long","closedPnl":"12.5","hash":"0xaa","oid":1,"crossed":true,"fee":"2.7","tid":5,"feeToken":"USDC"}]`
	exg := newTestExg(t, f, nil)
	all, err := exg.FetchIncomeHistory("", "", 1700000000000, 0, nil)
	if err != nil || len(all) != 4 {
		t.Fatalf("income %v %v", all, err)
	}
	var got = map[string]float64{}
	for _, it := range all {
		got[it.IncomeType+it.Symbol] = it.Income
	}
	if got["FUNDING_FEEBTC/USDC:USDC"] != -0.5 || got["FUNDING_FEEETH/USDC:USDC"] != 0.25 || got["REALIZED_PNLBTC/USDC:USDC"] != 12.5 || got["COMMISSIONBTC/USDC:USDC"] != -2.7 {
		t.Fatalf("income values %v", got)
	}
	if all[0].Time > all[1].Time || all[3].Time != 1700000007200 {
		t.Fatalf("not sorted %v", all)
	}
	fund, err := exg.FetchIncomeHistory("funding", "ETH/USDC:USDC", 0, 0, nil)
	if err != nil || len(fund) != 1 || fund[0].Income != 0.25 || fund[0].Asset != "USDC" {
		t.Fatalf("funding %v %v", fund, err)
	}
	if pnl, _ := exg.FetchIncomeHistory("REALIZED_PNL", "", 0, 0, nil); len(pnl) != 1 {
		t.Fatalf("pnl %v", pnl)
	}
}

func TestFetchMyTrades(t *testing.T) {
	f := newFake(t)
	f.info["userFillsByTime"] = `[
	 {"coin":"BTC","px":"60000.0","sz":"0.04","side":"B","time":1700000000200,"dir":"Close Long","closedPnl":"1","hash":"0xaa","oid":801,"crossed":false,"fee":"1.08","tid":12,"feeToken":"USDC"},
	 {"coin":"BTC","px":"60500.0","sz":"0.06","side":"B","time":1700000000100,"dir":"Open Long","closedPnl":"0","hash":"0xaa","oid":801,"crossed":true,"fee":"1.63","tid":11,"feeToken":"USDC"},
	 {"coin":"ETH","px":"3000.0","sz":"1","side":"A","time":1700000000300,"dir":"Open Short","closedPnl":"0","hash":"0xbb","oid":802,"crossed":true,"fee":"1","tid":13,"feeToken":"USDC"}]`
	exg := newTestExg(t, f, nil)
	res, err := exg.FetchMyTrades("BTC/USDC:USDC", 1700000000000, 0, map[string]interface{}{banexg.ParamUntil: 1700000009000})
	if err != nil || len(res) != 2 {
		t.Fatalf("trades %v %v", res, err)
	}
	if res[0].ID != "11" || res[1].ID != "12" || res[1].Filled != 0.1 || !res[1].ReduceOnly || !res[1].Maker || res[1].Side != "buy" || res[1].Fee.Cost != 1.08 {
		t.Fatalf("parsed %+v %+v", res[0], res[1])
	}
	if res[0].PosSide != banexg.PosSideBoth {
		t.Fatalf("one-way fill must report posSide both: %+v", res[0])
	}
	if req := f.infoReqs[len(f.infoReqs)-1]; req["startTime"] != float64(1700000000000) || req["endTime"] != float64(1700000009000) {
		t.Fatalf("req %v", req)
	}
	if all, err := exg.FetchMyTrades("", 0, 2, nil); err != nil || len(all) != 2 {
		t.Fatalf("limit %v %v", all, err)
	}
}

func TestFetchMyTradesPaging(t *testing.T) {
	f := newFake(t)
	var rows []string
	for i := 0; i < maxFillsPerReq; i++ {
		rows = append(rows, fmt.Sprintf(`{"coin":"BTC","px":"1","sz":"1","side":"B","time":%d,"dir":"Open Long","closedPnl":"0","hash":"0x","oid":1,"crossed":true,"fee":"0","tid":%d,"feeToken":"USDC"}`, 1700000000000+i, i+1))
	}
	f.info["userFillsByTime"] = "[" + strings.Join(rows, ",") + "]"
	exg := newTestExg(t, f, nil)
	res, err := exg.FetchMyTrades("", 1700000000000, 0, nil)
	if err != nil || len(res) != maxFillsPerReq || len(f.infoReqs) < 2 {
		t.Fatalf("n=%d reqs=%d err=%v", len(res), len(f.infoReqs), err)
	}
	if got := f.infoReqs[len(f.infoReqs)-1]["startTime"]; got != float64(1700000000000+maxFillsPerReq-1) {
		t.Fatalf("next start %v", got)
	}
}
