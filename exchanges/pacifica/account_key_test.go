package pacifica

import (
	"testing"

	"github.com/banbox/banexg"
)

func TestAccountApiConfigKey(t *testing.T) {
	f := newFake(t)
	f.resp["/orders/create"] = `{"success":true,"data":{"order_id":777}}`
	v := loadVectors(t)
	exg, _ := newTestExg(t, f, map[string]interface{}{
		banexg.OptAccCreds: map[string]map[string]interface{}{"a": {
			banexg.OptApiKey: v.Pubkey, banexg.OptApiSecret: v.KeypairB58, OptApiConfigKey: "cfg-of-a"}},
		banexg.OptAccName: "a",
	})
	if _, err := exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.1, 100000, nil); err != nil {
		t.Fatal(err)
	}
	if req, _ := f.last(t); req.Header.Get("PF-API-KEY") != "cfg-of-a" {
		t.Fatalf("PF-API-KEY %q", req.Header.Get("PF-API-KEY"))
	}
}
