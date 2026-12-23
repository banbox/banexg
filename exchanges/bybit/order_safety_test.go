package bybit

import (
	"context"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// What CreateOrder sends for reducing and trigger orders per market type and position mode.
// https://bybit-exchange.github.io/docs/v5/order/create-order : triggerDirection (1 rise, 2 fall), triggerBy and
// closeOnTrigger are linear/inverse; reduceOnly is linear/inverse/option and excludes takeProfit/stopLoss; triggerPrice
// is documented for spot, linear and inverse; positionIdx 0 one-way, 1 hedge buy side, 2 hedge sell side.
func TestCreateOrderSafetyMatrix(t *testing.T) {
	type p = map[string]interface{}
	red, sl, tp := banexg.ParamReduceOnly, banexg.ParamStopLossPrice, banexg.ParamTakeProfitPrice
	pos, long, short := banexg.ParamPositionSide, banexg.PosSideLong, banexg.PosSideShort
	cases := []struct {
		name, market, odType, side string
		params                     p
		want                       p // wire fields; a nil value must be absent
		code                       int
	}{
		{"linear one-way stop closes long", banexg.MarketLinear, banexg.OdTypeMarket, "sell", p{red: true, sl: 90.0},
			p{"side": "Sell", "reduceOnly": true, "triggerPrice": "90", "triggerDirection": 2, "positionIdx": 0, "stopLoss": nil}, 0},
		{"linear one-way stop closes short", banexg.MarketLinear, banexg.OdTypeMarket, "buy", p{red: true, sl: 110.0},
			p{"side": "Buy", "triggerPrice": "110", "triggerDirection": 1, "positionIdx": 0}, 0},
		{"inverse one-way take profit closes long", banexg.MarketInverse, banexg.OdTypeMarket, "Sell", p{red: true, tp: 120.0},
			p{"triggerPrice": "120", "triggerDirection": 1, "takeProfit": nil}, 0},
		{"capitalized side keeps the direction", banexg.MarketLinear, banexg.OdTypeMarket, "BUY", p{red: true, tp: 90.0},
			p{"side": "Buy", "triggerPrice": "90", "triggerDirection": 2}, 0},
		{"capitalized side of a stop order", banexg.MarketLinear, banexg.OdTypeStopMarket, "Buy", p{sl: 110.0},
			p{"triggerPrice": "110", "triggerDirection": 1}, 0},
		{"hedge close long", banexg.MarketLinear, banexg.OdTypeMarket, "sell", p{red: true, pos: long, sl: 90.0},
			p{"positionIdx": 1, "reduceOnly": true, "triggerPrice": "90", "triggerDirection": 2}, 0},
		{"hedge close short without reduceOnly is still conditional", banexg.MarketInverse, banexg.OdTypeMarket, "buy", p{pos: short, sl: 110.0},
			p{"positionIdx": 2, "triggerPrice": "110", "triggerDirection": 1, "stopLoss": nil}, 0},
		{"hedge open keeps attached tp/sl", banexg.MarketLinear, banexg.OdTypeMarket, "buy", p{pos: long, sl: 90.0, tp: 120.0},
			p{"positionIdx": 1, "stopLoss": "90", "takeProfit": "120", "triggerPrice": nil, "reduceOnly": nil}, 0},
		{"one-way open keeps attached stop", banexg.MarketLinear, banexg.OdTypeLimit, "buy", p{sl: 90.0},
			p{"stopLoss": "90", "triggerPrice": nil, "reduceOnly": nil}, 0},
		{"reducing with both tp and sl", banexg.MarketLinear, banexg.OdTypeMarket, "sell", p{red: true, sl: 90.0, tp: 120.0}, nil, errs.CodeParamInvalid},
		{"hedge closing with both tp and sl", banexg.MarketLinear, banexg.OdTypeMarket, "sell", p{pos: long, sl: 90.0, tp: 120.0}, nil, errs.CodeParamInvalid},
		{"spot has no reduceOnly", banexg.MarketSpot, banexg.OdTypeMarket, "sell", p{red: true, sl: 90.0}, nil, errs.CodeNotSupport},
		{"spot has no position side", banexg.MarketSpot, banexg.OdTypeMarket, "sell", p{pos: long}, nil, errs.CodeNotSupport},
		{"spot stop order", banexg.MarketSpot, banexg.OdTypeStopMarket, "sell", p{sl: 90.0},
			p{"orderFilter": "StopOrder", "triggerPrice": "90", "triggerDirection": nil, "positionIdx": nil}, 0},
		{"spot limit attaches stop", banexg.MarketSpot, banexg.OdTypeLimit, "buy", p{sl: 90.0},
			p{"stopLoss": "90", "triggerPrice": nil, "orderFilter": nil}, 0},
		{"option reduce only", banexg.MarketOption, banexg.OdTypeLimit, "sell", p{red: true, banexg.ParamClientOrderId: "c"},
			p{"reduceOnly": true, "triggerPrice": nil}, 0},
		{"option has no conditional orders", banexg.MarketOption, banexg.OdTypeStopMarket, "sell", p{sl: 90.0, banexg.ParamClientOrderId: "c"}, nil, errs.CodeNotSupport},
		{"option trigger price", banexg.MarketOption, banexg.OdTypeLimit, "sell", p{banexg.ParamTriggerPrice: 90.0, banexg.ParamClientOrderId: "c"}, nil, errs.CodeNotSupport},
		{"option reduce only stop is not turned into a trigger", banexg.MarketOption, banexg.OdTypeLimit, "sell", p{red: true, sl: 90.0, banexg.ParamClientOrderId: "c"}, nil, errs.CodeParamInvalid},
	}
	for _, c := range cases {
		symbol := "BTC/USDT:USDT"
		if c.market == banexg.MarketSpot {
			symbol = "BTC/USDT"
		}
		exg := newBybitWithMarket("BTCUSDT", symbol, c.market)
		ensureBybitMarketPrecision(exg, symbol)
		var sent p
		setBybitTestRequestWithEndpoint(t, MethodPrivatePostV5OrderCreate, func(params map[string]interface{}) *banexg.HttpRes {
			sent = params
			return &banexg.HttpRes{Content: `{"retCode":0,"retMsg":"OK","result":{"orderId":"1"},"time":1}`}
		})
		price := 0.0
		if c.odType == banexg.OdTypeLimit {
			price = 100
		}
		_, err := exg.CreateOrder(symbol, c.odType, c.side, 1, price, c.params)
		if c.code != 0 {
			if err == nil || err.Code != c.code || sent != nil {
				t.Errorf("%s: err %v, sent %v", c.name, err, sent)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		for key, want := range c.want {
			if got := sent[key]; got != want {
				t.Errorf("%s: %s = %v, want %v (%v)", c.name, key, got, want, sent)
			}
		}
	}
}

// An account in one-way mode refuses positionIdx 1: the order is re-sent with idx 0 and must stay a closing order.
// https://bybit-exchange.github.io/docs/v5/error (10001 position idx not match position mode)
func TestCreateOrderOneWayRetryStaysReducing(t *testing.T) {
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT:USDT", banexg.MarketLinear)
	ensureBybitMarketPrecision(exg, "BTC/USDT:USDT")
	var idx, reduce []interface{}
	setBybitTestRequestWithEndpoint(t, MethodPrivatePostV5OrderCreate, func(params map[string]interface{}) *banexg.HttpRes {
		idx, reduce = append(idx, params["positionIdx"]), append(reduce, params["reduceOnly"])
		if len(idx) == 1 {
			return &banexg.HttpRes{Content: `{"retCode":10001,"retMsg":"position idx not match position mode","result":{},"time":1}`}
		}
		return &banexg.HttpRes{Content: `{"retCode":0,"retMsg":"OK","result":{"orderId":"1"},"time":1}`}
	})
	if _, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, "sell", 1, 0, map[string]interface{}{
		banexg.ParamPositionSide: banexg.PosSideLong,
	}); err != nil {
		t.Fatal(err)
	}
	if len(idx) != 2 || idx[0] != 1 || idx[1] != 0 || reduce[1] != true {
		t.Fatalf("positionIdx %v reduceOnly %v", idx, reduce)
	}
}

// A reduceOnly buy naming the long side is contradictory: without the side it would reduce a short, so no retry.
func TestCreateOrderOneWayRetryRefusesContradiction(t *testing.T) {
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT:USDT", banexg.MarketLinear)
	ensureBybitMarketPrecision(exg, "BTC/USDT:USDT")
	calls := 0
	setBybitTestRequestWithEndpoint(t, MethodPrivatePostV5OrderCreate, func(map[string]interface{}) *banexg.HttpRes {
		calls++
		return &banexg.HttpRes{Content: `{"retCode":10001,"retMsg":"position idx not match position mode","result":{},"time":1}`}
	})
	_, err := exg.CreateOrder("BTC/USDT:USDT", banexg.OdTypeMarket, "buy", 1, 0, map[string]interface{}{
		banexg.ParamPositionSide: banexg.PosSideLong, banexg.ParamReduceOnly: true,
	})
	if err == nil || calls != 1 {
		t.Fatalf("calls %d, err %v", calls, err)
	}
}

// Bybit documents attached takeProfit/stopLoss for spot LIMIT orders only ("Spot Limit order supports take profit, stop
// loss or limit take profit, limit stop loss when creating an order"), so a spot market order carrying one is refused
// before any request instead of filling unprotected.
// https://bybit-exchange.github.io/docs/v5/order/create-order (takeProfit, stopLoss)
func TestCreateOrderRefusesAttachedTpslOnSpotMarket(t *testing.T) {
	exg := newBybitWithMarket("BTCUSDT", "BTC/USDT", banexg.MarketSpot)
	ensureBybitMarketPrecision(exg, "BTC/USDT")
	sent := 0
	setBybitTestRequest(t, func(context.Context, string, map[string]interface{}, int, bool, bool) *banexg.HttpRes {
		sent++
		return &banexg.HttpRes{Content: `{"retCode":0,"retMsg":"OK","result":{"orderId":"1"},"time":1}`}
	})
	for name, params := range map[string]map[string]interface{}{
		"stop":               {banexg.ParamStopLossPrice: 90.0},
		"take profit":        {banexg.ParamTakeProfitPrice: 120.0},
		"raw venue field":    {"stopLoss": "90"},
		"conditional + stop": {banexg.ParamTriggerPrice: 100.0, banexg.ParamStopLossPrice: 90.0},
		"margin spot, stop":  {banexg.ParamStopLossPrice: 90.0, banexg.ParamMarginMode: banexg.MarginCross},
	} {
		_, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeMarket, banexg.OdSideBuy, 1, 0, params)
		if err == nil || err.Code != errs.CodeNotSupport || sent != 0 {
			t.Errorf("%s: err=%v requests=%d, want CodeNotSupport and none", name, err, sent)
		}
	}
	// a limit order keeps its attached stop, and a conditional stop order is its own protection
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeLimit, banexg.OdSideBuy, 1, 100,
		map[string]interface{}{banexg.ParamStopLossPrice: 90.0}); err != nil || sent != 1 {
		t.Fatalf("limit with stop: %v, requests %d", err, sent)
	}
	if _, err := exg.CreateOrder("BTC/USDT", banexg.OdTypeStopMarket, banexg.OdSideSell, 1, 0,
		map[string]interface{}{banexg.ParamStopLossPrice: 90.0}); err != nil || sent != 2 {
		t.Fatalf("conditional stop: %v, requests %d", err, sent)
	}
}
