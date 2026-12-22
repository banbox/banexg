package htx

import (
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

const invSym = "BTC/USD:BTC"

func invExchange(t *testing.T, extra map[string]string) (*HTX, *[]recorded) {
	t.Helper()
	routes := map[string]string{"GET /swap-api/v1/swap_contract_info": banexgtest.Fixture(t, "inv_contracts.json")}
	for k, v := range extra {
		routes[k] = v
	}
	return stubServerOpts(t, routes, map[string]interface{}{banexg.OptCareMarkets: []string{banexg.MarketSpot, banexg.MarketInverse}})
}

func TestInverseMarkets(t *testing.T) {
	exg, _ := invExchange(t, nil)
	m, err := exg.GetMarket(invSym)
	if err != nil || m.ID != "BTC-USD" || !m.Inverse || m.Linear || !m.Swap || m.Type != banexg.MarketInverse || m.Settle != "BTC" ||
		m.Quote != "USD" || m.ContractSize != 100 || m.Precision.Price != 0.1 || m.Precision.Amount != 1 || m.Limits.Amount.Min != 1 ||
		m.FeeSide != "base" || !m.Active || banexg.SizeMul(m) != 1 {
		t.Fatalf("inverse market %+v %v", m, err)
	}
	if eth, err := exg.GetMarket("ETH/USD:ETH"); err != nil || eth.ContractSize != 10 {
		t.Fatalf("eth %+v %v", eth, err)
	}
}

func TestInverseMarketData(t *testing.T) {
	exg, reqs := invExchange(t, map[string]string{
		"GET /v2/swap-ex/market/detail/batch_merged": banexgtest.Fixture(t, "inv_tickers.json"),
		"GET /swap-ex/market/history/kline":          banexgtest.Fixture(t, "inv_kline.json"),
		"GET /swap-ex/market/depth":                  banexgtest.Fixture(t, "inv_depth.json"),
		"GET /swap-api/v1/swap_batch_funding_rate":   banexgtest.Fixture(t, "inv_funding.json"),
	})
	tk, err := exg.FetchTicker(invSym, nil)
	if err != nil || tk.Symbol != invSym || tk.Bid <= 0 || tk.Ask <= tk.Bid || // batch_merged: amount is BTC, vol is USD (180.21 BTC -> 8544800 USD, 47416 USD/BTC)
		tk.BaseVolume != 180.2119613124656 || tk.QuoteVolume != 8544800 {
		t.Fatalf("ticker %+v %v", tk, err)
	}
	if r := lastReq(reqs, "GET", "/v2/swap-ex/market/detail/batch_merged"); !strings.Contains(r.Query, "contract_code=BTC-USD") || strings.Contains(r.Query, "business_type") {
		t.Fatalf("ticker query %s", r.Query)
	}
	ks, err := exg.FetchOHLCV(invSym, "1m", 0, 3, nil)
	if err != nil || len(ks) == 0 || ks[0].Volume <= 0 || ks[0].Quote/ks[0].Volume < ks[0].Low || ks[0].Quote/ks[0].Volume > ks[0].High*1.01 {
		t.Fatalf("klines %+v %v", ks, err)
	}
	book, err := exg.FetchOrderBook(invSym, 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if lvl := book.Asks.Price; len(lvl) == 0 {
		t.Fatal("empty book")
	}
	rates, err := exg.FetchFundingRates([]string{invSym}, nil)
	if err != nil || len(rates) != 1 || rates[0].Symbol != invSym || rates[0].FundingRate != 0.0001 {
		t.Fatalf("funding %+v %v", rates, err)
	}
}

func TestInverseOrders(t *testing.T) {
	exg, reqs := invExchange(t, map[string]string{
		"POST /swap-api/v1/swap_order":      `{"status":"ok","data":{"order_id":773131315209248768,"order_id_str":"773131315209248768","client_order_id":77},"ts":1}`,
		"POST /swap-api/v1/swap_cancel":     `{"status":"ok","data":{"errors":[],"successes":"773131315209248768"},"ts":1}`,
		"POST /swap-api/v1/swap_order_info": banexgtest.Fixture(t, "inv_order.json"),
		"POST /swap-api/v1/swap_openorders": banexgtest.Fixture(t, "inv_opens.json"),
	})
	if _, err := exg.CreateOrder(invSym, banexg.OdTypeLimit, banexg.OdSideBuy, 3, 46000, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("lever_rate is required: %v", err)
	}
	od, err := exg.CreateOrder(invSym, banexg.OdTypeLimit, banexg.OdSideSell, 3, 46000.04, map[string]interface{}{
		banexg.ParamLeverage: 20, banexg.ParamReduceOnly: true, banexg.ParamClientOrderId: "77", banexg.ParamPostOnly: true})
	if err != nil || od.ID != "773131315209248768" || od.Price != 46000 {
		t.Fatalf("create %+v %v", od, err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/swap-api/v1/swap_order"), `"contract_code":"BTC-USD"`, `"direction":"sell"`, `"offset":"close"`,
		`"lever_rate":20`, `"order_price_type":"post_only"`, `"volume":"3"`, `"price":"46000"`, `"client_order_id":"77"`)
	if _, err = exg.CreateOrder(invSym, banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, map[string]interface{}{banexg.ParamLeverage: 20}); err != nil {
		t.Fatal(err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/swap-api/v1/swap_order"), `"offset":"open"`, `"order_price_type":"opponent"`)
	if _, err = exg.CreateOrder(invSym, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 40000, map[string]interface{}{banexg.ParamLeverage: 20, banexg.ParamTriggerPrice: 41000.0}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("trigger orders are not supported for inverse: %v", err)
	}

	got, err := exg.FetchOrder(invSym, "773131315209248768", nil)
	if err != nil || got.Status != banexg.OdStatusPartFilled || got.Side != "sell" || got.PositionSide != banexg.PosSideLong || !got.ReduceOnly ||
		got.Amount != 3 || got.Filled != 2 || got.Remaining != 1 || got.Average != 46010.5 || got.Cost != 200 || got.ClientOrderID != "77" ||
		got.Type != banexg.OdTypeLimit || got.Fee == nil || got.Fee.Currency != "BTC" || got.Timestamp != 1604370469629 {
		t.Fatalf("order %+v %v", got, err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/swap-api/v1/swap_order_info"), `"order_id":"773131315209248768"`, `"contract_code":"BTC-USD"`)
	opens, err := exg.FetchOpenOrders(invSym, 0, 0, nil)
	if err != nil || len(opens) != 1 || opens[0].Status != banexg.OdStatusOpen || !opens[0].PostOnly || opens[0].PositionSide != banexg.PosSideLong ||
		opens[0].Side != "buy" || opens[0].Cost != 0 {
		t.Fatalf("open orders %+v %v", opens, err)
	}
	if _, err = exg.CancelOrder("773131315209248768", invSym, nil); err != nil {
		t.Fatal(err)
	}
	bodyHas(t, lastReq(reqs, "POST", "/swap-api/v1/swap_cancel"), `"order_id":"773131315209248768"`)
	if _, err = exg.FetchBalance(map[string]interface{}{banexg.ParamMarket: banexg.MarketInverse}); err == nil || err.Code != errs.CodeUnsupportMarket {
		t.Fatalf("inverse balance must say it is not implemented: %v", err)
	}
}

func TestInverseFillCost(t *testing.T) {
	exg, _ := invExchange(t, nil)
	m, _ := exg.GetMarket(invSym)
	if c := banexg.FillCost(m, 3, 46000); c != 300 {
		t.Fatalf("cost %v", c)
	}
}
