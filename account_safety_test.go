package banexg

import (
	"encoding/json"
	"testing"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func initWith(opts map[string]interface{}) (*Exchange, *errs.Error) {
	e := &Exchange{ExgInfo: &ExgInfo{ID: "t", Name: "t"}, Options: opts}
	return e, e.Init()
}

func TestNoTradeStrict(t *testing.T) {
	for _, val := range []interface{}{1, float64(1), "yes", nil} {
		for _, opts := range []map[string]interface{}{
			{OptApiKey: "k", OptNoTrade: val},
			{OptAccCreds: map[string]map[string]interface{}{"a": {OptApiKey: "k", OptNoTrade: val}}},
		} {
			if _, err := initWith(opts); err == nil || err.Code != errs.CodeParamInvalid {
				t.Fatalf("NoTrade %#v must fail Init, got %v", val, err)
			}
		}
	}
	for _, opts := range []map[string]interface{}{
		{OptApiKey: "k", OptNoTrade: "true"},
		{OptNoTrade: true, OptAccCreds: map[string]interface{}{"default": map[string]interface{}{OptApiKey: "k"}}},
	} {
		e, err := initWith(opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.CheckNoTrade("default", "order"); err == nil || err.Code != errs.CodeNoTrade {
			t.Fatalf("%v must be read only, got %v", opts, err)
		}
	}
}

func TestAccountSelectionStrict(t *testing.T) {
	for _, opts := range []map[string]interface{}{
		{OptApiKey: "k", OptAccCreds: "a"},
		{OptAccCreds: map[string]interface{}{"a": "key"}},
		{OptAccCreds: map[string]interface{}{"a": map[string]interface{}{OptApiKey: true}}},
		{OptApiKey: "k", OptEnv: true},
	} {
		if _, err := initWith(opts); err == nil {
			t.Fatalf("%v must fail Init", opts)
		}
	}
	e, err := initWith(map[string]interface{}{OptAccName: "b", OptAccCreds: map[string]interface{}{
		"b": map[string]interface{}{OptApiKey: "kb", OptUID: json.Number("1234567890123456789")}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, creds, err := e.GetAccountCreds(e.PopAccName(map[string]interface{}{})); err != nil || creds.UID != "1234567890123456789" {
		t.Fatalf("map[string]interface{} creds: %+v %v", creds, err)
	}
	args := map[string]interface{}{ParamAccount: true}
	if _, err := e.GetAccount(e.PopAccName(args)); err == nil || len(args) != 0 {
		t.Fatalf("a wrong typed account must not select the default, args %v err %v", args, err)
	}
}

func TestCoerceKeepsLongIds(t *testing.T) {
	const id = "9223372036854775807"
	for _, val := range []interface{}{int(9223372036854775807), uint64(9223372036854775807), json.Number(id)} {
		if got, ok := utils.Coerce[string](val); !ok || got != id {
			t.Fatalf("%T: %q", val, got)
		}
	}
}
