package hyperliquid

import (
	"testing"
	"unicode/utf8"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestTruncateKeepsUTF8(t *testing.T) {
	if got := truncate("ab中文", 4); got != "ab" || !utf8.ValidString(got) {
		t.Fatalf("got %q", got)
	}
}

func TestCreateOrderRejectsUnsupportedOptions(t *testing.T) {
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	m := &banexg.Market{Symbol: "BTC/USDC:USDC"}
	_, err = e.buildOrder(m, banexg.OdTypeTrailingStopMarket, banexg.OdSideBuy, 1, 1, map[string]interface{}{})
	if err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("trailing: %v", err)
	}
	_, err = e.buildOrder(m, banexg.OdTypeLimit, banexg.OdSideBuy, 1, 1, map[string]interface{}{banexg.ParamPositionSide: "long"})
	if err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("positionSide: %v", err)
	}
}
