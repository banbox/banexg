package kraken

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "futServerTime"
)

var _ banexg.ServerClockFetcher = (*Kraken)(nil)

// FetchServerTime reads the venue clock. Spot and Futures sign an increasing nonce, not a checked time; the Futures answers
// carry serverTime with milliseconds (the Spot time endpoint counts seconds only).
// https://docs.kraken.com/api-reference/market-data/get-server-time and /exchange/guides/futures/rest
func (e *Kraken) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "serverTime", time.Millisecond, params)
}
