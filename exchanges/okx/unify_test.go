package okx

import (
	"testing"

	"github.com/banbox/banexg"
)

func linearSwapMarket(exg *OKX) *banexg.Market {
	seedMarket(exg, "ETH-USDT-SWAP", "ETH/USDT:USDT", banexg.MarketLinear)
	m := exg.Markets["ETH/USDT:USDT"]
	m.Contract, m.Swap, m.Linear, m.ContractSize = true, true, true, 0.1
	return m
}

func TestPosSideMapping(t *testing.T) {
	if posSideOut("net") != banexg.PosSideBoth || posSideOut("LONG") != "long" || posSideOut("") != "" {
		t.Fatal("posSideOut")
	}
	if posSideReq(banexg.PosSideBoth) != "net" || posSideReq("") != "net" || posSideReq("Short") != "short" {
		t.Fatal("posSideReq")
	}
}

func TestParsePositionNetAndHedged(t *testing.T) {
	exg, _ := New(nil)
	linearSwapMarket(exg)
	net := parsePosition(exg, &Position{InstType: "SWAP", InstId: "ETH-USDT-SWAP", Pos: "-30", AvgPx: "2000", PosSide: "net"}, nil)
	if net.Side != banexg.PosSideShort || net.Hedged || net.Contracts != 3 {
		t.Fatalf("net position must have side from sign, coin contracts: %+v", net)
	}
	hedged := parsePosition(exg, &Position{InstType: "SWAP", InstId: "ETH-USDT-SWAP", Pos: "20", AvgPx: "2000", PosSide: "long"}, nil)
	if hedged.Side != banexg.PosSideLong || !hedged.Hedged || hedged.Contracts != 2 {
		t.Fatalf("hedged position: %+v", hedged)
	}
	ws := parseWsFullPosition(exg, map[string]interface{}{"instId": "ETH-USDT-SWAP", "instType": "SWAP", "pos": "-30", "avgPx": "2000", "posSide": "net"})
	if ws.Side != banexg.PosSideShort || ws.Hedged || ws.Contracts != 3 || ws.Notional != 6000 {
		t.Fatalf("ws position: %+v", ws)
	}
}

func TestParseOrderNetModeAndFeeSign(t *testing.T) {
	exg, _ := New(nil)
	linearSwapMarket(exg)
	ord := &Order{InstType: "SWAP", InstId: "ETH-USDT-SWAP", OrdId: "1", Sz: "30", AccFillSz: "20", AvgPx: "2000", PosSide: "net", Fee: "-0.5", FeeCcy: "USDT", State: "partially_filled", OrdType: "limit", Side: "buy"}
	got := parseOrder(exg, ord, nil, banexg.MarketLinear)
	if got.PositionSide != banexg.PosSideBoth || got.Amount != 3 || got.Filled != 2 || got.Cost != 4000 || got.Fee.Cost != 0.5 {
		t.Fatalf("net order: %+v fee=%+v", got, got.Fee)
	}
	ord.Fee = "0.2" // maker rebate
	if got = parseOrder(exg, ord, nil, banexg.MarketLinear); got.Fee.Cost != -0.2 {
		t.Fatalf("rebate must be negative: %+v", got.Fee)
	}
	tr := parseWsMyTrade(exg, map[string]interface{}{"instId": "ETH-USDT-SWAP", "instType": "SWAP", "ordId": "1", "tradeId": "t", "fillSz": "10", "fillPx": "2000", "accFillSz": "10", "fillFee": "-0.4", "fillFeeCcy": "USDT", "posSide": "net", "state": "filled", "side": "buy", "ordType": "limit"}, "")
	if tr.PosSide != banexg.PosSideBoth || tr.Amount != 1 || tr.Fee.Cost != 0.4 {
		t.Fatalf("ws trade: %+v fee=%+v", tr, tr.Fee)
	}
}

func TestBookTradeTickerBaseUnits(t *testing.T) {
	exg, _ := New(nil)
	m := linearSwapMarket(exg)
	ob := parseOrderBook(m, &OrderBook{Asks: [][]string{{"2001", "30", "0", "1"}}, Bids: [][]string{{"2000", "3", "0", "1"}}, Ts: "1"}, 5)
	if _, sz := ob.Asks.Level(0); sz != 3 {
		t.Fatalf("book size must be base units: %v", sz)
	}
	if _, sz := ob.Bids.Level(0); sz != 0.3 {
		t.Fatalf("book size must be base units: %v", sz)
	}
	lv := parseWsBookSide([]map[string]interface{}{{"0": "2000", "1": "3"}}, m)
	if lv[0][1] != 0.3 {
		t.Fatalf("ws book size: %v", lv)
	}
	tr := parseWsTradeItem(exg, map[string]interface{}{"instId": "ETH-USDT-SWAP", "px": "2000", "sz": "30"})
	if tr.Amount != 3 || tr.Cost != 6000 {
		t.Fatalf("ws trade: %+v", tr)
	}
	tk := parseTicker(exg, &Ticker{InstId: "ETH-USDT-SWAP", Last: "2100", Open24h: "2000", BidSz: "30", AskSz: "10", Vol24h: "500", VolCcy24h: "50"}, nil, banexg.MarketLinear)
	if tk.PreviousClose != 2000 || tk.Open != 2000 || tk.Change != 100 || tk.Percentage != 5 || tk.BidVolume != 3 || tk.AskVolume != 1 || tk.BaseVolume != 50 {
		t.Fatalf("ticker: %+v", tk)
	}
}
