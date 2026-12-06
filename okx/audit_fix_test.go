package okx

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
)

// captureOrderBody mocks trade/order and returns a func yielding the last posted JSON body.
func captureOrderBody(t *testing.T) (*OKX, func() map[string]interface{}) {
	var body map[string]interface{}
	exg, _ := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = map[string]interface{}{}
		_ = json.Unmarshal(raw, &body)
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[{"ordId":"1","clOrdId":"","sCode":"0","sMsg":""}]}`)
	}, MethodTradePostOrder)
	return exg, func() map[string]interface{} { return body }
}

func TestSpotMarketOrderSetsBaseTgtCcy(t *testing.T) {
	exg, last := captureOrderBody(t)
	seedMarket(exg, "BTC-USDT", "BTC/USDT", banexg.MarketSpot)
	m := exg.Markets["BTC/USDT"]
	m.Spot = true
	m.Precision = &banexg.Precision{Amount: 0.0001, ModeAmount: banexg.PrecModeTickSize, Price: 0.1, ModePrice: banexg.PrecModeTickSize}
	_, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeMarket, banexg.OdSideBuy, 0.01, 0, map[string]interface{}{banexg.ParamNoCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if last()[FldTgtCcy] != TgtCcyBase || last()[FldSz] != "0.01" {
		t.Fatalf("spot market buy by base amount must set tgtCcy=base_ccy: %v", last())
	}
}

func TestCreateOrderContractsNoFloatTruncation(t *testing.T) {
	exg, last := captureOrderBody(t)
	seedMarket(exg, "ETH-USDT-SWAP", "ETH/USDT:USDT", banexg.MarketLinear)
	m := exg.Markets["ETH/USDT:USDT"]
	m.Contract, m.Swap, m.ContractSize = true, true, 0.1
	m.Precision = &banexg.Precision{Amount: 1, ModeAmount: banexg.PrecModeTickSize, Price: 0.01, ModePrice: banexg.PrecModeTickSize}
	_, err := exg.CreateOrder("ETH/USDT:USDT", banexg.OdTypeMarket, banexg.OdSideBuy, 0.3, 0, map[string]interface{}{banexg.ParamNoCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if last()[FldSz] != "3" {
		t.Fatalf("0.3 coin at ctVal 0.1 must be 3 contracts: %v", last())
	}
}

func TestOKXBarsUseUTCForDailyAndAbove(t *testing.T) {
	exg, _ := New(nil)
	for tf, want := range map[string]string{"1h": "1H", "4h": "4H", "6h": "6Hutc", "1d": "1Dutc", "1w": "1Wutc", "1M": "1Mutc"} {
		if got := exg.GetTimeFrame(tf); got != want {
			t.Fatalf("%s: got %s want %s", tf, got, want)
		}
		if back := exg.timeFrameFromBar(want); back != tf {
			t.Fatalf("%s: round trip got %s", want, back)
		}
	}
}

func TestCandleVolumeUsesBaseForContracts(t *testing.T) {
	rows := [][]string{{"1678928760000", "1", "2", "0.5", "1.5", "628", "2.5819", "62800", "1"}}
	if v := parseOHLCV(rows, true)[0].Volume; v != 2.5819 {
		t.Fatalf("contract volume must be base volume, got %v", v)
	}
	if v := parseOHLCV(rows, false)[0].Volume; v != 628 {
		t.Fatalf("spot volume is column 5, got %v", v)
	}
	item := map[string]interface{}{"0": "1", "1": "1", "2": "2", "3": "0.5", "4": "1.5", "5": "628", "6": "2.5819", "7": "62800"}
	if v := parseWsCandleItem(item, true).Volume; v != 2.5819 {
		t.Fatalf("ws contract volume: %v", v)
	}
}

func TestFetchOHLCVUntilOnlyOldUsesHistory(t *testing.T) {
	var paths []string
	exg, _ := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[]}`)
	}, MethodMarketGetCandles, MethodMarketGetHistoryCandles)
	seedMarket(exg, "BTC-USDT", "BTC/USDT", banexg.MarketSpot)
	until := time.Now().Add(-72 * time.Hour).UnixMilli()
	if _, err := exg.FetchOHLCV("BTC/USDT", "1m", 0, 10, map[string]interface{}{banexg.ParamUntil: until, banexg.ParamNoCache: true}); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || !strings.HasSuffix(paths[0], "/market/history-candles") {
		t.Fatalf("old until-only window must use history-candles: %v", paths)
	}
}

func TestFundingRateHistoryPrefersRealizedRate(t *testing.T) {
	exg, _ := New(nil)
	res := parseFundingRateHistory(exg, &FundingRateHistory{InstId: "X", FundingRate: "0.0001", RealizedRate: "0.00009", FundingTime: "1"}, nil)
	if res.FundingRate != 0.00009 {
		t.Fatalf("got %v", res.FundingRate)
	}
}

func TestWsUnsubscribeDoesNotNeedNewConn(t *testing.T) {
	exg, _ := New(nil)
	client := &banexg.WsClient{}
	// UpdateSubs hands back no connection for an unsubscribe, which used to fail every unsubscribe
	// (and the order book resubscribe built on it)
	err := exg.writeWsArgs(client, 0, false, []string{"books:BTC-USDT"}, []map[string]interface{}{{FldChannel: "books", FldInstId: "BTC-USDT"}})
	if err != nil {
		t.Fatalf("unsubscribe of an unknown key must be a no-op: %v", err)
	}
}

func TestCalcMaintMarginNonMonotonicTiers(t *testing.T) {
	exg, _ := New(nil)
	seedMarket(exg, "BTC-USDT-SWAP", "BTC/USDT:USDT", banexg.MarketLinear)
	exg.LeverageBrackets = buildLeverageBrackets([]PositionTier{
		{InstFamily: "BTC-USDT", Tier: "1", MinSz: "0", MaxSz: "100", Mmr: "0.01", MaxLever: "10"},
		{InstFamily: "BTC-USDT", Tier: "2", MinSz: "100", MaxSz: "200", Mmr: "0.05", MaxLever: "5"},
	})
	got, err := exg.CalcMaintMargin("BTC/USDT:USDT", 150)
	if err != nil || got != 7.5 {
		t.Fatalf("tier rate applies to the whole position: got %v err %v", got, err)
	}
}

func inverseSwapMarket(exg *OKX) *banexg.Market {
	seedMarket(exg, "BTC-USD-SWAP", "BTC/USD:BTC", banexg.MarketInverse)
	m := exg.Markets["BTC/USD:BTC"]
	m.Contract, m.Swap, m.Inverse, m.ContractSize = true, true, true, 100
	return m
}

func TestInverseContractNotionalCostAndAmount(t *testing.T) {
	exg, _ := New(nil)
	m := inverseSwapMarket(exg)
	if got := coinsToContracts(m, 5); got != 5 {
		t.Fatalf("inverse amount stays in contracts: %v", got)
	}
	if got := contractCost(m, 50000, 5); got != 500 {
		t.Fatalf("inverse cost = contracts*ctVal quote: %v", got)
	}
	// linear unchanged
	lin := &banexg.Market{Contract: true, ContractSize: 0.1}
	if coinsToContracts(lin, 0.3) != 3 || contractCost(lin, 10, 0.3) != 3 {
		t.Fatalf("linear conversion changed")
	}
	ord := &Order{InstType: "SWAP", InstId: "BTC-USD-SWAP", OrdId: "1", Sz: "5", AccFillSz: "2", State: "partially_filled", OrdType: "limit", Side: "buy"}
	got := parseOrder(exg, ord, nil, banexg.MarketInverse)
	if got.Amount != 5 || got.Filled != 2 {
		t.Fatalf("inverse order amounts must stay contracts: %+v", got)
	}
	wsPos := map[string]interface{}{"instId": "BTC-USD-SWAP", "instType": "SWAP", "pos": "5", "avgPx": "50000", "mgnMode": "cross", "posSide": "net"}
	if pos := parseWsFullPosition(exg, wsPos); pos == nil || pos.Notional != 500 {
		t.Fatalf("inverse ws position notional: %+v", pos)
	}
	if pos := parsePosition(exg, &Position{InstType: "SWAP", InstId: "BTC-USD-SWAP", Pos: "5", AvgPx: "50000", MgnMode: "cross", PosSide: "net"}, nil); pos == nil || pos.Notional != 500 {
		t.Fatalf("inverse position notional: %+v", pos)
	}
	tr := parseWsTradeItem(exg, map[string]interface{}{"instId": "BTC-USD-SWAP", "px": "50000", "sz": "5"})
	if tr.Cost != 500 {
		t.Fatalf("inverse trade cost: %v", tr.Cost)
	}
}

func TestParseTickerDerivativeVolumes(t *testing.T) {
	exg, _ := New(nil)
	seedMarket(exg, "BTC-USDT-SWAP", "BTC/USDT:USDT", banexg.MarketLinear)
	tk := parseTicker(exg, &Ticker{InstId: "BTC-USDT-SWAP", Last: "10", Vol24h: "500", VolCcy24h: "5"}, nil, banexg.MarketLinear)
	if tk.BaseVolume != 5 || tk.QuoteVolume != 50 {
		t.Fatalf("linear: base %v quote %v", tk.BaseVolume, tk.QuoteVolume)
	}
	inverseSwapMarket(exg)
	tk = parseTicker(exg, &Ticker{InstId: "BTC-USD-SWAP", Last: "50000", Vol24h: "10", VolCcy24h: "2"}, nil, banexg.MarketInverse)
	if tk.BaseVolume != 2 || tk.QuoteVolume != 1000 {
		t.Fatalf("inverse: base %v quote %v", tk.BaseVolume, tk.QuoteVolume)
	}
}

func TestFetchCurrentLeverageUsesConfiguredMarginMode(t *testing.T) {
	var mode string
	exg, _ := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
		mode = r.URL.Query().Get(FldMgnMode)
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[{"instId":"BTC-USDT-SWAP","mgnMode":"isolated","posSide":"net","lever":"7"}]}`)
	}, MethodAccountGetLeverageInfo)
	seedMarket(exg, "BTC-USDT-SWAP", "BTC/USDT:USDT", banexg.MarketLinear)
	m := exg.Markets["BTC/USDT:USDT"]
	if _, err := exg.fetchCurrentLeverage(m); err != nil || mode != banexg.MarginCross {
		t.Fatalf("default is cross: %q %v", mode, err)
	}
	exg.marginModes = map[string]string{exg.marginModeKey(nil, m.Symbol): banexg.MarginIsolated}
	lev, err := exg.fetchCurrentLeverage(m)
	if err != nil || mode != banexg.MarginIsolated || lev != 7 {
		t.Fatalf("configured mode must be queried: %q %v %v", mode, lev, err)
	}
}

func TestParseOrderQuoteTgtCcy(t *testing.T) {
	exg, _ := New(nil)
	seedMarket(exg, "BTC-USDT", "BTC/USDT", banexg.MarketSpot)
	ord := &Order{InstType: "SPOT", InstId: "BTC-USDT", OrdId: "1", Sz: "100", TgtCcy: TgtCcyQuote, AccFillSz: "0.002", State: "filled", OrdType: "market", Side: "buy"}
	got := parseOrder(exg, ord, nil, banexg.MarketSpot)
	if got.Cost != 100 || got.Amount != 0.002 || got.Remaining != 0 {
		t.Fatalf("sz is a cost under quote_ccy: %+v", got)
	}
	ord.State, ord.AccFillSz = "live", "0"
	got = parseOrder(exg, ord, nil, banexg.MarketSpot)
	if got.Cost != 100 || got.Amount != 0 {
		t.Fatalf("unfilled quote order: %+v", got)
	}
}

func TestWsFillDedupKeyedByTradeID(t *testing.T) {
	exg, _ := New(nil)
	seedMarket(exg, "BTC-USDT", "BTC/USDT", banexg.MarketSpot)
	client := &banexg.WsClient{}
	out := banexg.GetWsOutChan(exg.Exchange, client.Prefix("mytrades"), func(cap int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, cap) }, nil)
	part := map[string]interface{}{"instId": "BTC-USDT", "ordId": "1", "tradeId": "t1", "fillSz": "1", "fillPx": "10", "accFillSz": "1", "state": "partially_filled", "side": "buy", "ordType": "limit"}
	cancel := map[string]interface{}{"instId": "BTC-USDT", "ordId": "1", "tradeId": "t1", "fillSz": "1", "fillPx": "10", "accFillSz": "1", "state": "canceled", "side": "buy", "ordType": "limit"}
	exg.handleWsOrders(client, map[string]interface{}{"data": []interface{}{part, cancel, cancel}}, map[string]interface{}{"instType": "SPOT"})
	if len(out) != 2 {
		t.Fatalf("expected fill + one cancel notice, got %d", len(out))
	}
	first, second := <-out, <-out
	if first.Amount != 1 || second.Amount != 0 || second.State != banexg.OdStatusCanceled {
		t.Fatalf("cancel must not double count the fill: %+v %+v", first, second)
	}
}
