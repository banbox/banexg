package banexg

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/banbox/banexg/errs"
)

// The stock quantity convention: amounts are shares, the board lot is StockSpec.LotSize and, when nothing more
// specific is known, the minimum and increment of buy orders.
func TestBoardLotConvention(t *testing.T) {
	hk := &Market{Symbol: "0700.HK", ExgReal: "XHKG", Asset: AssetStock, Stock: &StockSpec{LotSize: 100},
		Precision: &Precision{Amount: 1, ModeAmount: PrecModeTickSize}}
	finishMarket(hk)
	if hk.BoardLot() != 100 || hk.Rules.MinBuyQty != 100 || hk.Rules.BuyQtyStep != 100 || hk.Rules.PriceLimit != TriNo {
		t.Fatalf("lot rules: %+v", hk.Rules)
	}
	finishMarket(hk) // idempotent (AddMarkets finishes again)
	if hk.Rules.MinBuyQty != 100 || hk.Rules.BuyQtyStep != 100 {
		t.Fatalf("second pass: %+v", hk.Rules)
	}
	if hk.CheckBoardLot(300) != nil || hk.CheckBoardLot(0) != nil {
		t.Fatal("whole lots must pass")
	}
	if err := hk.CheckBoardLot(150); err == nil || err.Code != errs.CodePrecisionViolation {
		t.Fatalf("150 shares of a 100 lot: %v", err)
	}
	// published exchange rules win over the broker's lot field: STAR is 200 + 1 whatever lot the venue reports
	star := &Market{ExgReal: "XSHG", Asset: AssetStock, Stock: &StockSpec{LotSize: 100, Board: BoardSTAR}}
	finishMarket(star)
	if star.Rules.MinBuyQty != 200 || star.Rules.BuyQtyStep != 1 {
		t.Fatalf("STAR: %+v", star.Rules)
	}
	// what the adapter says wins over both; a venue that takes any quantity gets no lot rule
	own := &Market{ExgReal: "XHKG", Asset: AssetStock, Stock: &StockSpec{LotSize: 500}, Rules: &TradeRules{MinBuyQty: 1000, BuyQtyStep: 500}}
	anyQty := &Market{Asset: AssetStock, Stock: &StockSpec{LotSize: 100}, Rules: &TradeRules{OddLot: OddLotAny}}
	finishMarket(own)
	finishMarket(anyQty)
	if own.Rules.MinBuyQty != 1000 || anyQty.Rules.MinBuyQty != 0 || anyQty.Rules.BuyQtyStep != 0 {
		t.Fatalf("own %+v any %+v", own.Rules, anyQty.Rules)
	}
	// no lot: nothing is added, every amount passes
	us := &Market{ExgReal: "XNAS", Asset: AssetStock, Stock: &StockSpec{LotSize: 1}}
	fut := &Market{ExgReal: "XCME", Asset: AssetFuture, Contract: true}
	finishMarket(us)
	finishMarket(fut)
	if us.Rules.MinBuyQty != 0 || us.CheckBoardLot(0.5) != nil || fut.BoardLot() != 1 || fut.CheckBoardLot(3) != nil {
		t.Fatalf("no lot: %+v", us.Rules)
	}
}

// Symbol-scoped loads (OptSymbols / ParamSymbols) bypass the market cache but not the neutral metadata.
func TestSymbolScopedLoadFinishesMarkets(t *testing.T) {
	e := &Exchange{ExgInfo: &ExgInfo{ID: "lotstub", Name: "lotstub"}, Options: map[string]interface{}{OptSymbols: []string{"0005.HK"}}}
	e.FetchMarkets = func(_ []string, _ map[string]interface{}) (MarketMap, *errs.Error) {
		return MarketMap{"0005.HK": {Symbol: "0005.HK", ID: "5", ExgReal: "XHKG", Asset: AssetStock, Spot: true, Type: MarketSpot,
			Stock: &StockSpec{LotSize: 400}, Precision: &Precision{Amount: 1, ModeAmount: PrecModeTickSize}}}, nil
	}
	markets, _, err := e.loadMarketsCached(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m := markets["0005.HK"]; m == nil || m.Rules == nil || m.Rules.BuyQtyStep != 400 || m.Rules.SettleDays == nil {
		t.Fatalf("not finished: %+v", m)
	}
}

type captureTransport struct{ query string }

func (c *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.query = req.URL.RawQuery
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: req}, nil
}

// Neutral hints never reach a venue that does not consume them.
func TestHintParamsAreNotSent(t *testing.T) {
	tr := &captureTransport{}
	var signed map[string]interface{}
	e := &Exchange{
		ExgInfo:         &ExgInfo{ReqHeaders: map[string]string{}},
		Apis:            map[string]*Entry{"test": {RawHost: "hint-stub", Url: "http://hint-stub/test", Method: http.MethodGet}},
		HttpClient:      &http.Client{Transport: tr},
		EnableRateLimit: BoolFalse,
		Sign: func(api *Entry, params map[string]interface{}) *HttpReq {
			signed = params
			return &HttpReq{Url: api.Url + "?keep=" + params["keep"].(string), Method: api.Method, Headers: make(http.Header)}
		},
	}
	params := map[string]interface{}{ParamQuoteOnly: true, ParamSettledCash: true, ParamUpdateSpeed: 1000, "keep": "1"}
	if res := e.RequestApiRetry(context.Background(), "test", params, 0); res.Error != nil {
		t.Fatal(res.Error)
	}
	if len(signed) != 1 || signed["keep"] != "1" || tr.query != "keep=1" {
		t.Fatalf("signed params %v, query %q", signed, tr.query)
	}
	if len(params) != 4 {
		t.Fatalf("the caller's map must not be changed: %v", params)
	}
}

// Active is derived from Status for every adapter: suspended and delisting markets are never Active.
func TestFinishMarketDerivesActive(t *testing.T) {
	for status, want := range map[string]bool{"": true, StatusCloseOnly: true, StatusRisk: true, StatusSuspended: false, StatusDelisting: false} {
		m := &Market{Symbol: "X", Active: true, Status: status}
		finishMarket(m)
		if m.Active != want {
			t.Errorf("status %q: Active=%v want %v", status, m.Active, want)
		}
	}
	off := &Market{Symbol: "Y"}
	finishMarket(off)
	if off.Active {
		t.Error("finishMarket must not activate a market")
	}
}
