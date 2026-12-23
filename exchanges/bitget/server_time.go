package bitget

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "publicGetTime"
)

var _ banexg.ServerClockFetcher = (*Bitget)(nil)

// FetchServerTime reads the venue clock. ACCESS-TIMESTAMP may differ from it by 30 s at most.
// https://www.bitget.com/docs/classic/rest-api
func (e *Bitget) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "data.serverTime", time.Millisecond, params)
}
