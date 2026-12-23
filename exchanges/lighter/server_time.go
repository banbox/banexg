package lighter

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "status"
	HostRoot         = "root"
)

var _ banexg.ServerClockFetcher = (*Lighter)(nil)

// FetchServerTime reads the venue clock. Transactions expire (ExpiredAt) and auth tokens are dated in venue time.
// https://docs.lighter.xyz/api/system/status
func (e *Lighter) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "timestamp", time.Second, params)
}
