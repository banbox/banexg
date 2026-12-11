package banexg

import (
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestParseOrderOpts(t *testing.T) {
	e := &Exchange{ExgInfo: &ExgInfo{Name: "x"}}
	stock := &Market{Asset: AssetStock}
	args := map[string]interface{}{
		ParamClientOrderId: "c1", ParamTimeInForce: "ioc", ParamReduceOnly: true, ParamTriggerPrice: 9.5,
		ParamPositionSide: "LONG", "keep": 1,
	}
	o, err := e.ParseOrderOpts(args, stock, OrdClientID|OrdTif|OrdReduceOnly|OrdTrigger|OrdPosSide)
	if err != nil {
		t.Fatal(err)
	}
	if o.ClientOrderID != "c1" || o.TimeInForce != "IOC" || !o.ReduceOnly || o.TriggerPrice != 9.5 || o.PositionSide != PosSideLong {
		t.Fatalf("%+v", o)
	}
	if len(args) != 1 || args["keep"] != 1 {
		t.Fatalf("only unknown keys stay in args: %v", args)
	}
	if o, _ = e.ParseOrderOpts(map[string]interface{}{}, stock, OrdTifDefault); o.TimeInForce != TimeInForceDay {
		t.Fatalf("default tif %q", o.TimeInForce)
	}
	if o, _ = e.ParseOrderOpts(map[string]interface{}{}, stock, OrdTif); o.TimeInForce != "" {
		t.Fatalf("no default without OrdTifDefault: %q", o.TimeInForce)
	}
	if o, _ = e.ParseOrderOpts(map[string]interface{}{}, stock, 0); o.TimeInForce != "" {
		t.Fatalf("tif unsupported: %q", o.TimeInForce)
	}
	// unsupported options are explicit errors, a zero value (reduceOnly=false) is not a request
	if _, err = e.ParseOrderOpts(map[string]interface{}{ParamPostOnly: true}, stock, OrdTif); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("postOnly unsupported: %v", err)
	}
	// post-only spellings become PostOnly, which excludes IOC/FOK; numeric position ids are accepted
	if o, err = e.ParseOrderOpts(map[string]interface{}{ParamTimeInForce: "gtx"}, stock, OrdTif|OrdPostOnly); err != nil || !o.PostOnly || o.TimeInForce != "" {
		t.Fatalf("GTX: %v %+v", err, o)
	}
	if _, err = e.ParseOrderOpts(map[string]interface{}{ParamTimeInForce: TimeInForceIOC, ParamPostOnly: true}, stock, OrdTif|OrdPostOnly); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("postOnly+IOC: %v", err)
	}
	if o, err = e.ParseOrderOpts(map[string]interface{}{ParamPositionId: int64(502)}, stock, OrdPosID); err != nil || o.PositionID != "502" {
		t.Fatalf("numeric positionId: %v %+v", err, o)
	}
	if _, err = e.ParseOrderOpts(map[string]interface{}{ParamReduceOnly: false}, stock, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = e.ParseOrderOpts(map[string]interface{}{ParamTriggerPrice: "nine"}, stock, OrdTrigger); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("wrong type: %v", err)
	}
	// stop loss / take profit need OrdSLTP, a trigger price alone does not allow them
	if _, err = e.ParseOrderOpts(map[string]interface{}{ParamStopLossPrice: 8.0}, stock, OrdTrigger); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("stopLoss needs OrdSLTP: %v", err)
	}
	if o, err = e.ParseOrderOpts(map[string]interface{}{ParamTakeProfitPrice: 12.0}, stock, OrdSLTP); err != nil || o.TakeProfitPrice != 12 {
		t.Fatalf("OrdSLTP: %v %+v", err, o)
	}
	// session, goodTillDate (any numeric type) and positionId
	args = map[string]interface{}{ParamSession: OrdSessionExt, ParamGoodTillDate: 1740996000000.0, ParamPositionId: "p1"}
	if o, err = e.ParseOrderOpts(args, stock, OrdSession|OrdGTD|OrdPosID); err != nil || o.Session != OrdSessionExt ||
		o.GoodTillDate != 1740996000000 || o.PositionID != "p1" || len(args) != 0 {
		t.Fatalf("session opts: %+v %v %v", o, err, args)
	}
	if o, err = e.ParseOrderOpts(map[string]interface{}{ParamGoodTillDate: 5}, stock, OrdGTD); err != nil || o.GoodTillDate != 5 {
		t.Fatalf("int gtd: %+v %v", o, err)
	}
	if _, err = e.ParseOrderOpts(map[string]interface{}{ParamSession: "bogus"}, stock, OrdSession); err == nil || err.Code != errs.CodeParamInvalid {
		t.Fatalf("invalid session: %v", err)
	}
	for _, k := range []string{ParamSession, ParamGoodTillDate, ParamPositionId} {
		v := map[string]interface{}{ParamSession: OrdSessionAll, ParamGoodTillDate: int64(1), ParamPositionId: "p"}[k]
		if _, err = e.ParseOrderOpts(map[string]interface{}{k: v}, stock, 0); err == nil || err.Code != errs.CodeNotSupport {
			t.Fatalf("%s unsupported: %v", k, err)
		}
	}
}

// A hedged order may carry both ParamOffset and ParamPositionSide: the venue keeps the one it has a field for.
func TestParseOrderOptsHedgeOffsetAndPositionSide(t *testing.T) {
	e := &Exchange{ExgInfo: &ExgInfo{Name: "x"}}
	mk := func() map[string]interface{} {
		return map[string]interface{}{ParamOffset: OffsetCloseToday, ParamPositionSide: PosSideLong}
	}
	o, err := e.ParseOrderOpts(mk(), &Market{}, OrdPosSide)
	if err != nil || o.PositionSide != PosSideLong || o.Offset != "" {
		t.Fatalf("position-side venue: %+v %v", o, err)
	}
	o, err = e.ParseOrderOpts(mk(), &Market{}, OrdOffset)
	if err != nil || o.Offset != OffsetCloseToday || o.PositionSide != "" {
		t.Fatalf("offset venue: %+v %v", o, err)
	}
	o, err = e.ParseOrderOpts(mk(), &Market{}, OrdOffset|OrdPosSide)
	if err != nil || o.Offset != OffsetCloseToday || o.PositionSide != PosSideLong {
		t.Fatalf("venue with both: %+v %v", o, err)
	}
	if _, err = e.ParseOrderOpts(mk(), &Market{}, 0); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("a venue with neither must refuse: %v", err)
	}
	// a lone option is never dropped
	if _, err = e.ParseOrderOpts(map[string]interface{}{ParamOffset: OffsetOpen}, &Market{}, OrdPosSide); err == nil {
		t.Fatal("a lone unsupported offset must still be refused")
	}
}
