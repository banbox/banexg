package hyperliquid

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var _ banexg.ServerClockFetcher = (*Hyperliquid)(nil)

// FetchServerTime reads the venue clock. The venue documents no time endpoint; info type exchangeStatus
// (undocumented) carries one. Nonces allow days of difference, expiresAfter does not.
// https://hyperliquid.gitbook.io/hyperliquid-docs/for-developers/api/nonces-and-api-wallets
func (e *Hyperliquid) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	args := utils.SafeParams(params)
	args["type"] = "exchangeStatus"
	return e.ServerTimeBy(MethodInfo, "time", time.Millisecond, args)
}
