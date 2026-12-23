package grvt

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "serverTime"
)

var _ banexg.ServerClockFetcher = (*Grvt)(nil)

// FetchServerTime reads the venue clock. Order and wallet signatures carry an expiration in venue time.
// https://api-docs.grvt.io/ (market-data /time)
func (e *Grvt) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "server_time", time.Millisecond, params)
}
