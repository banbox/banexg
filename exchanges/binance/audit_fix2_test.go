package binance

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestParseBnbOHLCVInverseQuote(t *testing.T) {
	rsp := &banexg.HttpRes{Content: `[[1700000000000,"1","2","0.5","1.5","300",1700000059999,"0.0123",10,"100","0.004","0"]]`}
	bars, err := parseBnbOHLCV(rsp, 7, 10, 5, 100)
	if err != nil || len(bars) != 1 {
		t.Fatalf("parse failed: %v", err)
	}
	if bars[0].Volume != 0.0123 || bars[0].BuyVolume != 0.004 || bars[0].Quote != 30000 {
		t.Fatalf("unexpected bar: %+v", bars[0])
	}
}

func TestCreateOrderHedgeModeDropsReduceOnly(t *testing.T) {
	var form url.Values
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.Form
		_, _ = w.Write([]byte(completeOrderJSON("0", "0")))
	})
	market := e.Markets["BTC/USDT:USDT"]
	market.Precision = &banexg.Precision{Price: 0.1, Amount: 0.001, ModePrice: banexg.PrecModeTickSize, ModeAmount: banexg.PrecModeTickSize}
	market.Contract = true
	market.Info = banexg.InfoOf(map[string]interface{}{"orderTypes": []interface{}{"LIMIT", "MARKET"}})
	args := map[string]interface{}{banexg.ParamReduceOnly: true, "positionSide": "LONG", banexg.ParamRetry: 1}
	if _, err := e.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, banexg.OdSideSell, 1, 100, args); err != nil {
		t.Fatal(err)
	}
	if form.Get("positionSide") != "LONG" || form.Has("reduceOnly") {
		t.Fatalf("hedge mode must not send reduceOnly: %v", form)
	}
	args = map[string]interface{}{banexg.ParamReduceOnly: true, banexg.ParamRetry: 1}
	if _, err := e.CreateOrder("BTC/USDT:USDT", banexg.OdTypeLimit, banexg.OdSideSell, 1, 100, args); err != nil {
		t.Fatal(err)
	}
	if !form.Has("reduceOnly") {
		t.Fatalf("one-way mode should keep reduceOnly: %v", form)
	}
}

func TestSetLeverageDecodeFailureReturnsError(t *testing.T) {
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	})
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic: %v", r)
		}
	}()
	_, err := e.SetLeverage(5, "BTC/USDT:USDT", nil)
	if err == nil || err.Code != errs.CodeUnmarshalFail || err.Unwrap() == nil {
		t.Fatalf("expected decode error with cause, got %v", err)
	}
}

func TestFutureAssetFreeUsesAvailableBalance(t *testing.T) {
	id := func(s string) string { return s }
	a := &FutureAsset{Asset: "USDT", WalletBalance: "100", MaintMargin: "10", InitialMargin: "20", MarginBalance: "95", AvailableBalance: "70"}
	if got := a.ToStdAsset(id); got.Free != 70 || got.Used != 25 || got.Total != 95 || got.Margin != 20 {
		t.Fatalf("unexpected asset: %+v", got)
	}
	a.AvailableBalance = ""
	if got := a.ToStdAsset(id); got.Free != 75 || got.Used != 20 {
		t.Fatalf("fallback should be margin balance minus initial margin, got %+v", got)
	}
}

func TestAlgoOrderStatusMapping(t *testing.T) {
	mapSym := func(s string) string { return s }
	cases := []struct {
		o    AlgoOrder
		want string
	}{
		{AlgoOrder{AlgoStatus: "TRIGGERING"}, banexg.OdStatusOpen},
		{AlgoOrder{AlgoStatus: "TRIGGERED", ActualOrderId: "9"}, banexg.OdStatusOpen},
		{AlgoOrder{AlgoStatus: "FINISHED", ActualOrderId: "9", ActualPrice: "100"}, banexg.OdStatusFilled},
		{AlgoOrder{AlgoStatus: "FINISHED", ActualOrderId: "9", ActualPrice: "0"}, banexg.OdStatusCanceled},
		{AlgoOrder{AlgoStatus: "FINISHED"}, banexg.OdStatusCanceled},
		{AlgoOrder{AlgoStatus: "NEW"}, banexg.OdStatusOpen},
	}
	for _, c := range cases {
		if got := c.o.ToStdOrder(mapSym, nil).Status; got != c.want {
			t.Fatalf("%s/%s/%s expected %s got %s", c.o.AlgoStatus, c.o.ActualOrderId, c.o.ActualPrice, c.want, got)
		}
	}
}

// Buffered diff events are replayed on the REST snapshot per Binance futures rules:
// drop u < lastUpdateId, first event U <= lastUpdateId <= u, then pu == previous u.
func TestApplyOdBookSnapshotReplaysBufferedContractEvents(t *testing.T) {
	e := completeOrderExchange(t, func(w http.ResponseWriter, r *http.Request) {})
	sym := "BTC/USDT:USDT"
	ev := func(U, u, pu int, bid string) map[string]string {
		return map[string]string{"U": itoa(U), "u": itoa(u), "pu": itoa(pu), "a": "[]", "b": `[["` + bid + `","1"]]`}
	}
	e.OrderBooks[sym] = &banexg.OrderBook{Symbol: sym, Limit: 100, Asks: banexg.NewOdBookSide(false, 100, nil), Bids: banexg.NewOdBookSide(true, 100, nil),
		Cache: []map[string]string{ev(90, 99, 89, "1"), ev(95, 101, 99, "2"), ev(102, 104, 101, "3"), ev(110, 112, 109, "4")}}
	snap := &banexg.OrderBook{Symbol: sym, Nonce: 100, Asks: banexg.NewOdBookSide(false, 100, nil), Bids: banexg.NewOdBookSide(true, 100, nil)}
	if err := e.applyOdBookSnapshot(banexg.MarketLinear, sym, "k", snap); err != nil {
		t.Fatal(err)
	}
	book := e.OrderBooks[sym]
	if book.Nonce != 104 || len(book.Cache) != 0 {
		t.Fatalf("expected nonce 104 (gap event dropped) and cleared cache, got nonce=%d cache=%d", book.Nonce, len(book.Cache))
	}
}

func itoa(i int) string { return strconv.Itoa(i) }
