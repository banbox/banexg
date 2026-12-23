package edgex

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "getServerTime"
)

var _ banexg.ServerClockFetcher = (*Edgex)(nil)

// FetchServerTime reads the venue clock. X-edgeX-Timestamp may differ by 60 s.
// https://edgex-1.gitbook.io/edgex-documentation/api-v2/public-api/metadata-api
func (e *Edgex) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "data.timeMillis", time.Millisecond, params)
}
