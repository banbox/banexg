package coinbase

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "getServerTime"
)

var _ banexg.ServerClockFetcher = (*Coinbase)(nil)

// FetchServerTime reads the venue clock. The JWT of a request carries nbf/exp in venue seconds.
// https://docs.cdp.coinbase.com/api-reference/advanced-trade-api/rest-api/public/get-server-time
func (e *Coinbase) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "epochMillis", time.Millisecond, params)
}
