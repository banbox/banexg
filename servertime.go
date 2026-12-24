package banexg

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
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
measures the offset before the first signed request, again every clockTTL, and when the venue rejects a timestamp
(ClockRejects). Data stamped on the host (TimeStamp with LocalStamp) stays on MilliSeconds.

A measurement is the median of several samples, each compensated by half its round trip. It is not believed when an
answer is not a plausible time, the venue clock goes back or the samples disagree; an offset (or a change of it)
above clockSuspectMS must be confirmed by a second round, and above clockMaxMS it is never believed. A rejected
measurement keeps the last good offset (none: the host clock).

Only the first measurement of an instance is waited for. Later ones run in the background, and a request that
reduces risk (cancel, reduce-only) never waits for any.
*/

const (
	clockTTL     = 10 * time.Minute
	clockRetry   = 30 * time.Second // after a failed measurement
	clockTimeout = 5 * time.Second  // of a whole measurement

	clockSamples   = 3
	clockSpreadMS  = 2000       // samples of a round must agree within this plus their slowest round trip
	clockSuspectMS = 30_000     // a larger offset or change needs a confirming round
	clockMaxMS     = 86_400_000 // never believed: the host clock or the answer is broken

	minVenueMS = 1_577_836_800_000 // 2020-01-01: smaller "times" are seconds, zero or garbage
	maxVenueMS = 4_102_444_800_000 // 2100-01-01
)

// clockSyncKey marks the context of the base's own time request: it does not wait for a request slot of the host,
// which the request being signed may be holding.
type clockSyncKey struct{}

type venueClock struct {
	off      bool // OptTimeSync false
	mu       sync.Mutex
	next     time.Time     // host time of the next measurement
	flight   chan struct{} // closed when the running measurement ends
	failure  *errs.Error   // why the last measurement was not believed
	noWait   atomic.Bool   // set by the first finished measurement and by risk reducing requests
	offset   atomic.Int64  // venue clock minus host clock, ms
	measured atomic.Bool
}

// VenueMilliSeconds is the current time on the venue's clock, for request timestamps, nonces and expiries. It equals
// MilliSeconds for venues without a time endpoint, with a fixed Clock, during ws replay and while no trustworthy
// offset is known. It blocks only while the first measurement of the instance runs.
func (e *Exchange) VenueMilliSeconds() int64 {
	if e.Clock == nil && e.WsDecoder == nil {
		e.syncClock(context.Background(), false, !e.clock.noWait.Load())
	}
	return e.MilliSeconds() + e.clock.offset.Load()
}

// ClockOffset is the measured venue clock minus the host clock in ms; ok is false before a measurement succeeded.
func (e *Exchange) ClockOffset() (offsetMS int64, ok bool) {
	return e.clock.offset.Load(), e.clock.measured.Load()
}

// SyncClock returns the venue clock offset, measuring it when it is due and none is known. The error is
// CodeClockSkew while no trustworthy offset exists (the venue offers none, or its answers were not believed).
func (e *Exchange) SyncClock(ctx context.Context) (int64, *errs.Error) {
	e.syncClock(ctx, false, !e.clock.measured.Load())
	if off, ok := e.ClockOffset(); ok {
		return off, nil
	}
	e.clock.mu.Lock()
	defer e.clock.mu.Unlock()
	reason := "no measurement finished"
	if e.clock.failure != nil {
		reason = e.clock.failure.Message()
	} else if _, ok := e.Self.(ServerClockFetcher); !ok {
		reason = "the venue offers no time endpoint"
	}
	return 0, errs.NewMsg(errs.CodeClockSkew, "%s has no trustworthy venue clock offset: %s", e.Name, reason)
}

// HurryClock makes this and later requests use the offset known now instead of waiting for the first measurement.
// Adapters call it before they stamp a request that reduces risk (a cancel).
func (e *Exchange) HurryClock() {
	e.clock.noWait.Store(true)
}

// reducesRisk reports whether a request cancels orders or can only shrink a position.
func reducesRisk(api *Entry, params map[string]interface{}) bool {
	return api.Method == http.MethodDelete || strings.Contains(strings.ToLower(api.Path), "cancel") ||
		utils.GetMapVal(params, ParamReduceOnly, false) || utils.GetMapVal(params, "reduce_only", false) ||
		utils.GetMapVal(params, ParamClosePosition, false)
}

// syncClock starts a measurement when one is due (force: now, unless one was measured within the last second) and,
// with wait, blocks until the running one ends or parent is done.
func (e *Exchange) syncClock(parent context.Context, force, wait bool) {
	fetcher, ok := e.Self.(ServerClockFetcher)
	if !ok || e.NetDisable || e.clock.off {
		return
	}
	c := &e.clock
	c.mu.Lock()
	if wait := time.Until(c.next); c.flight == nil && (wait <= 0 || force && wait <= clockTTL-time.Second) {
		c.flight = make(chan struct{})
		go e.measureClock(fetcher, c.flight)
	}
	flight := c.flight
	c.mu.Unlock()
	if flight == nil || !wait {
		return
	}
	select {
	case <-flight:
	case <-parent.Done():
	}
}

func (e *Exchange) measureClock(fetcher ServerClockFetcher, done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), clockSyncKey{}, true), clockTimeout)
	defer cancel()
	last := e.clock.offset.Load()
	offset, err := e.clockRound(ctx, fetcher)
	if err == nil && abs(offset-last) > clockSuspectMS {
		var again int64
		if again, err = e.clockRound(ctx, fetcher); err == nil && abs(again-offset) > clockSpreadMS {
			err = errs.NewMsg(errs.CodeClockSkew, "offset %d ms was not confirmed, then %d ms", offset, again)
		}
		offset = again
	}
	c := &e.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.next = time.Now().Add(clockRetry)
		log.Warn("read venue clock fail", zap.String("exg", e.Name), zap.String("err", err.Short()))
	} else {
		c.offset.Store(offset)
		c.measured.Store(true)
		c.next = time.Now().Add(clockTTL)
	}
	c.failure, c.flight = err, nil
	c.noWait.Store(true)
	close(done)
}

// clockRound is the median offset of clockSamples reads of the venue time.
func (e *Exchange) clockRound(ctx context.Context, fetcher ServerClockFetcher) (int64, *errs.Error) {
	var offsets []int64
	var prev, slowest int64
	for range clockSamples {
		before := e.MilliSeconds()
		venueMS, err := fetcher.FetchServerTime(map[string]interface{}{ParamContext: ctx, ParamRetry: 0})
		after := e.MilliSeconds()
		if err != nil {
			if len(offsets) > 0 {
				break
			}
			return 0, err
		}
		if venueMS < minVenueMS || venueMS > maxVenueMS {
			return 0, errs.NewMsg(errs.CodeClockSkew, "implausible venue time %d", venueMS)
		}
		if venueMS < prev-clockSpreadMS {
			return 0, errs.NewMsg(errs.CodeClockSkew, "the venue time went back from %d to %d", prev, venueMS)
		}
		prev, slowest = venueMS, max(slowest, after-before)
		// the venue read its clock about half a round trip after the request left
		offsets = append(offsets, venueMS-(before+after)/2)
	}
	slices.Sort(offsets)
	n := len(offsets)
	if offsets[n-1]-offsets[0] > clockSpreadMS+slowest {
		return 0, errs.NewMsg(errs.CodeClockSkew, "venue time samples disagree by %d ms", offsets[n-1]-offsets[0])
	}
	median := (offsets[(n-1)/2] + offsets[n/2]) / 2
	if abs(median) > clockMaxMS {
		return 0, errs.NewMsg(errs.CodeClockSkew, "venue clock is %d ms away from the host clock, check both", median)
	}
	return median, nil
}

func abs(v int64) int64 {
	return max(v, -v)
}

// clockError turns the venue's refusal of a request timestamp into CodeClockSkew after measuring the clock again;
// nil when err is something else. content is the response body; wait: block for the new measurement (a read that will
// be signed again).
func (e *Exchange) clockError(content string, err *errs.Error, wait bool) *errs.Error {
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
		e.syncClock(context.Background(), true, wait)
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
	res, err := parseServerTime(rsp.Content, path, unit)
	if err == nil && (res < minVenueMS || res > maxVenueMS) {
		return 0, errs.NewMsg(errs.CodeInvalidResponse, "implausible server time %d in %.200s", res, rsp.Content)
	}
	return res, err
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
