package zerodha

import (
	"sync"

	"github.com/banbox/banexg/errs"
)

// Order quotas of Kite Connect (https://kite.trade/docs/connect/v3/exceptions/#api-rate-limit): at most 400 orders
// per minute and 5000 per day per API key, and 25 modifications per order. The root rate limiter only spaces
// requests (10 orders per second), so these are counted locally and refused before they are sent.
const (
	maxOrdersPerMin = 400
	maxOrdersPerDay = 5000
	maxModifies     = 25
)

type orderQuota struct {
	mu     sync.Mutex
	recent []int64        // ms of the orders placed in the last minute
	day    string         // IST date the counters below belong to
	today  int            // orders placed today
	mods   map[string]int // order id -> modifications today
}

func (q *orderQuota) rollDay(now int64) {
	if day := fmtIST(now)[:10]; day != q.day {
		q.day, q.today, q.mods = day, 0, map[string]int{}
	}
}

// place counts an order about to be placed, or refuses it when a quota is used up.
func (q *orderQuota) place(now int64) *errs.Error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.rollDay(now)
	for len(q.recent) > 0 && q.recent[0] <= now-60000 {
		q.recent = q.recent[1:]
	}
	if len(q.recent) >= maxOrdersPerMin {
		return errs.NewMsg(errs.CodeRateLimit, "zerodha allows %d orders per minute", maxOrdersPerMin)
	}
	if q.today >= maxOrdersPerDay {
		return errs.NewMsg(errs.CodeRateLimit, "zerodha allows %d orders per day", maxOrdersPerDay)
	}
	q.recent = append(q.recent, now)
	q.today++
	return nil
}

// modify counts a modification of the order, or refuses it past the per-order limit (cancel and place again).
func (q *orderQuota) modify(now int64, id string) *errs.Error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.rollDay(now)
	if q.mods[id] >= maxModifies {
		return errs.NewMsg(errs.CodeRateLimit, "zerodha allows %d modifications per order, cancel order %s and place it again", maxModifies, id)
	}
	q.mods[id]++
	return nil
}
