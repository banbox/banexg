package bex

import (
	"reflect"
	"testing"

	"github.com/banbox/banexg"
)

// An option that changes the catalog an adapter loads must change its MarketsKey, or instances of the same venue
// would share one cached catalog.
func TestMarketsKeyByCatalogOptions(t *testing.T) {
	creds := func(key string) map[string]interface{} {
		return map[string]interface{}{banexg.OptApiKey: key, banexg.OptApiSecret: "s"}
	}
	with := func(base map[string]interface{}, kv ...interface{}) map[string]interface{} {
		res := map[string]interface{}{}
		for k, v := range base {
			res[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			res[kv[i].(string)] = kv[i+1]
		}
		return res
	}
	cases := []struct {
		name string
		a, b map[string]interface{}
	}{
		{"oanda", creds("tok1"), creds("tok2")},
		{"oanda", with(creds("tok"), banexg.OptUID, "A1"), with(creds("tok"), banexg.OptUID, "A2")},
		{"ig", creds("k1"), creds("k2")},
		{"ig", creds("k"), with(creds("k"), "Epics", []string{"CS.D.EURUSD.CFD.IP"})},
		{"ig", creds("k"), with(creds("k"), banexg.OptUID, "ABC")},
		{"tushare", creds("k"), with(creds("k"), "Assets", []string{"stock"})},
		{"massive", creds("k"), with(creds("k"), "Types", "CS")},
		{"eodhd", creds("k"), with(creds("k"), "Delisted", true)},
		{"kis", creds("k"), with(creds("k"), banexg.OptHosts, map[string]string{"master": "http://mirror.example"})},
		{"tiger", creds("k"), with(creds("k"), banexg.OptExchanges, []string{"XHKG"})},
		{"tiger", creds("k"), with(creds("k"), banexg.OptHosts, map[string]string{"api": "http://gw.example"})},
		{"webull", creds("k"), with(creds("k"), banexg.OptExchanges, []string{"XHKG"})},
		{"webull", creds("k"), with(creds("k"), banexg.OptAssets, []string{banexg.AssetETF})},
		{"saxo", creds("k"), with(creds("k"), banexg.OptAssets, []string{"forex"})},
		{"saxo", creds("k"), with(creds("k"), banexg.OptExchanges, []string{"XNAS"})},
		{"tqsdk", creds("k"), with(creds("k"), "WithExpired", true)},
	}
	keyOf := func(name string, opts map[string]interface{}) string {
		v, err := New(name, opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return reflect.Indirect(reflect.ValueOf(v)).FieldByName("MarketsKey").String() + "|" +
			reflect.Indirect(reflect.ValueOf(v)).FieldByName("ExgInfo").Elem().FieldByName("Name").String()
	}
	for _, c := range cases {
		if ka, kb := keyOf(c.name, c.a), keyOf(c.name, c.b); ka == kb {
			t.Errorf("%s: catalogs of %v and %v share the cache key %q", c.name, c.a, c.b, ka)
		}
		if k1, k2 := keyOf(c.name, c.a), keyOf(c.name, c.a); k1 != k2 {
			t.Errorf("%s: key not deterministic: %q %q", c.name, k1, k2)
		}
	}
}
