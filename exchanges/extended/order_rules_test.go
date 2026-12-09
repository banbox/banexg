package extended

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestTriggerDirectionFollowsKind(t *testing.T) {
	exg, s := newStub(t, nil)
	s.rsp["POST /api/v1/user/order"] = s.static(`{"status":"OK","data":{"id":1,"externalId":"e"}}`)
	for _, c := range []struct{ odType, side, dir string }{
		{banexg.OdTypeStopLimit, banexg.OdSideSell, "DOWN"}, {banexg.OdTypeStopLimit, banexg.OdSideBuy, "UP"},
		{banexg.OdTypeTakeProfitLimit, banexg.OdSideSell, "UP"}, {banexg.OdTypeTakeProfitLimit, banexg.OdSideBuy, "DOWN"},
	} {
		if _, err := exg.CreateOrder("BTC/USD:USD", c.odType, c.side, 0.5, 48000, map[string]interface{}{banexg.ParamTriggerPrice: 47000.0}); err != nil {
			t.Fatal(err)
		}
		reqs := s.reqs
		trig := reqs[len(reqs)-1].Body["trigger"].(map[string]interface{})
		if trig["direction"] != c.dir {
			t.Fatalf("%v: %v", c, trig)
		}
	}
}
