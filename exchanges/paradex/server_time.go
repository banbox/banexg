package paradex

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.ServerClockFetcher = (*Paradex)(nil)

// FetchServerTime reads the venue clock from its public time endpoint.
func (e *Paradex) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.RequestServerTime(MethodServerTime, params, "server_time")
}
