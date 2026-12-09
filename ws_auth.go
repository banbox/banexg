package banexg

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

// WsAuth (Exchange.WsAuth) describes a private connection that must log in before it may subscribe. The login is
// written once per connection and generation; subscriptions made meanwhile are only recorded and written when the
// login is acknowledged (through Exchange.WsSubMsgs), also after every reconnect.
type WsAuth struct {
	Need  func(c *WsClient) bool                       // nil: clients with an account (c.AccName != "")
	Login func(c *WsClient) (interface{}, *errs.Error) // the login (or challenge request) message
	// Ack is called for each decoded frame of a connection whose login is pending. handled=false: not a login
	// answer, dispatch normally. ok: logged in. err: login failed (permanent errors close the connection).
	Ack  func(c *WsClient, m *WsMsg) (handled, ok bool, err *errs.Error)
	Wait time.Duration // wait for the answer, default 10s; after it the next Subscribe sends the login again
}

// wsLogin is the login state of one connection generation.
type wsLogin struct {
	gen      uint64
	done     bool // logged in: subscriptions are written directly
	resolved bool // done, failed or timed out: ch is closed
	timeout  bool
	err      *errs.Error
	ch       chan struct{}
}

func (c *WsClient) needAuth() bool {
	a := c.Exg.WsAuth
	if a == nil {
		return false
	}
	if a.Need != nil {
		return a.Need(c)
	}
	return c.AccName != ""
}

func connGen(conn *AsyncConn) uint64 {
	if ws, ok := conn.WsConn.(*WebSocket); ok {
		ws.lock.RLock()
		defer ws.lock.RUnlock()
		return ws.generation
	}
	return 0
}

// loginOf returns the login of conn for its current generation; fresh means it was just created (or reset) and
// its login message has to be sent.
func (c *WsClient) loginOf(conn *AsyncConn, reset bool) (st *wsLogin, fresh bool) {
	gen := connGen(conn)
	c.authLock.Lock()
	defer c.authLock.Unlock()
	if st = c.logins[conn.GetID()]; reset || st == nil || st.gen != gen || st.timeout {
		if st != nil && !st.resolved {
			st.resolved = true
			close(st.ch)
			c.authPending.Add(-1)
		}
		if c.logins == nil {
			c.logins = make(map[int]*wsLogin)
		}
		st = &wsLogin{gen: gen, ch: make(chan struct{})}
		c.logins[conn.GetID()] = st
		c.authPending.Add(1)
		return st, true
	}
	return st, false
}

// finishLogin resolves st once and wakes the waiters of AuthWait.
func (c *WsClient) finishLogin(st *wsLogin, err *errs.Error, timeout bool) {
	c.authLock.Lock()
	defer c.authLock.Unlock()
	if st.resolved {
		return
	}
	st.resolved, st.err, st.timeout = true, err, timeout
	close(st.ch)
	c.authPending.Add(-1)
}

// sendLogin writes the login of st and arms its timeout.
func (c *WsClient) sendLogin(conn *AsyncConn, st *wsLogin) *errs.Error {
	a := c.Exg.WsAuth
	msg, err := a.Login(c)
	if err == nil {
		err = c.WriteRecoveryFor(conn, st.gen, msg, nil)
	}
	if err != nil {
		c.finishLogin(st, err, true)
		return err
	}
	wait := a.Wait
	if wait <= 0 {
		wait = 10 * time.Second
	}
	time.AfterFunc(wait, func() {
		c.finishLogin(st, errs.NewMsg(errs.CodeTimeout, "ws login timeout: %s", c.LogURL), true)
	})
	return nil
}

// AuthWait blocks until the logins in flight of the client are acknowledged. It returns the failure or timeout of
// a login; concurrent callers share the result.
func (c *WsClient) AuthWait(ctx context.Context) *errs.Error {
	c.authLock.Lock()
	sts := slices.Collect(maps.Values(c.logins))
	c.authLock.Unlock()
	for _, st := range sts {
		select {
		case <-st.ch:
			if st.err != nil {
				return st.err
			}
		case <-ctx.Done():
			return errs.New(errs.CodeRunTime, ctx.Err())
		}
	}
	return nil
}

// onLoginFrame offers a frame of conn to WsAuth.Ack and reports whether it was a login answer.
func (c *WsClient) onLoginFrame(conn *AsyncConn, msg *WsMsg) bool {
	id := conn.GetID()
	c.authLock.Lock()
	st := c.logins[id]
	pending := st != nil && !st.resolved
	c.authLock.Unlock()
	if !pending || st.gen != connGen(conn) {
		return false
	}
	handled, ok, err := c.Exg.WsAuth.Ack(c, msg)
	switch {
	case err != nil:
		handled = true
		log.Warn("ws login fail", zap.String("url", c.LogURL), zap.String("err", err.Short()))
		c.finishLogin(st, err, false)
		c.FailConn(id, st.gen, IsPermanentWsError(err))
	case ok:
		handled = true
		c.authLock.Lock()
		st.done = true
		c.authLock.Unlock()
		if err = c.flushSubs(conn, st); err != nil {
			log.Warn("ws subscribe after login fail", zap.String("url", c.LogURL), zap.String("err", err.Short()))
			c.finishLogin(st, err, false)
			c.FailConn(id, st.gen, false)
			break
		}
		c.MarkConnReady(id, st.gen)
		c.finishLogin(st, nil, false)
	}
	return handled
}

// flushSubs writes the subscriptions recorded for conn while its login was pending.
func (c *WsClient) flushSubs(conn *AsyncConn, st *wsLogin) *errs.Error {
	keys := c.GetSubKeys(conn.GetID())
	if len(keys) == 0 {
		return nil
	}
	reqs, err := c.Exg.WsSubMsgs(c, WsSubscribe, keys)
	for i := 0; err == nil && i < len(reqs); i++ {
		err = c.WriteRecoveryFor(conn, st.gen, reqs[i], nil)
	}
	return err
}

// relogin is the reconnect handler of an authenticated connection: the connection is not ready until the new
// login is acknowledged, which then restores its subscriptions.
func (c *WsClient) relogin(connID int) *errs.Error {
	c.connLock.Lock()
	conn := c.conns[connID]
	c.connLock.Unlock()
	if conn == nil {
		return nil
	}
	st, _ := c.loginOf(conn, true)
	if len(c.GetSubKeys(connID)) == 0 {
		c.finishLogin(st, nil, true) // nothing to restore: the next Subscribe logs in
		return nil
	}
	c.DeferConnReady(connID)
	return c.sendLogin(conn, st)
}

// authSubscribe handles the login of a subscription on conn. It returns done when the connection is logged in
// (the subscription is written by the caller), else the login is sent when needed and the keys wait for its ack.
func (c *WsClient) authSubscribe(conn *AsyncConn) (done bool, err *errs.Error) {
	st, fresh := c.loginOf(conn, false)
	c.authLock.Lock()
	done, err = st.done, nil
	if st.resolved && !st.done && !st.timeout {
		err = st.err
	}
	c.authLock.Unlock()
	if !done && err == nil && fresh {
		err = c.sendLogin(conn, st)
	}
	return done, err
}
