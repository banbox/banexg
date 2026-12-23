package bybit

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var _ banexg.ServerClockFetcher = (*Bybit)(nil)

// FetchServerTime reads the venue clock. A timestamp must lie in [server - recvWindow, server + 1000 ms).
// https://bybit-exchange.github.io/docs/v5/market/time and /docs/v5/guide
func (e *Bybit) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodPublicGetV5MarketTime, "time", time.Millisecond, params)
}
