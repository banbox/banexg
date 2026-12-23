package dydx

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "time"
)

var _ banexg.ServerClockFetcher = (*Dydx)(nil)

// FetchServerTime reads the venue clock. Stateful and conditional orders expire at a block time (goodTilBlockTime).
// https://docs.dydx.xyz/indexer-client/http (GET /v4/time)
func (e *Dydx) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "epoch", time.Second, params)
}
