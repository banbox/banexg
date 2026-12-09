package gate

import (
	"math"
	"testing"

	"github.com/banbox/banexg"
)

func TestPositionContractsInBaseUnits(t *testing.T) {
	exg, _ := stubServer(t, nil)
	m, _ := exg.GetMarket("BTC/USDT:USDT")
	pos := parsePosition(exg, &FutPosition{Contract: "BTC_USDT", Size: -30, MarkPrice: 50000, Mode: "single"}, nil, m)
	if math.Abs(pos.Contracts-30*m.ContractSize) > 1e-12 || pos.Side != banexg.PosSideShort || pos.Hedged {
		t.Fatalf("position must be base units, side from sign: %+v (contract size %v)", pos, m.ContractSize)
	}
	if want := pos.Contracts * 50000; math.Abs(pos.Notional-want) > 1e-6 {
		t.Fatalf("notional %v want %v", pos.Notional, want)
	}
}

// Live /futures/usdt/tickers BTC_USDT: last 47521.4, change_price 1133.5, change_percentage 2.44 (24h rolling).
func TestTickerPreviousCloseIs24hOpen(t *testing.T) {
	exg, _ := stubServer(t, nil)
	tk := parseTicker(exg, &Ticker{Contract: "BTC_USDT", Last: 47521.4, ChangePrice: 1133.5, ChangePercentage: 2.44}, nil, banexg.MarketLinear)
	if math.Abs(tk.PreviousClose-46387.9) > 1e-6 || tk.PreviousClose != tk.Open || math.Abs(tk.Change-1133.5) > 1e-6 {
		t.Fatalf("ticker: %+v", tk)
	}
}
