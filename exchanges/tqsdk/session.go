package tqsdk

import (
	"errors"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

// session is the client side mirror of one DIFF connection (market data, or trading of one account): the
// business snapshot plus the requests that must be replayed after a reconnect.
type session struct {
	e    *TqSdk
	key  string // WsClient key acc@url; output channels are key+"#kind"
	acc  string // credential account name
	isTd bool
	st   *store

	mu     sync.Mutex
	write  func([]byte) error // sends a text frame on the current connection; nil before the first connect
	packs  []tree             // the requests the next connect replays
	failed *errs.Error

	// market data
	quotes map[string]bool       // subscribed instrument ids
	charts map[string]tree       // active set_chart requests by chart id
	books  map[string]*bookWatch // WatchOrderBooks, by instrument id
	bars   map[string]*barWatch  // WatchOHLCVs, by chart id

	// trading
	user    string
	ready   bool            // the first complete snapshot after (re)connect arrived
	seen    map[string]bool // trade ids already known
	watches map[string]bool // balance / positions / trades watchers
}

type bookWatch struct {
	symbol string
	limit  int
}

type barWatch struct {
	symbol, tf, dur string // dur: chart duration in ns as the server keys it
	tqID            string
	last            int64 // last emitted bar id, -1 before the first
}

// session returns the session of a client, creating it on first use.
func (e *TqSdk) session(url, acc string) *session {
	key := acc + "@" + url
	e.sessLock.Lock()
	defer e.sessLock.Unlock()
	s := e.sessions[key]
	if s == nil {
		s = &session{e: e, key: key, acc: acc, isTd: url == urlTd, st: newStore(), quotes: map[string]bool{},
			charts: map[string]tree{}, books: map[string]*bookWatch{}, bars: map[string]*barWatch{},
			seen: map[string]bool{}, watches: map[string]bool{}}
		e.sessions[key] = s
	}
	return s
}

func (s *session) setFail(err error) {
	var ee *errs.Error
	if !errors.As(err, &ee) {
		ee = errs.New(errs.CodeConnectFail, err)
	}
	s.mu.Lock()
	s.failed = ee
	s.mu.Unlock()
}

func (s *session) setUser(user string) {
	s.mu.Lock()
	s.user = user
	s.mu.Unlock()
}

// onConnect runs after every successful dial: a new snapshot follows.
func (s *session) onConnect() {
	s.mu.Lock()
	s.ready, s.failed = false, nil
	for _, w := range s.bars {
		w.last = -1
	}
	s.mu.Unlock()
}

// open creates the client of a session (dialing lazily) unless replaying a dump.
func (e *TqSdk) open(url, acc string) (*session, *errs.Error) {
	acc, err := e.checkAccount(acc)
	if err != nil {
		return nil, err
	}
	s := e.session(url, acc)
	if !e.IsReplay() {
		if _, err := e.GetClient(url, banexg.MarketLinear, acc); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// checkAccount resolves the credential account (market data needs a Shinny login too).
func (e *TqSdk) checkAccount(acc string) (string, *errs.Error) {
	a, err := e.GetAccount(acc)
	if err != nil {
		return "", err
	}
	return a.Name, nil
}

func (s *session) peek() {
	s.send(tree{"aid": "peek_message"})
}

// waitFor polls until cond is true, the connection failed permanently or the timeout passes.
func (s *session) waitFor(what string, timeout time.Duration, cond func() bool) *errs.Error {
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return nil
		}
		s.mu.Lock()
		failed := s.failed
		s.mu.Unlock()
		if failed != nil {
			return failed
		}
		if time.Now().After(deadline) {
			return errs.NewMsg(errs.CodeTimeout, "tqsdk: timeout waiting for %s", what)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// onFrame merges a received frame into the session snapshot, derives the standard objects and asks for the next frame.
func (e *TqSdk) onFrame(url, acc string, raw []byte) {
	s := e.session(url, acc)
	frame, err := decodeFrame(raw)
	if err != nil {
		log.Warn("tqsdk invalid frame", zap.Error(err))
		return
	}
	if patches := frameData(frame); patches != nil {
		s.st.apply(patches)
		if s.isTd {
			s.tdUpdate(patches)
		} else {
			s.mdUpdate(patches)
		}
	}
	if !e.IsReplay() {
		s.peek()
	}
}

// replayHandles re-creates the watches and feeds recorded frames when replaying a dump.
func (e *TqSdk) replayHandles() map[string]func(item *banexg.WsLog) *errs.Error {
	return map[string]func(item *banexg.WsLog) *errs.Error{
		"wsMsg": func(item *banexg.WsLog) *errs.Error {
			arr, err := decodeStrings(item.Content) // [url, marketType, account, frame] as dumped by WsClient
			if err != nil || len(arr) < 4 {
				return err
			}
			e.onFrame(arr[0], arr[2], []byte(arr[3]))
			return nil
		},
		"WatchOrderBooks": func(item *banexg.WsLog) *errs.Error { return e.replayWatch(item, e.replayBooks) },
		"WatchOHLCVs":     func(item *banexg.WsLog) *errs.Error { return e.replayWatch(item, e.replayBars) },
		"WatchMyTrades": func(item *banexg.WsLog) *errs.Error {
			return e.replayWatch(item, func(acc string, _ []string) *errs.Error { _, err := e.WatchMyTrades(accArg(acc)); return err })
		},
		"WatchBalance": func(item *banexg.WsLog) *errs.Error {
			return e.replayWatch(item, func(acc string, _ []string) *errs.Error { _, err := e.WatchBalance(accArg(acc)); return err })
		},
		"WatchPositions": func(item *banexg.WsLog) *errs.Error {
			return e.replayWatch(item, func(acc string, _ []string) *errs.Error { _, err := e.WatchPositions(accArg(acc)); return err })
		},
	}
}

func accArg(acc string) map[string]interface{} {
	return map[string]interface{}{banexg.ParamAccount: acc}
}

// replayWatch decodes a dumped watch call [account, item...].
func (e *TqSdk) replayWatch(item *banexg.WsLog, fn func(acc string, items []string) *errs.Error) *errs.Error {
	arr, err := decodeStrings(item.Content)
	if err != nil || len(arr) == 0 {
		return err
	}
	return fn(arr[0], arr[1:])
}
