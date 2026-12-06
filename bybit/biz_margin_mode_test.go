package bybit

import (
	"context"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.MarginModeSetter = (*Bybit)(nil)

func TestSetMarginModeStub(t *testing.T) {
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT:USDT", banexg.MarketLinear)
	var got map[string]interface{}
	setBybitTestRequest(t, func(_ context.Context, endpoint string, params map[string]interface{}, _ int, _, _ bool) *banexg.HttpRes {
		if endpoint != MethodPrivatePostV5AccountSetMarginMode {
			t.Fatalf("unexpected endpoint: %s", endpoint)
		}
		got = params
		return &banexg.HttpRes{Content: `{"retCode":0,"retMsg":"OK","result":{"reasons":[]},"time":1700000000000}`}
	})
	if _, err := exg.SetMarginMode("BTC/USDT:USDT", "isolated", nil); err != nil {
		t.Fatalf("SetMarginMode: %v", err)
	}
	if got["setMarginMode"] != "ISOLATED_MARGIN" {
		t.Fatalf("unexpected args: %v", got)
	}
	if _, err := exg.SetMarginMode("BTC/USDT:USDT", "CROSS", nil); err != nil {
		t.Fatalf("SetMarginMode cross: %v", err)
	}
	if got["setMarginMode"] != "REGULAR_MARGIN" {
		t.Fatalf("unexpected args: %v", got)
	}
}

func TestSetMarginModeNoChangeAndInvalid(t *testing.T) {
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT:USDT", banexg.MarketLinear)
	setBybitTestRequest(t, func(_ context.Context, _ string, _ map[string]interface{}, _ int, _, _ bool) *banexg.HttpRes {
		return &banexg.HttpRes{Content: `{"retCode":110026,"retMsg":"no change","result":{},"time":1700000000000}`}
	})
	if _, err := exg.SetMarginMode("BTC/USDT:USDT", "cross", nil); err != nil {
		t.Fatalf("no-change should succeed: %v", err)
	}
	if _, err := exg.SetMarginMode("BTC/USDT:USDT", "bogus", nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("expected param invalid, got %v", err)
	}
}

func TestSetMarginModeRejectsSpot(t *testing.T) {
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT", banexg.MarketSpot)
	if _, err := exg.SetMarginMode("BTC/USDT", "cross", nil); err == nil || err.Code != errs.CodeApiNotSupport {
		t.Fatalf("expected unsupported, got %v", err)
	}
}
