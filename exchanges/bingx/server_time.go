package bingx

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	MethodServerTime = "swapServerTime"
)

var _ banexg.ServerClockFetcher = (*BingX)(nil)

// FetchServerTime reads the venue clock. timestamp may differ by recvWindow (at most 5 s). The swap endpoint counts ms, the spot one seconds.
// https://github.com/BingX-API/api-ai-skills (skills/references/authentication.md)
func (e *BingX) FetchServerTime(params map[string]interface{}) (int64, *errs.Error) {
	return e.ServerTimeBy(MethodServerTime, "data.serverTime", time.Millisecond, params)
}
