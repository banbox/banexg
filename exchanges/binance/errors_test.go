package binance

import (
	"os"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func TestMapBinanceErrorUsesNeutralCodes(t *testing.T) {
	tests := []struct {
		native  int
		message string
		want    int
	}{
		{-2013, "Order does not exist.", errs.CodeOrderNotFound},
		{-2022, "ReduceOnly Order is rejected.", errs.CodeReduceOnlyRejected},
		{-2021, "Order would immediately trigger.", errs.CodeOrderWouldTrigger},
		{-1007, "Timeout waiting for response.", errs.CodeExecutionUnknown},
		{-2010, "Account has insufficient balance for requested action.", errs.CodeInsufficientFunds},
		{-2010, "Duplicate order sent.", errs.CodeDuplicateRequest},
		{-1013, "Filter failure: NOTIONAL", errs.CodePrecisionViolation},
		{-1013, "Invalid quantity.", errs.CodePrecisionViolation},
		{-1111, "Precision is over the maximum defined for this asset.", errs.CodePrecisionViolation},
		{-999999, "New exchange failure", errs.CodeExchangeError},
	}
	for _, test := range tests {
		err := newBinanceError(test.native, test.message)
		if err.Code != test.want {
			t.Fatalf("native %d: expected neutral code %d, got %#v", test.native, test.want, err)
		}
		if strings.Contains(err.Short(), "-201") || strings.Contains(err.Short(), "-1007") {
			t.Fatalf("native code leaked in public error: %s", err.Short())
		}
	}
}

func TestSignedRequestUsesPlainDecimals(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "key", banexg.OptApiSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	api := exg.Apis[MethodPrivatePostOrder]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	req := exg.Sign(api, map[string]interface{}{"symbol": "SHIBUSDT", "quantity": 1e-05, "price": 0.00001234, "big": 1e21})
	if req.Error != nil {
		t.Fatal(req.Error)
	}
	for _, want := range []string{"quantity=0.00001&", "price=0.00001234&", "big=1000000000000000000000&"} {
		if !strings.Contains(req.Body, want) {
			t.Fatalf("want %s in %s", want, req.Body)
		}
	}
}

func TestSpotOrderDerivesRemainingAndAverage(t *testing.T) {
	content, err := os.ReadFile("testdata/spot_order_open.json")
	if err != nil {
		t.Fatal(err)
	}
	od, err2 := parseOrder[*SpotOrder](func(string) string { return "BTC/USDT" }, &banexg.HttpRes{Content: string(content)})
	if err2 != nil {
		t.Fatal(err2)
	}
	if od.Status != banexg.OdStatusPartFilled || od.Amount != 0.0003 || od.Filled != 0.0001 || od.Remaining != 0.0002 || od.Average != 47400 {
		t.Fatalf("unexpected order %+v", od)
	}
}

func TestAccountAccessOnTestEnvDoesNotNeedSapi(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptEnv: "test", banexg.OptApiKey: "key", banexg.OptApiSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	bal := &banexg.Balances{Info: banexg.InfoOf(map[string]interface{}{"canTrade": true, "canWithdraw": false})}
	acc, err := exg.FetchAccountAccess(map[string]interface{}{banexg.ParamBalance: bal})
	if err != nil || !acc.TradeKnown || !acc.TradeAllowed || acc.WithdrawAllowed {
		t.Fatalf("unexpected access %+v %v", acc, err)
	}
}
