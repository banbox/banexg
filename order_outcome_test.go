package banexg

import (
	"testing"

	"github.com/banbox/banexg/errs"
)

func TestOrderSendCheck(t *testing.T) {
	for _, c := range []struct {
		sent     bool
		in, want int
	}{
		{false, errs.CodeUnmarshalFail, errs.CodeUnmarshalFail},
		{true, errs.CodeUnmarshalFail, errs.CodeExecutionUnknown},
		{true, errs.CodeInvalidResponse, errs.CodeExecutionUnknown},
		{true, errs.CodeExecutionUnknown, errs.CodeExecutionUnknown},
		{true, errs.CodeOrderRejected, errs.CodeOrderRejected},
		{true, errs.CodeRateLimit, errs.CodeRateLimit},
	} {
		var send OrderSend
		if c.sent {
			send.Mark("c1")
		}
		err := errs.NewMsg(c.in, "x")
		send.Check(&err)
		info, ok := UnknownOrderOf(err)
		if err.Code != c.want || ok != (c.want == errs.CodeExecutionUnknown) || ok && info.ClientOrderID != "c1" {
			t.Errorf("sent=%v code %d: %v", c.sent, c.in, err)
		}
	}
	risky := &Entry{Risky: true}
	for _, body := range []string{"<html>", ""} {
		if err := unreadableTrade(risky, body, errs.NewMsg(errs.CodeExchangeError, "x")); err.Code != errs.CodeExecutionUnknown {
			t.Errorf("unreadable %q: %v", body, err)
		}
		if err := unreadableTrade(&Entry{}, body, errs.NewMsg(errs.CodeUnmarshalFail, "x")); err.Code != errs.CodeUnmarshalFail {
			t.Errorf("reads are unchanged: %v", err)
		}
	}
	if err := unreadableTrade(risky, `{"code":1}`, errs.NewMsg(errs.CodeInsufficientFunds, "x")); err.Code != errs.CodeInsufficientFunds {
		t.Errorf("readable refusal: %v", err)
	}
}
