package paradex

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "systemTime"
)

var _ banexg.ServerClockFetcher = (*Paradex)(nil)

// FetchServerTime reads the venue clock. Auth and order signatures carry their time.
// https://docs.paradex.trade/api/prod/system/get-time-unix-milliseconds
func (e *Paradex) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "server_time", time.Millisecond, params)
}
