package hyperliquid

import (
	"testing"

	"github.com/banbox/banexg"
)

// The vault of an account entry is signed into its orders and wins over the client level option; an account
// without one still trades the client level vault.
func TestAccountVaultAddress(t *testing.T) {
	const own, shared = "0x1719884eb866cb12b2287399b15f7db5e7d775ea", "0xabcdefabcdef0123456789012345678901234567"
	f := newFake(t)
	f.exchange = restingRsp
	creds := func(extra map[string]interface{}) map[string]interface{} {
		res := map[string]interface{}{banexg.OptApiKey: testAccount, banexg.OptApiSecret: testKey}
		for k, v := range extra {
			res[k] = v
		}
		return res
	}
	exg := newTestExg(t, f, map[string]interface{}{
		OptVaultAddress: shared,
		banexg.OptAccCreds: map[string]map[string]interface{}{
			"vault": creds(map[string]interface{}{OptVaultAddress: own}),
			"plain": creds(nil),
		},
		banexg.OptAccName: "vault",
	})
	want := orderAction([]interface{}{orderWire(t, orderSpec{asset: 0, isBuy: true, price: 60000, amt: 0.01, tif: "Gtc"})}, "na")
	for account, vault := range map[string]string{"": own, "vault": own, "plain": shared} {
		params := map[string]interface{}{}
		if account != "" {
			params[banexg.ParamAccount] = account
		}
		if _, err := exg.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 60000, params); err != nil {
			t.Fatal(err)
		}
		if sent := checkSent(t, f, want); sent.VaultAddress == nil || *sent.VaultAddress != vault {
			t.Fatalf("account %q: vault %v want %s", account, sent.VaultAddress, vault)
		}
	}
}
