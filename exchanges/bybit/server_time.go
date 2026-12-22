package bybit

import (
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.ServerClockFetcher = (*Bybit)(nil)

// FetchServerTime reads the venue clock from its public time endpoint.
func (e *Bybit) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.RequestServerTime(MethodPublicGetV5MarketTime, params, "time")
}
