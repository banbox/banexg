package okx

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// The instrument and ticker rows are public answers of 2026-12-23: one contract of this option is ctVal x ctMult =
// 0.01 BTC (vol24h 79747 contracts, volCcy24h 797.47 BTC).
func TestOptionAmountsInBaseUnits(t *testing.T) {
	exg, _ := New(nil)
	var inst Instrument
	raw := `{"ctMult":"0.01","ctType":"inverse","ctVal":"1","ctValCcy":"BTC","expTime":"1806048000000","instFamily":"BTC-USD","instId":"BTC-USD-270326-55000-C","instType":"OPTION","lotSz":"1","minSz":"1","optType":"C","settleCcy":"BTC","state":"live","stk":"55000","tickSz":"0.0001","uly":"BTC-USD"}`
	if err := utils.UnmarshalString(raw, &inst, utils.JsonNumDefault); err != nil {
		t.Fatal(err)
	}
	m := parseInstrument(exg, &inst)
	if m.ContractSize != 0.01 || m.Precision.Amount != 0.01 || m.Limits.Amount.Min != 0.01 || banexg.SizeMul(m) != 0.01 {
		t.Fatalf("market: size %v step %v min %v", m.ContractSize, m.Precision.Amount, m.Limits.Amount.Min)
	}
	exg.Markets = banexg.MarketMap{m.Symbol: m}
	exg.MarketsById = banexg.MarketArrMap{m.ID: {m}}
	if got, err := exg.contractSz(m, 0.259); err != nil || got != 25 {
		t.Fatalf("0.259 BTC is 25 contracts: %v %v", got, err)
	}
	if got := contractsToCoins(m, 2040); got != 20.4 {
		t.Fatalf("book size: %v", got)
	}
	// a coin-settled option is not an inverse contract: the cost of a fill is its premium, not contracts x face
	if got := banexg.FillCost(m, 2, 0.0645); got != 0.129 {
		t.Fatalf("premium: %v", got)
	}
	tk := parseTicker(exg, &Ticker{InstId: m.ID, Last: "0.0645", AskSz: "2040", BidSz: "3725", Vol24h: "79747", VolCcy24h: "797.47"}, nil, banexg.MarketOption)
	if tk.BaseVolume != 797.47 || tk.QuoteVolume != 797.47*0.0645 || tk.AskVolume != 20.4 {
		t.Fatalf("ticker: base %v quote %v ask %v", tk.BaseVolume, tk.QuoteVolume, tk.AskVolume)
	}
}
