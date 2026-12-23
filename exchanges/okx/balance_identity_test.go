package okx

import (
	"math"
	"testing"

	"github.com/banbox/banexg/utils"
)

// An account/balance detail as in the OKX documentation sample: frozenBal is not exactly eq - availBal.
func TestBalanceIdentity(t *testing.T) {
	bal := &Balance{}
	raw := `{"uTime":"1705474164160","details":[{"ccy":"USDT","availBal":"4834.317093622894","frozenBal":"158.66684","eq":"4992.890093622894","cashBal":"4850.435693622894"}]}`
	if err := utils.UnmarshalString(raw, bal, utils.JsonNumDefault); err != nil {
		t.Fatal(err)
	}
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := parseBalance(e, bal, nil).Assets["USDT"]
	if a.Total != 4992.890093622894 || a.Free != 4834.317093622894 || math.Abs(a.Free+a.Used-a.Total) > 1e-9 {
		t.Fatalf("%+v", a)
	}
}
