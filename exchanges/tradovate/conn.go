package tradovate

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// wsConn is one WebSocket of an account: the trading socket (role "user", authorized with the access token,
// carries orders and the user sync stream) or the market data socket (role "md", authorized with the market data
// token). It owns authorization, request/response matching, heartbeat and reconnects.
type wsConn struct {
	a      *acct
	role   string
	hostID string

	connMu sync.Mutex // serializes connecting
	mu     sync.Mutex // guards everything below
	wmu    sync.Mutex // serializes writes
	ws     *websocket.Conn
	ready  bool
	closed bool
	keep   bool                      // reconnect automatically after a drop
	stop   bool                      // the server closed the connection for a quota: do not reconnect
	rpcs   banexg.WsRpc[int64, *msg] // request waiters by request id
}

func newConn(a *acct, role, hostID string) *wsConn {
	return &wsConn{a: a, role: role, hostID: hostID}
}

func (c *wsConn) setKeep(v bool) {
	c.mu.Lock()
	c.keep = v
	c.mu.Unlock()
}

// ensure connects and authorizes when the connection is down.
func (c *wsConn) ensure() *errs.Error {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	c.mu.Lock()
	closed, ready := c.closed, c.ready
	c.mu.Unlock()
	if closed {
		return errs.NewMsg(errs.CodeShutdown, "tradovate connection closed")
	}
	if ready {
		return nil
	}
	err := c.connect()
	if err != nil && err.Code == errs.CodeUnauthorized { // the token may be stale: log in again once
		c.a.invalidate(c.a.currentToken())
		err = c.connect()
	}
	return err
}

func (c *wsConn) connect() *errs.Error {
	tm := c.a.e.tm
	d := websocket.Dialer{HandshakeTimeout: tm.call, Proxy: c.a.e.Proxy}
	ws, _, err := d.Dial(c.a.e.GetHost(c.hostID), nil)
	if err != nil {
		return errs.New(errs.CodeConnectFail, err)
	}
	opened := make(chan struct{})
	c.mu.Lock()
	c.ws, c.stop = ws, false
	c.rpcs.Open()
	c.mu.Unlock()
	go c.readLoop(ws, opened)
	go c.heartbeat(ws)
	select {
	case <-opened:
	case <-time.After(tm.call):
		c.drop(ws)
		return errs.NewMsg(errs.CodeTimeout, "tradovate %s socket did not open", c.role)
	}
	t, terr := c.a.token()
	if terr != nil {
		c.drop(ws)
		return terr
	}
	auth := t.access
	if c.role == roleMd {
		auth = t.md
	}
	if _, terr = c.rpc(epAuthorize, "", auth, nil); terr != nil {
		c.drop(ws)
		return terr
	}
	if c.role == roleUser {
		if terr = c.a.syncUser(c); terr != nil {
			c.drop(ws)
			return terr
		}
	}
	c.mu.Lock()
	c.ready = true
	c.mu.Unlock()
	return nil
}

const (
	roleUser = "user"
	roleMd   = "md"
)

func (c *wsConn) write(ws *websocket.Conn, frame string) *errs.Error {
	c.wmu.Lock()
	_ = ws.SetWriteDeadline(time.Now().Add(c.a.e.tm.call))
	err := ws.WriteMessage(websocket.TextMessage, []byte(frame))
	c.wmu.Unlock()
	if err != nil {
		c.drop(ws)
		return errs.New(errs.CodeNetFail, err)
	}
	return nil
}

// rpc sends one request and returns its response data. A status other than 200 becomes an error; a time
// penalty is returned as such (Error.Data) for the caller to wait out. hook may be nil.
func (c *wsConn) rpc(endpoint, query, body string, hook func(*msg)) (*msg, *errs.Error) {
	c.mu.Lock()
	ws := c.ws
	c.mu.Unlock()
	if ws == nil {
		return nil, errs.NewMsg(errs.CodeNetFail, "tradovate %s connection is down", c.role)
	}
	id := int64(c.rpcs.NextID())
	frame, err := encodeReq(endpoint, id, query, body)
	if err != nil {
		return nil, err
	}
	var onRsp func(*msg)
	if hook != nil {
		onRsp = func(m *msg) {
			if m.S == 200 {
				hook(m)
			}
		}
	}
	w, err := c.rpcs.Start(id, onRsp)
	if err != nil {
		return nil, err
	}
	defer c.rpcs.Forget(id)
	if err = c.write(ws, frame); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.a.e.tm.call)
	defer cancel()
	m, err := w.Recv(ctx)
	if err != nil {
		if err.Code == errs.CodeTimeout {
			err = errs.NewMsg(errs.CodeTimeout, "tradovate request %s timed out", endpoint)
		}
		return nil, err
	}
	if m.S != 200 {
		return nil, statusError(m.S, m.D)
	}
	if p := penaltyOf(m.D); p != nil {
		return nil, penaltyError(p)
	}
	return m, nil
}

// call sends a JSON request, connecting first.
func (c *wsConn) call(endpoint string, body map[string]interface{}, out interface{}, hook func(*msg)) *errs.Error {
	if err := c.ensure(); err != nil {
		return err
	}
	return c.send(endpoint, body, out, hook)
}

// send sends a JSON request on the connected socket, waiting out one time penalty. out may be nil; hook runs in
// the read loop on the response.
func (c *wsConn) send(endpoint string, body map[string]interface{}, out interface{}, hook func(*msg)) *errs.Error {
	var last *errs.Error
	for try := 0; try < 2; try++ {
		args := body
		if p, ok := penaltyFrom(last); ok {
			if p.Captcha || p.Time > maxPenalty {
				return last
			}
			time.Sleep(time.Duration(p.Time * float64(time.Second)))
			args = map[string]interface{}{"p-ticket": p.Ticket}
			for k, v := range body {
				args[k] = v
			}
		}
		text := ""
		if args != nil {
			b, _ := json.Marshal(args)
			text = string(b)
		}
		m, err := c.rpc(endpoint, "", text, hook)
		if err == nil {
			if out != nil && len(m.D) > 0 {
				if err2 := json.Unmarshal(m.D, out); err2 != nil {
					return errs.New(errs.CodeUnmarshalFail, err2)
				}
			}
			return nil
		}
		if _, ok := penaltyFrom(err); !ok {
			return err
		}
		last = err
	}
	return last
}

func (c *wsConn) readLoop(ws *websocket.Conn, opened chan struct{}) {
	defer c.drop(ws)
	once := false
	for {
		_ = ws.SetReadDeadline(time.Now().Add(c.a.e.tm.idle))
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		kind, msgs, info, perr := parseFrame(data)
		if perr != nil {
			log.Warn("tradovate invalid frame", zap.String("role", c.role), zap.String("err", perr.Short()))
			continue
		}
		switch kind {
		case 'o':
			if !once {
				once = true
				close(opened)
			}
		case 'c':
			log.Warn("tradovate connection closed by the server", zap.String("role", c.role), zap.String("info", info))
			return
		case 'a':
			for _, m := range msgs {
				c.dispatch(m)
			}
		}
	}
}

// dispatch hands a response to the request waiting for it and events to the push handler.
func (c *wsConn) dispatch(m *msg) {
	if m.E != "" {
		c.a.onEvent(c, m)
		return
	}
	id, ok := m.id()
	if !ok {
		return
	}
	c.rpcs.Deliver(id, m)
}

func (c *wsConn) heartbeat(ws *websocket.Conn) {
	t := time.NewTicker(c.a.e.tm.beat)
	defer t.Stop()
	for range t.C {
		c.mu.Lock()
		cur := c.ws
		c.mu.Unlock()
		if cur != ws || c.write(ws, heartbeatFrame) != nil {
			return
		}
	}
}

// drop closes ws when it is still the current connection and fails every pending request.
func (c *wsConn) drop(ws *websocket.Conn) {
	_ = ws.Close()
	c.mu.Lock()
	if c.ws != ws {
		c.mu.Unlock()
		return
	}
	c.ws, c.ready = nil, false
	c.rpcs.Fail()
	keep, closed, stop := c.keep, c.closed, c.stop
	c.mu.Unlock()
	if keep && !closed && !stop {
		go c.reconnect()
	}
}

func (c *wsConn) reconnect() {
	stopped := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.closed || !c.keep || c.stop
	}
	banexg.Reconnect("tradovate", stopped, c.ensure, func() { c.a.restore(c) },
		zap.String("acc", c.a.name), zap.String("role", c.role))
}

func (c *wsConn) close() {
	c.mu.Lock()
	c.closed, c.keep = true, false
	ws := c.ws
	c.mu.Unlock()
	if ws != nil {
		c.drop(ws)
	}
}

func idStr(id int64) string { return strconv.FormatInt(id, 10) }
