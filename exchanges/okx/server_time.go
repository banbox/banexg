package okx

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "publicGetTime"
)

var _ banexg.ServerClockFetcher = (*OKX)(nil)

// FetchServerTime reads the venue clock. Signed requests may differ from it by 30 s at most.
// https://www.okx.com/docs-v5/en/#public-data-rest-api-get-system-time
func (e *OKX) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "data.0.ts", time.Millisecond, params)
}
