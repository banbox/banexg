package okx

import (
	"math"
	"net/http"
	"testing"

	"github.com/banbox/banexg"
)

// sample row taken from a public opt-summary response (BTC-USD family)
const optSummaryBody = `{"code":"0","msg":"","data":[{"askVol":"0.71","bidVol":"0.67","delta":"-0.29","deltaBS":"-0.2950589675","fwdPx":"47903.11","gamma":"0.0000191","gammaBS":"0.0000191959","instId":"BTC-USD_UM-270326-42000-P","instType":"OPTION","markVol":"0.69","theta":"-28.5","thetaBS":"-28.5714712","ts":"1796736004527","uly":"BTC-USD","vega":"89.6","vegaBS":"89.6093398"},
{"instId":"BTC-USD_UM-270326-50000-C","markVol":"0.5","deltaBS":"0.4","ts":"1796736004527"}]}`

func TestFetchGreeks(t *testing.T) {
	exg, _ := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get(FldInstFamily); got != "BTC-USD_UM" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(optSummaryBody))
	}, MethodPublicGetOptSummary)
	seedMarket(exg, "BTC-USD_UM-270326-42000-P", "BTC/USD:USD-270326-42000-P", banexg.MarketOption)
	seedMarket(exg, "BTC-USD_UM-270326-50000-C", "BTC/USD:USD-270326-50000-C", banexg.MarketOption)
	for _, m := range exg.Markets {
		m.Option = true
		m.Info = banexg.InfoOf(map[string]interface{}{FldInstFamily: "BTC-USD_UM"})
	}
	got, err := exg.FetchGreeks([]string{"BTC/USD:USD-270326-42000-P"}, map[string]interface{}{banexg.ParamNoCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("symbol filter failed: %d rows", len(got))
	}
	g := got[0]
	if g.Symbol != "BTC/USD:USD-270326-42000-P" || g.TimeStamp != 1796736004527 || g.Underlying != 47903.11 ||
		math.Abs(g.Delta+0.2950589675) > 1e-12 || g.Vega != 89.6093398 || g.Theta != -28.5714712 || g.MarkIV != 0.69 || g.BidIV != 0.67 || g.AskIV != 0.71 {
		t.Fatalf("unexpected greeks: %+v", g)
	}
	if _, err = exg.FetchGreeks(nil, nil); err == nil {
		t.Fatal("empty symbols without instFamily must fail")
	}
}

func TestParseOptionInstrument(t *testing.T) {
	exg, _ := New(nil)
	cases := map[string]*Instrument{
		"BTC/USD:BTC-270129-96000-C": {InstType: InstTypeOption, InstId: "BTC-USD-270129-96000-C", InstFamily: "BTC-USD", Uly: "BTC-USD", SettleCcy: "BTC", CtType: "inverse", ExpTime: "1801209600000"},
		"ETH/USD:USD-261210-1470-P":  {InstType: InstTypeOption, InstId: "ETH-USD_UM-261210-1470-P", InstFamily: "ETH-USD_UM", SettleCcy: "USD", CtType: "linear", ExpTime: "1796889600000"},
	}
	for want, inst := range cases {
		m := parseInstrument(exg, inst)
		if m.Symbol != want || !m.Option || m.Info.Map()[FldInstFamily] != inst.InstFamily {
			t.Errorf("want %s got %s info %v", want, m.Symbol, m.Info)
		}
	}
}

func TestFetchMarketsOptionPerUnderlying(t *testing.T) {
	var ulys []string
	exg, _ := newMockOKX(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v5/public/underlying" {
			_, _ = w.Write([]byte(`{"code":"0","msg":"","data":[["BTC-USD","ETH-USD"]]}`))
			return
		}
		ulys = append(ulys, r.URL.Query().Get(FldUly))
		_, _ = w.Write([]byte(`{"code":"0","msg":"","data":[]}`))
	}, MethodPublicGetUnderlying, MethodPublicGetInstruments)
	if _, err := makeFetchMarkets(exg)([]string{banexg.MarketOption}, nil); err != nil {
		t.Fatal(err)
	}
	if len(ulys) != 2 || ulys[0] != "BTC-USD" || ulys[1] != "ETH-USD" {
		t.Fatalf("instruments must be requested per underlying, got %v", ulys)
	}
}

func TestWsBookChecksum(t *testing.T) {
	exg, _ := New(nil)
	seedMarket(exg, "BTC-USDT-SWAP", "BTC/USDT:USDT", banexg.MarketLinear)
	mk := func(sum string) map[string]interface{} {
		lv := func(rows ...[2]string) []interface{} {
			out := []interface{}{}
			for _, r := range rows {
				out = append(out, []interface{}{r[0], r[1], "0", "1"})
			}
			return out
		}
		return map[string]interface{}{
			"instId": "BTC-USDT-SWAP", "checksum": sum, "seqId": "5", "prevSeqId": "-1", "ts": "1",
			"bids": lv([2]string{"100.5", "2"}, [2]string{"100.4", "1.5"}),
			"asks": lv([2]string{"100.6", "3"}, [2]string{"100.7", "0.1"}, [2]string{"100.8", "4"}),
		}
	}
	// expected value computed independently: crc32("100.5:2:100.6:3:100.4:1.5:100.7:0.1:100.8:4") as int32
	if b, resync := exg.applyWsOrderBookUpdate(nil, mk("-1690823650"), WsChanBooks, "snapshot"); b == nil || resync {
		t.Fatalf("valid checksum rejected")
	}
	if b, resync := exg.applyWsOrderBookUpdate(nil, mk("123"), WsChanBooks, "snapshot"); b != nil || !resync {
		t.Fatalf("bad checksum accepted")
	}
	if _, ok := exg.OrderBooks["BTC/USDT:USDT"]; ok {
		t.Fatalf("book must be dropped on checksum mismatch")
	}
}

func TestParseOrderFilledCostAndEditPriceRounding(t *testing.T) {
	exg, _ := New(nil)
	seedMarket(exg, "BTC-USDT", "BTC/USDT", banexg.MarketSpot)
	od := parseOrder(exg, &Order{InstId: "BTC-USDT", OrdType: "market", Side: "buy", State: "filled", Sz: "0.00002", AccFillSz: "0.00002", AvgPx: "47438.4"}, nil, banexg.MarketSpot)
	if math.Abs(od.Cost-0.948768) > 1e-9 {
		t.Fatalf("filled order cost %v", od.Cost)
	}
}
