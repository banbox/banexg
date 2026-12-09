package china

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/shopspring/decimal"
	"testing"
)

func TestFeeRejectsOldCloseToday(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptMarketType: banexg.MarketLinear})
	if err != nil {
		t.Fatal(err)
	}
	m, err := exg.MapMarket("ag2102", 2021)
	if err != nil {
		t.Fatal(err)
	}
	_, err = makeCalcFee(exg)(m, "CNY", false, decimal.NewFromInt(1), decimal.NewFromInt(5000), map[string]interface{}{"closeToday": true})
	if err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatal(err)
	}
}
