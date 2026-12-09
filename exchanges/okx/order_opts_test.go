package okx

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

func optsTestOKX(t *testing.T, reply string) (*OKX, *banexgtest.Stub) {
	t.Helper()
	srv := banexgtest.NewStub(t, func(*banexgtest.Req) banexgtest.Reply { return banexgtest.OK(reply) })
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "k", banexg.OptApiSecret: "s", banexg.OptPassword: "p",
		banexg.OptProxy: "no", banexg.OptHosts: map[string]string{HostPublic: srv.URL, HostPrivate: srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	prec := &banexg.Precision{Amount: 0.001, Price: 0.1, ModeAmount: banexg.PrecModeTickSize, ModePrice: banexg.PrecModeTickSize}
	exg.Markets = banexg.MarketMap{"BTC/USDT": {ID: "BTC-USDT", Symbol: "BTC/USDT", Type: banexg.MarketSpot, Spot: true, Precision: prec}}
	return exg, srv
}

func TestCreateOrderRejectsConflictingOptions(t *testing.T) {
	exg, srv := optsTestOKX(t, `{"code":"0","data":[{"sCode":"0","ordId":"1"}]}`)
	cases := []struct {
		odType string
		params map[string]interface{}
		code   int
	}{
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamPostOnly: true, banexg.ParamTimeInForce: "IOC"}, errs.CodeParamInvalid},
		{banexg.OdTypeMarket, map[string]interface{}{banexg.ParamTimeInForce: "PO"}, errs.CodeParamInvalid},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamTimeInForce: "GTD"}, errs.CodeNotSupport},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamCallbackRate: 0.01}, errs.CodeParamInvalid},
		{banexg.OdTypeLimit, map[string]interface{}{banexg.ParamSlippage: 0.01}, errs.CodeNotSupport},
		{"nonsense", nil, errs.CodeNotSupport},
	}
	for _, c := range cases {
		_, err := exg.CreateOrder("BTC/USDT", c.odType, banexg.OdSideBuy, 1, 100, c.params)
		if err == nil || err.Code != c.code {
			t.Fatalf("%s %v: got %v, want code %d", c.odType, c.params, err, c.code)
		}
	}
	if n := len(srv.Reqs()); n != 0 {
		t.Fatalf("rejected orders must not be sent, got %d requests", n)
	}
}

// A business error inside a 200 response is mapped, and the detail of data[0] wins over the envelope.
func TestUnwrapBusinessError(t *testing.T) {
	exg, _ := optsTestOKX(t, `{"code":"1","msg":"All operations failed","data":[{"sCode":"51008","sMsg":"Insufficient margin"}]}`)
	_, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100, nil)
	if err == nil || err.Code != errs.CodeInsufficientMargin {
		t.Fatalf("got %v", err)
	}
}
