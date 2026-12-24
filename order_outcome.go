package banexg

import (
	"errors"

	"github.com/banbox/banexg/errs"
)

/*
Outcome of an order placing call. Once the request may have reached the venue, a failure that does not prove a
refusal (no answer, 5xx, an answer that cannot be decoded) is errs.CodeExecutionUnknown with *OrderUnknown as
Error.Data: the order may exist. Such a call is never to be repeated as a new order; look it up by the client order
id first.
*/

// OrderUnknown is the Error.Data of a CodeExecutionUnknown error returned by CreateOrder.
type OrderUnknown struct {
	ClientOrderID string // the id the request carried, "" when it carried none
}

// UnknownOrderOf returns the OrderUnknown of an error whose order may exist.
func UnknownOrderOf(err error) (*OrderUnknown, bool) {
	var e *errs.Error
	if !errors.As(err, &e) || e == nil || e.Code != errs.CodeExecutionUnknown {
		return nil, false
	}
	res, ok := e.Data.(*OrderUnknown)
	return res, ok
}

// OrderSend classifies the errors of CreateOrder. An adapter defers Check with its named error result and calls
// Mark right before the first request that places the order; errors raised before that pass unchanged.
type OrderSend struct {
	clientID string
	sent     bool
}

// Mark records that the order request is about to leave with this client order id.
func (s *OrderSend) Mark(clientOrderID string) {
	s.sent, s.clientID = true, clientOrderID
}

// Check rewrites the error of a sent order: decoding failures become CodeExecutionUnknown and every unknown outcome
// carries *OrderUnknown. Venue refusals keep their code.
func (s *OrderSend) Check(err **errs.Error) {
	old := *err
	if !s.sent || old == nil {
		return
	}
	switch old.Code {
	case errs.CodeExecutionUnknown:
	case errs.CodeUnmarshalFail, errs.CodeInvalidResponse:
	default:
		return
	}
	res := errs.NewMsg(errs.CodeExecutionUnknown, "the order may exist (client order id %q), look it up before "+
		"placing it again: %s", s.clientID, old.Message())
	res.Data = &OrderUnknown{ClientOrderID: s.clientID}
	*err = res
}
