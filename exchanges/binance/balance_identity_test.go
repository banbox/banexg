package binance

import (
	"math"
	"testing"

	"github.com/banbox/banexg"
)

// A live USD-M account row (2026-12, amounts only) with one open position and one resting order.
func TestLinearBalanceIdentity(t *testing.T) {
	content := `{"assets":[{"asset":"USDT","availableBalance":"48.27212617","crossUnPnl":"-0.00079764","crossWalletBalance":"53.39877735","initialMargin":"5.12461118","maintMargin":"0.03281994","marginAvailable":true,"marginBalance":"53.39797971","maxWithdrawAmount":"48.27212617","openOrderInitialMargin":"2.60000000","positionInitialMargin":"2.52461118","unrealizedProfit":"-0.00079764","updateTime":1798007151219,"walletBalance":"53.39877735"}],"positions":[]}`
	for _, settled := range []bool{false, true} {
		bal, err := parseLinearBalances(func(s string) string { return s }, &banexg.HttpRes{Content: content}, settled)
		if err != nil {
			t.Fatal(err)
		}
		a := bal.Assets["USDT"]
		total := 53.39797971
		if settled {
			total = 53.39877735
		}
		if a.Free != 48.27212617 || a.Total != total || math.Abs(a.Free+a.Used-a.Total) > 1e-9 || a.Margin != 5.12461118 || bal.Used["USDT"] != a.Used {
			t.Fatalf("settled=%v: %+v", settled, a)
		}
	}
}
