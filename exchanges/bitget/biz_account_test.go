package bitget

import (
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestFetchBalanceSpotAndMix(t *testing.T) {
	var c captured
	exg := newMockBitget(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "spot") {
			orderServer(t, &c, `[{"coin":"BTC","available":"0.5","frozen":"0.1","locked":"0.05","uTime":"1700000000000"},{"coin":"USDT","available":"100","frozen":"0","locked":"0"}]`)(w, r)
			return
		}
		orderServer(t, &c, `[{"marginCoin":"USDT","locked":"3","available":"90","accountEquity":"105","usdtEquity":"105","unrealizedPL":"2"}]`)(w, r)
	}, MethodSpotGetAssets, MethodMixGetAccounts)
	seedMarkets(exg)
	bal, err := exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || bal.Assets["BTC"].Free != 0.5 || math.Abs(bal.Assets["BTC"].Used-0.15) > 1e-9 || math.Abs(bal.Assets["BTC"].Total-0.65) > 1e-9 || bal.Assets["USDT"].Total != 100 {
		t.Fatalf("spot balance: %v %+v", err, bal)
	}
	bal, err = exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || bal.Assets["USDT"].Free != 90 || bal.Assets["USDT"].Used != 15 || bal.Assets["USDT"].Total != 105 || bal.Assets["USDT"].UPol != 2 {
		t.Fatalf("mix balance: %v %+v", err, bal)
	}
	if got := c.last()["productType"]; got != "usdt-futures" {
		t.Fatalf("default linear productType: %v", got)
	}
}

func TestFetchPositions(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `[{"marginCoin":"USDT","symbol":"BTCUSDT","holdSide":"short","openDelegateSize":"0","marginSize":"12","available":"0.3","locked":"0","total":"0.3","leverage":"10","achievedProfits":"0","openPriceAvg":"46000","marginMode":"crossed","posMode":"hedge_mode","unrealizedPL":"-4.5","liquidationPrice":"52000","keepMarginRate":"0.004","markPrice":"46015","marginRatio":"0.01","cTime":"1700000000000","uTime":"1700000001000"},{"marginCoin":"USDT","symbol":"BTCUSDT","holdSide":"long","total":"0","available":"0","leverage":"10","posMode":"hedge_mode"}]`), MethodMixGetAllPosition)
	seedMarkets(exg)
	ps, err := exg.FetchPositions(nil, map[string]interface{}{banexg.ParamMarket: banexg.MarketLinear})
	if err != nil || len(ps) != 1 {
		t.Fatalf("positions: %v %+v", err, ps)
	}
	p := ps[0]
	if p.Symbol != "BTC/USDT:USDT" || p.Side != banexg.PosSideShort || p.Contracts != 0.3 || p.EntryPrice != 46000 || p.Leverage != 10 ||
		p.UnrealizedPnl != -4.5 || p.LiquidationPrice != 52000 || p.MarginMode != banexg.MarginCross || !p.Hedged || p.TimeStamp != 1700000001000 {
		t.Fatalf("position: %+v", p)
	}
	if _, err := exg.FetchPositions([]string{"BTC/USDT"}, nil); err == nil {
		t.Fatalf("spot symbol has no positions")
	}
}

func TestLeverageBracketsAndMaintMargin(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `[{"level":"1","startUnit":"0","endUnit":"50000","leverage":"125","keepMarginRate":"0.004"},{"level":"2","startUnit":"50000","endUnit":"500000","leverage":"100","keepMarginRate":"0.005"},{"level":"3","startUnit":"500000","endUnit":"1000000","leverage":"50","keepMarginRate":"0.01"}]`), MethodMixGetPositionLever)
	seedMarkets(exg)
	checks := map[float64]float64{10000: 40, 50000: 200 - 0, 100000: 100000*0.005 - 50, 800000: 800000*0.01 - 2550}
	for cost, want := range checks {
		got, err := exg.CalcMaintMargin("BTC/USDT:USDT", cost)
		if err != nil || got < want-1e-6 || got > want+1e-6 {
			// tier boundary 50000 belongs to tier 1 (cost <= capacity) -> 0.004*50000 = 200
			t.Fatalf("maint margin(%v)=%v err=%v want %v", cost, got, err, want)
		}
	}
	if len(c.reqs) != 1 {
		t.Fatalf("tiers must be cached, requests=%d", len(c.reqs))
	}
	expectBody(t, c.last(), map[string]string{"symbol": "BTCUSDT", "productType": "usdt-futures"})
	if _, err := exg.CalcMaintMargin("BTC/USDT", 1000); err == nil {
		t.Fatalf("spot has no brackets")
	}
}

func TestSetLeverage(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"symbol":"BTCUSDT","marginCoin":"USDT","longLeverage":"20","shortLeverage":"20","crossMarginLeverage":"20","marginMode":"crossed"}`), MethodMixPostSetLeverage)
	seedMarkets(exg)
	res, err := exg.SetLeverage(20, "BTC/USDT:USDT", map[string]interface{}{banexg.ParamPositionSide: "long"})
	if err != nil || res["longLeverage"] == nil {
		t.Fatalf("set leverage: %v %v", err, res)
	}
	expectBody(t, c.last(), map[string]string{"symbol": "BTCUSDT", "productType": "usdt-futures", "marginCoin": "USDT", "leverage": "20", "holdSide": "long"})
	if _, err := exg.SetLeverage(0, "BTC/USDT:USDT", nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("zero leverage: %v", err)
	}
	if _, err := exg.SetLeverage(5, "BTC/USDT", nil); err == nil {
		t.Fatalf("spot leverage must fail")
	}
}

func TestFetchIncomeHistory(t *testing.T) {
	var c captured
	exg := newMockBitget(t, orderServer(t, &c, `{"bills":[{"billId":"2","symbol":"BTCUSDT","amount":"-0.12","fee":"0","feeByCoupon":"","businessType":"contract_settle_fee","coin":"USDT","balance":"100","cTime":"1700000002000"},{"billId":"1","symbol":"BTCUSDT","amount":"3.5","businessType":"close_long","coin":"USDT","cTime":"1700000001000"}],"endId":"1"}`), MethodMixGetAccountBill)
	seedMarkets(exg)
	incs, err := exg.FetchIncomeHistory("", "BTC/USDT:USDT", 1700000000000, 10, nil)
	if err != nil || len(incs) != 2 {
		t.Fatalf("income: %v %+v", err, incs)
	}
	var funding, pnl *banexg.Income
	for _, in := range incs {
		if in.Income == -0.12 {
			funding = in
		} else {
			pnl = in
		}
	}
	if funding == nil || funding.Symbol != "BTC/USDT:USDT" || funding.Asset != "USDT" || funding.Time != 1700000002000 || funding.IncomeType != "contract_settle_fee" {
		t.Fatalf("funding income: %+v", funding)
	}
	if pnl == nil || pnl.Income != 3.5 || pnl.IncomeType != "close_long" {
		t.Fatalf("pnl income: %+v", pnl)
	}
	expectBody(t, c.last(), map[string]string{"productType": "usdt-futures", "startTime": "1700000000000"})
}
