package backpack

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "getTime"
)

var _ banexg.ServerClockFetcher = (*Backpack)(nil)

// FetchServerTime reads the venue clock. X-Timestamp must be within X-Window (default 5 s) of it.
// https://docs.backpack.exchange/#tag/System/operation/get_time
func (e *Backpack) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "", time.Millisecond, params)
}
