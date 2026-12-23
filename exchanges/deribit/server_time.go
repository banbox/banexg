package deribit

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "publicGetTime"
)

var _ banexg.ServerClockFetcher = (*Deribit)(nil)

// FetchServerTime reads the venue clock. Signatures are valid for 60 s.
// https://docs.deribit.com/api-reference/supporting/public-get_time
func (e *Deribit) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "result", time.Millisecond, params)
}
