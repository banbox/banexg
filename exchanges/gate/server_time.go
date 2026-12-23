package gate

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "spotGetTime"
)

var _ banexg.ServerClockFetcher = (*Gate)(nil)

// FetchServerTime reads the venue clock. The Timestamp header counts seconds and may differ by 60 s.
// https://www.gate.com/docs/developers/apiv4/#get-server-current-time
func (e *Gate) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "server_time", time.Millisecond, params)
}
