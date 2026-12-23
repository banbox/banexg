package banexg

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

/*
Venue clock. Venues reject signed requests whose timestamp is too far from their own clock, so request timestamps,
nonces and expiries are taken from VenueMilliSeconds: MilliSeconds plus the offset to the venue clock. An adapter
with a public time endpoint implements ServerClockFetcher (usually through ServerTimeBy) and nothing else: the base
measures the offset before the first signed request, again every clockTTL, and at once when the venue rejects a
timestamp (ClockRejects). Data stamped on the host (TimeStamp with LocalStamp) stays on MilliSeconds.
*/

const (
	clockTTL     = 10 * time.Minute
	clockRetry   = 30 * time.Second // after a failed measurement
	clockTimeout = 5 * time.Second
	clockSlowMS  = 500
)

// clockSyncKey marks the context of the base's own time request: it does not wait for a request slot of the host,
// which the request being signed may be holding.
type clockSyncKey struct{}

type venueClock struct {
	off      bool // OptTimeSync false
	mu       sync.Mutex
	next     time.Time    // host time of the next measurement
	offset   atomic.Int64 // venue clock minus host clock, ms
	measured atomic.Bool
}

// VenueMilliSeconds is the current time on the venue's clock, for request timestamps, nonces and expiries. It equals
// MilliSeconds for venues without a time endpoint, with a fixed Clock and during ws replay.
func (e *Exchange) VenueMilliSeconds() int64 {
	if e.Clock == nil && e.WsDecoder == nil {
		e.syncClock(context.Background(), false)
	}
	return e.MilliSeconds() + e.clock.offset.Load()
}

// ClockOffset is the measured venue clock minus the host clock in ms; ok is false before a measurement succeeded.
func (e *Exchange) ClockOffset() (offsetMS int64, ok bool) {
	return e.clock.offset.Load(), e.clock.measured.Load()
}

// syncClock measures the offset when it is due (force: now, unless one was measured within the last second).
func (e *Exchange) syncClock(parent context.Context, force bool) {
	fetcher, ok := e.Self.(ServerClockFetcher)
	if !ok || e.NetDisable || e.clock.off {
		return
	}
	c := &e.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	wait := time.Until(c.next)
	if wait > 0 && (!force || wait > clockTTL-time.Second) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithValue(parent, clockSyncKey{}, true), clockTimeout)
	defer cancel()
	var best int64 = -1 // round trip of the kept sample
	// a slow round trip (a new connection) makes the midpoint a poor estimate: ask once more and keep the faster
	for range 2 {
		before := e.MilliSeconds()
		venueMS, err := fetcher.FetchServerTime(map[string]interface{}{ParamContext: ctx, ParamRetry: 0})
		after := e.MilliSeconds()
		if err != nil {
			if best >= 0 {
				break
			}
			c.next = time.Now().Add(clockRetry)
			log.Warn("read venue clock fail", zap.String("exg", e.Name), zap.String("err", err.Short()))
			return
		}
		if rtt := after - before; best < 0 || rtt < best {
			best = rtt
			// the venue read its clock about half a round trip after the request left
			c.offset.Store(venueMS - (before+after)/2)
		}
		if best < clockSlowMS {
			break
		}
	}
	c.measured.Store(true)
	c.next = time.Now().Add(clockTTL)
}

// clockError turns the venue's refusal of a request timestamp into CodeClockSkew after measuring the clock again;
// nil when err is something else. content is the response body.
func (e *Exchange) clockError(content string, err *errs.Error) *errs.Error {
	text := content
	if err != nil {
		text += " " + err.Message()
	} else if len(text) > 2000 { // a refusal is a short envelope, not a data page
		return nil
	}
	text = strings.ToLower(text)
	for _, word := range e.ClockRejects {
		// an answer not already known to be an error is matched by JSON fragments only (a code field): words could
		// be data of a successful order
		if err == nil && !strings.Contains(word, `"`) || !strings.Contains(text, word) {
			continue
		}
		e.syncClock(context.Background(), true)
		measured := "the venue offers no time endpoint to correct it"
		if off, ok := e.ClockOffset(); ok {
			measured = "measured offset " + strconv.FormatInt(off, 10) + " ms"
		}
		reason := content
		if err != nil {
			reason = err.Message()
		}
		return errs.NewMsg(errs.CodeClockSkew, "%s refused the request time, the local clock differs from the venue's "+
			"(%s); synchronise the host clock (NTP): %s", e.Name, measured, reason[:min(len(reason), 500)])
	}
	return nil
}

// ServerTimeBy implements ServerClockFetcher for a public endpoint answering JSON: path is the dot separated way to
// the time in the answer (a number indexes an array) and unit what a plain number counts. A whole number of seconds
// is taken as the middle of its second; RFC3339 strings are accepted. params: ParamContext, ParamRetry.
func (e *Exchange) ServerTimeBy(method, path string, unit time.Duration, params map[string]interface{}) (int64, *errs.Error) {
	args := utils.SafeParams(params)
	tryNum := utils.PopMapVal(args, ParamRetry, 1)
	rsp := e.RequestApiRetry(context.Background(), method, args, tryNum)
	if rsp.Error != nil {
		return 0, rsp.Error
	}
	return parseServerTime(rsp.Content, path, unit)
}

func parseServerTime(content, path string, unit time.Duration) (int64, *errs.Error) {
	val := json.RawMessage(content)
	if path != "" {
		for _, key := range strings.Split(path, ".") {
			if idx, err := strconv.Atoi(key); err == nil {
				var list []json.RawMessage
				if err_ := json.Unmarshal(val, &list); err_ != nil || idx >= len(list) {
					val = nil
					break
				}
				val = list[idx]
				continue
			}
			var obj map[string]json.RawMessage
			if err_ := json.Unmarshal(val, &obj); err_ != nil {
				val = nil
				break
			}
			val = obj[key]
		}
	}
	text := strings.Trim(strings.TrimSpace(string(val)), `"`)
	if num, err := strconv.ParseInt(text, 10, 64); err == nil && num > 0 {
		ms := num * int64(unit) / int64(time.Millisecond)
		if unit == time.Second {
			ms += 500
		} else if unit < time.Millisecond {
			ms = num / int64(time.Millisecond/unit)
		}
		return ms, nil
	}
	if num, err := strconv.ParseFloat(text, 64); err == nil && num > 0 {
		return int64(num * float64(unit) / float64(time.Millisecond)), nil
	}
	if t, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return t.UnixMilli(), nil
	}
	return 0, errs.NewMsg(errs.CodeUnmarshalFail, "no server time at %q in %.200s", path, content)
}
