package hyperliquid

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
)

const (
	restingRsp = `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":12345}}]}}}`
	cancelOk   = `{"status":"ok","response":{"type":"cancel","data":{"statuses":["success"]}}}`
)

type sentBody struct {
	Action    json.RawMessage `json:"action"`
	Nonce     uint64          `json:"nonce"`
	Signature struct {
		R, S string
		V    int
	} `json:"signature"`
	VaultAddress *string `json:"vaultAddress"`
	ExpiresAfter uint64  `json:"expiresAfter"`
}

// checkSent verifies that the last request carries exactly the action (key order included) and a
// valid L1 signature of it, and returns the decoded body.
func checkSent(t *testing.T, f *fakeServer, want omap) *sentBody {
	t.Helper()
	raw := f.lastExchange(t)
	var sent sentBody
	if err := json.Unmarshal([]byte(raw), &sent); err != nil {
		t.Fatal(err)
	}
	wantJSON, _ := json.Marshal(want)
	if string(sent.Action) != string(wantJSON) {
		t.Fatalf("action\n got %s\nwant %s", sent.Action, wantJSON)
	}
	vault := ""
	if sent.VaultAddress != nil {
		vault = *sent.VaultAddress
	}
	sig, err := signL1(mustWallet(t), want, vault, sent.Nonce, sent.ExpiresAfter, false)
	if err != nil {
		t.Fatal(err)
	}
	checkSig(t, "sent signature", onchain.Signature{R: sent.Signature.R, S: sent.Signature.S, V: sent.Signature.V}, sig.R, sig.S, sig.V)
	return &sent
}

func orderWire(t *testing.T, spec orderSpec) omap {
	t.Helper()
	w, err := spec.wire()
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestCreateLimitOrder(t *testing.T) {
	f := newFake(t)
	f.exchange = restingRsp
	exg := newTestExg(t, f, nil)
	od, err := exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.012349, 60000.55, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := orderAction([]interface{}{orderWire(t, orderSpec{asset: 0, isBuy: true, price: 60001, amt: 0.01234, tif: "Gtc"})}, "na")
	sent := checkSent(t, f, want)
	if sent.VaultAddress != nil || sent.ExpiresAfter != 0 || sent.Nonce == 0 {
		t.Fatalf("unexpected envelope %+v", sent)
	}
	contains(t, f.lastExchange(t), `"action":{"type":"order","orders":[{"a":0,"b":true,"p":"60001","s":"0.01234","r":false,"t":{"limit":{"tif":"Gtc"}}}],"grouping":"na"}`)
	if od.ID != "12345" || od.Status != banexg.OdStatusOpen || od.Amount != 0.01234 || od.Price != 60001 || od.Symbol != "BTC/USDC:USDC" ||
		od.Side != "buy" || od.TimeInForce != "GTC" || od.Type != banexg.OdTypeLimit || od.Remaining != 0.01234 {
		t.Fatalf("order %+v", od)
	}
	if od.PositionSide != banexg.PosSideBoth {
		t.Fatalf("one-way order must report positionSide both: %+v", od)
	}
}

func TestCreateOrderOptions(t *testing.T) {
	f := newFake(t)
	f.exchange = restingRsp
	exg := newTestExg(t, f, nil)
	cloid := "0x00000000000000000000000000000001"
	od, err := exg.CreateOrder("ETH/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideSell, 1, 3000, map[string]interface{}{
		banexg.ParamPostOnly: true, banexg.ParamReduceOnly: true, banexg.ParamClientOrderId: cloid})
	if err != nil {
		t.Fatal(err)
	}
	checkSent(t, f, orderAction([]interface{}{orderWire(t, orderSpec{asset: 1, price: 3000, amt: 1, tif: "Alo", reduceOnly: true, cloid: cloid})}, "na"))
	if !od.PostOnly || !od.ReduceOnly || od.ClientOrderID != cloid || od.TimeInForce != "PO" {
		t.Fatalf("order %+v", od)
	}
	// spot orders use asset 10000+index, size decimals of the base token
	if _, err = exg.CreateOrder("HYPE/USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 1.239, 25.123456, map[string]interface{}{
		banexg.ParamMarket: banexg.MarketSpot, banexg.ParamTimeInForce: "IOC"}); err != nil {
		t.Fatal(err)
	}
	checkSent(t, f, orderAction([]interface{}{orderWire(t, orderSpec{asset: 10107, isBuy: true, price: 25.123, amt: 1.23, tif: "Ioc"})}, "na"))
	// grouping for tp/sl bundles
	if _, err = exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeLimit, banexg.OdSideBuy, 0.01, 60000,
		map[string]interface{}{ParamGrouping: "normalTpsl"}); err != nil {
		t.Fatal(err)
	}
	contains(t, f.lastExchange(t), `"grouping":"normalTpsl"`)
}

func TestCreateMarketOrder(t *testing.T) {
	f := newFake(t)
	f.info["allMids"] = `{"BTC":"60000","ETH":"3000"}`
	f.exchange = `{"status":"ok","response":{"type":"order","data":{"statuses":[{"filled":{"totalSz":"0.01","avgPx":"60010.5","oid":777}}]}}}`
	exg := newTestExg(t, f, nil)
	od, err := exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeMarket, banexg.OdSideBuy, 0.01, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkSent(t, f, orderAction([]interface{}{orderWire(t, orderSpec{asset: 0, isBuy: true, price: 63000, amt: 0.01, tif: "Ioc"})}, "na"))
	if od.ID != "777" || od.Status != banexg.OdStatusFilled || od.Average != 60010.5 || od.Filled != 0.01 || od.Remaining != 0 ||
		od.Type != banexg.OdTypeMarket || od.Cost != 0.01*60010.5 {
		t.Fatalf("order %+v", od)
	}
	// slippage override on the sell side, price taken as the reference when given
	if _, err = exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeMarket, banexg.OdSideSell, 0.01, 50000,
		map[string]interface{}{banexg.ParamSlippage: 0.01}); err != nil {
		t.Fatal(err)
	}
	checkSent(t, f, orderAction([]interface{}{orderWire(t, orderSpec{asset: 0, price: 49500, amt: 0.01, tif: "Ioc"})}, "na"))
	// IOC partial fill: the unfilled rest is dropped by the exchange
	f.exchange = `{"status":"ok","response":{"type":"order","data":{"statuses":[{"filled":{"totalSz":"0.004","avgPx":"60000","oid":778}}]}}}`
	od, err = exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeMarket, banexg.OdSideBuy, 0.01, 0, nil)
	if err != nil || od.Status != banexg.OdStatusCanceled || od.Filled != 0.004 || od.Remaining != 0.006 {
		t.Fatalf("partial %+v %v", od, err)
	}
}

func TestCreateTriggerOrders(t *testing.T) {
	f := newFake(t)
	f.info["allMids"] = `{"BTC":"60000"}`
	f.exchange = restingRsp
	exg := newTestExg(t, f, nil)
	od, err := exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeMarket, banexg.OdSideSell, 0.01, 0, map[string]interface{}{
		banexg.ParamStopLossPrice: 59000.0, banexg.ParamReduceOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	checkSent(t, f, orderAction([]interface{}{orderWire(t, orderSpec{asset: 0, price: 56050, amt: 0.01, reduceOnly: true, trigPx: 59000, tpsl: "sl", trigMarket: true})}, "na"))
	if od.Type != banexg.OdTypeStopMarket || od.StopLossPrice != 59000 || od.TriggerPrice != 59000 {
		t.Fatalf("sl order %+v", od)
	}
	od, err = exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeTakeProfitLimit, banexg.OdSideSell, 0.01, 70000, map[string]interface{}{
		banexg.ParamTriggerPrice: 69000.0, banexg.ParamReduceOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	checkSent(t, f, orderAction([]interface{}{orderWire(t, orderSpec{asset: 0, price: 70000, amt: 0.01, reduceOnly: true, trigPx: 69000, tpsl: "tp"})}, "na"))
	if od.Type != banexg.OdTypeTakeProfitLimit || od.TakeProfitPrice != 69000 {
		t.Fatalf("tp order %+v", od)
	}
	if _, err = exg.CreateOrder("BTC/USDC:USDC", banexg.OdTypeStopMarket, banexg.OdSideSell, 0.01, 0, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("missing trigger: %v", err)
	}
}

func TestCreateOrderErrors(t *testing.T) {
	f := newFake(t)
	exg := newTestExg(t, f, nil)
	bad := func(want int, odType, side string, amt, px float64, params map[string]interface{}) {
		t.Helper()
		_, err := exg.CreateOrder("BTC/USDC:USDC", odType, side, amt, px, params)
		if err == nil || err.Code != want {
			t.Fatalf("expect code %d, got %v", want, err)
		}
	}
	bad(errs.CodePrecisionViolation, "limit", "buy", 0.000001, 60000, nil)
	bad(errs.CodeParamInvalid, "limit", "buy", 1, 60000, map[string]interface{}{banexg.ParamClientOrderId: "my-order"})
	bad(errs.CodeNotSupport, "limit", "buy", 1, 60000, map[string]interface{}{banexg.ParamTimeInForce: "FOK"})
	bad(errs.CodeParamInvalid, "limit", "hold", 1, 60000, nil)
	if _, err := exg.CreateOrder("PURR/USDC", "limit", "buy", 10, 1, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot, banexg.ParamReduceOnly: true}); err == nil {
		t.Fatal("spot reduceOnly must be rejected")
	}
	if len(f.exchReqs) != 0 {
		t.Fatalf("invalid orders must not be sent: %v", f.exchReqs)
	}
	f.exchange = `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Insufficient margin to place order. asset=0"}]}}}`
	bad(errs.CodeInsufficientMargin, "limit", "buy", 1, 60000, nil)
	f.exchange = `{"status":"err","response":"User or API Wallet 0xabc does not exist."}`
	bad(errs.CodeAccKeyError, "limit", "buy", 1, 60000, nil)
	f.exchange = `bad gateway`
	// the order left and the answer cannot be read: it may exist
	bad(errs.CodeExecutionUnknown, "limit", "buy", 1, 60000, nil)
}

func TestCancelOrder(t *testing.T) {
	f := newFake(t)
	f.exchange = cancelOk
	exg := newTestExg(t, f, nil)
	od, err := exg.CancelOrder("123", "ETH/USDC:USDC", nil)
	if err != nil || od.ID != "123" || od.Status != banexg.OdStatusCanceled {
		t.Fatalf("cancel %+v %v", od, err)
	}
	checkSent(t, f, omap{{"type", "cancel"}, {"cancels", []interface{}{omap{{"a", 1}, {"o", int64(123)}}}}})
	cloid := "0x00000000000000000000000000000002"
	od, err = exg.CancelOrder("", "ETH/USDC:USDC", map[string]interface{}{banexg.ParamClientOrderId: cloid})
	if err != nil || od.ClientOrderID != cloid {
		t.Fatalf("cancel by cloid %+v %v", od, err)
	}
	checkSent(t, f, omap{{"type", "cancelByCloid"}, {"cancels", []interface{}{omap{{"asset", 1}, {"cloid", cloid}}}}})
	if _, err = exg.CancelOrder("abc", "ETH/USDC:USDC", nil); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("bad id: %v", err)
	}
	f.exchange = `{"status":"ok","response":{"type":"cancel","data":{"statuses":[{"error":"Order was never placed, already canceled, or filled. asset=1"}]}}}`
	if _, err = exg.CancelOrder("124", "ETH/USDC:USDC", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("not found: %v", err)
	}
}

func TestEditOrder(t *testing.T) {
	f := newFake(t)
	f.info["orderStatus"] = `{"status":"order","order":{"order":{"coin":"BTC","side":"B","limitPx":"60000.0","sz":"0.02","oid":555,"timestamp":1700000000000,
		"origSz":"0.02","triggerCondition":"N/A","isTrigger":false,"triggerPx":"0.0","children":[],"isPositionTpsl":false,"reduceOnly":true,
		"orderType":"Limit","tif":"Alo","cloid":"0x00000000000000000000000000000003"},"status":"open","statusTimestamp":1700000000001}}`
	f.exchange = `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":556}}]}}}`
	exg := newTestExg(t, f, nil)
	od, err := exg.EditOrder("BTC/USDC:USDC", "555", "", 0.03, 61000, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkSent(t, f, omap{{"type", "batchModify"}, {"modifies", []interface{}{omap{{"oid", int64(555)},
		{"order", orderWire(t, orderSpec{asset: 0, isBuy: true, price: 61000, amt: 0.03, reduceOnly: true, tif: "Alo", cloid: "0x00000000000000000000000000000003"})}}}}})
	if od.ID != "556" || od.Amount != 0.03 || od.Price != 61000 || od.Type != banexg.OdTypeLimit {
		t.Fatalf("edit %+v", od)
	}
	// size and price default to the existing order
	if _, err = exg.EditOrder("BTC/USDC:USDC", "555", "", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	contains(t, f.lastExchange(t), `"p":"60000","s":"0.02"`)
	f.info["orderStatus"] = `{"status":"unknownOid"}`
	if _, err = exg.EditOrder("BTC/USDC:USDC", "9", "", 1, 1, nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("unknown: %v", err)
	}
}

func TestLeverageAndMarginMode(t *testing.T) {
	f := newFake(t)
	f.exchange = `{"status":"ok","response":{"type":"default"}}`
	exg := newTestExg(t, f, nil)
	res, err := exg.SetLeverage(10, "BTC/USDC:USDC", nil)
	if err != nil || res["leverage"] != 10 || res["marginMode"] != banexg.MarginCross {
		t.Fatalf("leverage %v %v", res, err)
	}
	checkSent(t, f, omap{{"type", "updateLeverage"}, {"asset", 0}, {"isCross", true}, {"leverage", 10}})
	if cur, _ := exg.GetLeverage("BTC/USDC:USDC", 0, ""); cur != 10 {
		t.Fatalf("cached leverage %v", cur)
	}
	if _, err = exg.SetLeverage(5, "ETH/USDC:USDC", map[string]interface{}{banexg.ParamMarginMode: "isolated"}); err != nil {
		t.Fatal(err)
	}
	checkSent(t, f, omap{{"type", "updateLeverage"}, {"asset", 1}, {"isCross", false}, {"leverage", 5}})
	// margin mode needs a leverage: cached one, explicit one, or an error
	if _, err = exg.SetMarginMode("BTC/USDC:USDC", "isolated", nil); err != nil {
		t.Fatal(err)
	}
	checkSent(t, f, omap{{"type", "updateLeverage"}, {"asset", 0}, {"isCross", false}, {"leverage", 10}})
	if _, err = exg.SetLeverage(3, "BTC/USDC:USDC", nil); err != nil { // remembered mode applies
		t.Fatal(err)
	}
	checkSent(t, f, omap{{"type", "updateLeverage"}, {"asset", 0}, {"isCross", false}, {"leverage", 3}})
	if _, err = exg.SetMarginMode("kPEPE/USDC:USDC", "cross", nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("needs leverage: %v", err)
	}
	if _, err = exg.SetMarginMode("kPEPE/USDC:USDC", "cross", map[string]interface{}{banexg.ParamLeverage: 4.0}); err != nil {
		t.Fatal(err)
	}
	if _, err = exg.SetMarginMode("PURR/USDC", "cross", map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot}); err == nil {
		t.Fatal("spot has no margin mode")
	}
	if _, err = exg.SetLeverage(0, "BTC/USDC:USDC", nil); err == nil {
		t.Fatal("invalid leverage")
	}
	var _ banexg.MarginModeSetter = exg
}

func TestVaultAndExpiry(t *testing.T) {
	f := newFake(t)
	f.exchange = restingRsp
	vault := "0x1719884eb866cb12b2287399b15f7db5e7d775ea"
	exg := newTestExg(t, f, map[string]interface{}{OptVaultAddress: vault, OptExpiresAfter: int64(60000)})
	before := exg.MilliSeconds()
	if _, err := exg.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 60000, nil); err != nil {
		t.Fatal(err)
	}
	want := orderAction([]interface{}{orderWire(t, orderSpec{asset: 0, isBuy: true, price: 60000, amt: 0.01, tif: "Gtc"})}, "na")
	sent := checkSent(t, f, want)
	if sent.VaultAddress == nil || *sent.VaultAddress != vault || sent.ExpiresAfter < uint64(before+60000) {
		t.Fatalf("envelope %+v", sent)
	}
	// per call overrides
	if _, err := exg.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 60000, map[string]interface{}{ParamVaultAddress: "", ParamExpiresAfter: int64(1900000000000)}); err != nil {
		t.Fatal(err)
	}
	if sent = checkSent(t, f, want); sent.ExpiresAfter != 1900000000000 {
		t.Fatalf("expiresAfter %d", sent.ExpiresAfter)
	}
}

func TestSigningRequiresSecretAndTradeFlag(t *testing.T) {
	f := newFake(t)
	f.exchange = restingRsp
	exg := newTestExg(t, f, map[string]interface{}{banexg.OptApiSecret: ""})
	_, err := exg.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 60000, nil)
	if err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("no secret: %v", err)
	}
	exg = newTestExg(t, f, map[string]interface{}{banexg.OptNoTrade: true})
	if _, err = exg.CreateOrder("BTC/USDC:USDC", "limit", "buy", 0.01, 60000, nil); err == nil || err.Code != errs.CodeNoTrade {
		t.Fatalf("no trade: %v", err)
	}
	if len(f.exchReqs) != 0 {
		t.Fatal("nothing may be sent")
	}
}

func TestOnchainActions(t *testing.T) {
	f := newFake(t)
	f.exchange = `{"status":"ok","response":{"type":"default"}}`
	exg := newTestExg(t, f, nil)
	var _ banexg.OnchainExchange = exg
	w := mustWallet(t)
	if exg.WalletAddress() != w.Address() || exg.AccountAddress() != testAccount {
		t.Fatalf("addresses %s %s", exg.WalletAddress(), exg.AccountAddress())
	}
	userSig := func(typ string, action omap) {
		t.Helper()
		var sent sentBody
		if err := json.Unmarshal([]byte(f.lastExchange(t)), &sent); err != nil {
			t.Fatal(err)
		}
		chain := append(append(omap{}, action...), kv{"signatureChainId", "0x66eee"}, kv{"hyperliquidChain", "Testnet"})
		want, err := signUser(w, userSignedTypes[typ], chain)
		if err != nil {
			t.Fatal(err)
		}
		checkSig(t, typ, onchain.Signature{R: sent.Signature.R, S: sent.Signature.S, V: sent.Signature.V}, want.R, want.S, want.V)
		if sent.VaultAddress != nil || sent.ExpiresAfter != 0 {
			t.Fatalf("user signed action must not carry vault/expiry: %+v", sent)
		}
	}
	agent := "0xAbCdEf0123456789012345678901234567890123"
	if _, err := exg.ApproveAgent(agent, "bot", nil); err != nil {
		t.Fatal(err)
	}
	var sent sentBody
	_ = json.Unmarshal([]byte(f.lastExchange(t)), &sent)
	userSig("approveAgent", omap{{"type", "approveAgent"}, {"agentAddress", strings.ToLower(agent)}, {"agentName", "bot"}, {"nonce", sent.Nonce}})
	if _, err := exg.ApproveAgent(agent, "", nil); err != nil { // unnamed: signed with "", sent without the field
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(f.lastExchange(t)), &sent)
	if strings.Contains(f.lastExchange(t), "agentName") {
		t.Fatalf("empty agent name must be omitted: %s", f.lastExchange(t))
	}
	userSig("approveAgent", omap{{"type", "approveAgent"}, {"agentAddress", strings.ToLower(agent)}, {"agentName", ""}, {"nonce", sent.Nonce}})

	if _, err := exg.TransferInternal("USDC", 12.5, "spot", "perp", nil); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(f.lastExchange(t)), &sent)
	contains(t, f.lastExchange(t), `"amount":"12.5","toPerp":true`)
	userSig("usdClassTransfer", omap{{"type", "usdClassTransfer"}, {"amount", "12.5"}, {"toPerp", true}, {"nonce", sent.Nonce}})
	if _, err := exg.TransferInternal("USDC", 1, "perp", "spot", nil); err != nil {
		t.Fatal(err)
	}
	contains(t, f.lastExchange(t), `"toPerp":false`)

	dest := "0x5e9ee1089755c3435139848e47e6635505d5a13a"
	if _, err := exg.Withdraw("USDC", 100, dest, nil); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(f.lastExchange(t)), &sent)
	contains(t, f.lastExchange(t), `"type":"withdraw3"`)
	userSig("withdraw3", omap{{"type", "withdraw3"}, {"destination", dest}, {"amount", "100"}, {"time", sent.Nonce}})
	if _, err := exg.Withdraw("USDC", 1.5, dest, map[string]interface{}{ParamInternal: true}); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(f.lastExchange(t)), &sent)
	userSig("usdSend", omap{{"type", "usdSend"}, {"destination", dest}, {"amount", "1.5"}, {"time", sent.Nonce}})

	for _, fn := range []func() *errs.Error{
		func() *errs.Error { _, e := exg.Withdraw("ETH", 1, dest, nil); return e },
		func() *errs.Error { _, e := exg.Withdraw("USDC", 1, "0x123", nil); return e },
		func() *errs.Error { _, e := exg.TransferInternal("BTC", 1, "spot", "perp", nil); return e },
		func() *errs.Error { _, e := exg.TransferInternal("USDC", 1, "perp", "perp", nil); return e },
	} {
		if fn() == nil {
			t.Fatal("expected validation error")
		}
	}
	// sub-account: vault goes into the usdClassTransfer amount text, not into the envelope
	exg = newTestExg(t, f, map[string]interface{}{OptVaultAddress: "0x1719884eb866cb12b2287399b15f7db5e7d775ea"})
	if _, err := exg.TransferInternal("USDC", 2, "spot", "perp", nil); err != nil {
		t.Fatal(err)
	}
	contains(t, f.lastExchange(t), `"amount":"2 subaccount:0x1719884eb866cb12b2287399b15f7db5e7d775ea"`)
	if strings.Contains(f.lastExchange(t), "vaultAddress\":\"0x") {
		t.Fatal("vault must not be sent for usdClassTransfer")
	}
	// other user-signed actions never carry the vault either
	if _, err := exg.Withdraw("USDC", 100, dest, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.lastExchange(t), "vaultAddress\":\"0x") {
		t.Fatal("vault must not be sent for withdraw3")
	}
}

func TestLimitOrderNeedsPrice(t *testing.T) {
	f := newFake(t)
	f.info["allMids"] = `{"BTC":"60000"}`
	exg := newTestExg(t, f, nil)
	for _, odType := range []string{banexg.OdTypeLimit, banexg.OdTypeTakeProfitLimit} {
		_, err := exg.CreateOrder("BTC/USDC:USDC", odType, banexg.OdSideBuy, 0.01, 0, map[string]interface{}{banexg.ParamTriggerPrice: 59000.0})
		if err == nil || err.Code != errs.CodeParamRequired {
			t.Fatalf("%s without price must not become a market order: %v", odType, err)
		}
	}
	if len(f.exchReqs) != 0 {
		t.Fatalf("nothing may be sent: %v", f.exchReqs)
	}
}
