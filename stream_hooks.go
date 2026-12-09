package banexg

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// FuncWsDial opens a custom stream connection instead of the default gorilla websocket.
// onReConn must be invoked by the returned WsConn after each automatic reconnect so subscriptions are restored.
// ctx only bounds the initial dial. A read-only conn may return an error from NextWriter.
type FuncWsDial = func(ctx context.Context, url, marketType, accName string, onReConn func() *errs.Error) (WsConn, error)

// FuncWsDecode converts a raw frame into a WsMsg for the normal dispatch flow.
// Return (nil, nil) when the frame was fully handled (or should be ignored) by the hook.
type FuncWsDecode = func(client *WsClient, raw []byte) (*WsMsg, *errs.Error)

// FuncWsURL returns the up-to-date URL to dial; called before every (re)connect.
// The WSClients key stays based on the original URL.
type FuncWsURL = func(url, marketType, accName string) (string, error)

// FuncWsMaxSubs returns the hard cap of subscriptions one connection of a market type accepts (<=0: none).
// WsClient.AddSubs then keeps every connection under the cap: it spreads over up to WsMaxConns connections and
// returns CodeParamInvalid once all are full.
type FuncWsMaxSubs = func(marketType string) int

// OptWsURL is the connection arg holding the optional per-dial URL resolver (func() (string, error)).
const OptWsURL = "WsURL"

const wsB64Prefix = "base64:"

// wsDumpText returns the frame as text for DumpWS: valid UTF-8 as is, other bytes base64 encoded with a prefix.
func wsDumpText(raw []byte) string {
	if utf8.Valid(raw) {
		return string(redactJSONSecrets(raw))
	}
	return wsB64Prefix + base64.StdEncoding.EncodeToString(raw)
}

// wsUndumpText reverses wsDumpText for replayed frames.
func wsUndumpText(raw []byte) []byte {
	if bytes.HasPrefix(raw, []byte(wsB64Prefix)) {
		if out, err := base64.StdEncoding.DecodeString(string(raw[len(wsB64Prefix):])); err == nil {
			return out
		}
	}
	return raw
}

func (c *WsClient) maxConns() int {
	if c.Exg != nil && c.Exg.WsMaxConns > 0 {
		return c.Exg.WsMaxConns
	}
	return maxClientConn
}

// newCustomConn dials through Exchange.WsDial.
func (c *WsClient) newCustomConn(dial FuncWsDial, connID int) (*AsyncConn, *errs.Error) {
	ctx, _ := c.connArgs[ParamContext].(context.Context)
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := dial(ctx, c.URL, c.MarketType, c.AccName, func() *errs.Error {
		return c.OnReConn(c, connID)
	})
	if err != nil {
		return nil, errs.New(errs.CodeConnectFail, err)
	}
	if raw == nil {
		return nil, errs.NewMsg(errs.CodeConnectFail, "WsDial returned no connection")
	}
	raw.SetID(connID)
	return newAsyncConn(raw), nil
}

func newAsyncConn(ws WsConn) *AsyncConn {
	return &AsyncConn{WsConn: ws, send: make(chan *wsWrite, 10), control: make(chan int, 2)}
}

// GorillaOpts configures Exchange.GorillaDial: a gorilla connection for streams whose handshake needs headers or a
// signed url, or whose liveness needs a read deadline. It reconnects by itself with backoff and calls onReConn after
// every reconnect so subscriptions are restored. Heartbeats come from Exchange.WsPing: with Every>0 and no Msg the
// conn sends WebSocket ping frames.
type GorillaOpts struct {
	ReadLimit time.Duration // a connection silent (no frame, ping or pong) this long is dropped and redialed
	// Handshake returns the url and headers of one (re)dial; nil dials the url as is without headers.
	Handshake func(url, accName string) (string, http.Header, error)
	OnReject  func(accName string) // optional: the handshake was answered with 401/403
	// Optional, for streams that connect on demand with their own login:
	Lazy        bool // dial on the first read instead of in WsDial; Handshake errors then surface from ReadMsg
	Compression bool // negotiate permessage-deflate
	// Permanent classifies a failed dial (status: the handshake response, 0 if none); a permanent one is not retried:
	// OnFail is called, the connection closes and ReadMsg returns the error.
	Permanent func(err error, status int) bool
	OnFail    func(url, accName string, err error)
	// OnConnect runs after every successful dial (the first one included); write sends a text frame.
	OnConnect func(url, accName string, write func([]byte) error)
}

type gorillaConn struct {
	id       int
	o        GorillaOpts
	pingEv   time.Duration // WebSocket ping frame period from Exchange.WsPing; 0 none
	tag      string
	url, acc string
	dial     func() (*websocket.Conn, int, error) // the int is the handshake status
	attached func()                               // OnConnect of the stream
	onReConn func() *errs.Error
	stop     chan struct{}

	mu     sync.Mutex // guards ws, closed and serializes writes
	ws     *websocket.Conn
	closed bool
}

// GorillaDial returns a FuncWsDial to assign to Exchange.WsDial.
func (e *Exchange) GorillaDial(o GorillaOpts) FuncWsDial {
	return func(ctx context.Context, wsURL, _, accName string, onReConn func() *errs.Error) (WsConn, error) {
		c := &gorillaConn{o: o, tag: e.ID, url: wsURL, acc: accName, onReConn: onReConn, stop: make(chan struct{})}
		if p := e.WsPing; p != nil && p.Msg == nil {
			c.pingEv = p.Every
		}
		if o.OnConnect != nil {
			c.attached = func() { o.OnConnect(wsURL, accName, c.write) }
		}
		c.dial = func() (*websocket.Conn, int, error) {
			target, header := wsURL, http.Header(nil)
			if o.Handshake != nil {
				var err error
				if target, header, err = o.Handshake(wsURL, accName); err != nil {
					return nil, 0, err
				}
			}
			d := websocket.Dialer{HandshakeTimeout: 15 * time.Second, EnableCompression: o.Compression}
			if tr, ok := e.HttpClient.Transport.(*http.Transport); ok { // reuse the proxy of the REST client
				d.Proxy = tr.Proxy
			}
			ws, rsp, err := d.DialContext(ctx, target, header)
			status := 0
			if rsp != nil {
				status = rsp.StatusCode
			}
			ctx = context.Background() // ctx only bounds the first dial, redials outlive it
			if err != nil && o.OnReject != nil && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
				o.OnReject(accName)
			}
			return ws, status, err
		}
		if o.Lazy {
			return c, nil
		}
		ws, _, err := c.dial()
		if err != nil {
			return nil, err
		}
		c.attach(ws)
		return c, nil
	}
}

// armReadLimit makes ws fail a read after limit without any frame; pings and pongs also count as frames.
func armReadLimit(ws *websocket.Conn, limit time.Duration) {
	renew := func() error { return ws.SetReadDeadline(time.Now().Add(limit)) }
	_ = renew()
	ws.SetPongHandler(func(string) error { return renew() })
	ws.SetPingHandler(func(msg string) error {
		_ = renew()
		err := ws.WriteControl(websocket.PongMessage, []byte(msg), time.Now().Add(5*time.Second))
		if err != nil && !errors.Is(err, websocket.ErrCloseSent) {
			return err
		}
		return nil
	})
}

func (c *gorillaConn) attach(ws *websocket.Conn) {
	armReadLimit(ws, c.o.ReadLimit)
	c.mu.Lock()
	c.ws = ws
	c.mu.Unlock()
	if c.pingEv > 0 {
		go c.ping(ws)
	}
	if c.attached != nil {
		c.attached()
	}
}

// ping keeps the connection (and its read deadline) alive until ws is replaced or closed.
func (c *gorillaConn) ping(ws *websocket.Conn) {
	t := time.NewTicker(c.pingEv)
	defer t.Stop()
	for {
		select {
		case <-c.stop:
			return
		case <-t.C:
			c.mu.Lock()
			cur := c.ws
			c.mu.Unlock()
			if cur != ws {
				return
			}
			if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
				return
			}
		}
	}
}

func (c *gorillaConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.stop)
		if c.ws != nil {
			_ = c.ws.Close()
		}
	}
	return nil
}

func (c *gorillaConn) WriteClose() error { return c.Close() }

// ReConnect drops the connection; ReadMsg dials again.
func (c *gorillaConn) ReConnect() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ws != nil {
		_ = c.ws.Close()
		c.ws = nil
	}
	return nil
}

func (c *gorillaConn) IsOK() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.closed
}

func (c *gorillaConn) GetID() int   { return c.id }
func (c *gorillaConn) SetID(id int) { c.id = id }

type gorillaBuf struct {
	bytes.Buffer
	c *gorillaConn
}

func (b *gorillaBuf) Close() error { return b.c.write(b.Bytes()) }

func (c *gorillaConn) NextWriter() (io.WriteCloser, error) { return &gorillaBuf{c: c}, nil }

func (c *gorillaConn) write(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ws == nil || c.closed {
		return errors.New(c.tag + " websocket is not connected")
	}
	_ = c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.ws.WriteMessage(websocket.TextMessage, data)
}

// ReadMsg returns the next frame; read failures reconnect with backoff until Close.
func (c *gorillaConn) ReadMsg() ([]byte, error) {
	wait := time.Second
	for {
		c.mu.Lock()
		ws, closed := c.ws, c.closed
		c.mu.Unlock()
		if closed {
			return nil, io.EOF
		}
		if ws == nil {
			if err := c.reconnect(&wait); err != nil {
				return nil, err
			}
			continue
		}
		_, data, err := ws.ReadMessage()
		if err != nil {
			c.mu.Lock()
			if c.ws == ws {
				c.ws = nil
			}
			c.mu.Unlock()
			_ = ws.Close()
			log.Info(c.tag+" websocket disconnected, reconnecting", zap.Int("id", c.id), zap.Error(err))
			continue
		}
		wait = time.Second
		_ = ws.SetReadDeadline(time.Now().Add(c.o.ReadLimit)) // any frame proves liveness
		return data, nil
	}
}

// reconnect dials once and restores the subscriptions; the error ends the stream: io.EOF when the conn was closed
// meanwhile, else a permanent dial failure.
func (c *gorillaConn) reconnect(wait *time.Duration) error {
	ws, status, err := c.dial()
	if err == nil {
		c.attach(ws)
		if c.onReConn != nil {
			if rerr := c.onReConn(); rerr != nil {
				log.Warn(c.tag+" resubscribe failed", zap.Error(rerr))
				_ = ws.Close()
				c.mu.Lock()
				c.ws = nil
				c.mu.Unlock()
				err = rerr
			}
		}
		if err == nil {
			return nil
		}
	} else if c.o.Permanent != nil && c.o.Permanent(err, status) {
		if c.o.OnFail != nil {
			c.o.OnFail(c.url, c.acc, err)
		}
		_ = c.Close()
		return err
	} else {
		log.Warn(c.tag+" reconnect failed", zap.Error(err), zap.Duration("wait", *wait))
	}
	t := time.NewTimer(*wait)
	defer t.Stop()
	*wait = min(*wait*2, 30*time.Second)
	select {
	case <-t.C:
		return nil
	case <-c.stop:
		return io.EOF
	}
}

// WsPing is the keepalive of the streams of an exchange (Exchange.WsPing). One runner per exchange sends the client
// heartbeat to every connection each Every and stops with Exchange.Close; reconnects never start another one.
type WsPing struct {
	Every time.Duration // heartbeat period; 0: only answer the server
	// Msg returns the heartbeat for every connection of c: nil skips c, []byte is written raw, anything else as JSON.
	// A nil Msg leaves the heartbeat to the transport: GorillaDial sends WebSocket ping frames every Every.
	Msg func(c *WsClient) interface{}
	// OnFrame recognizes a server heartbeat in a received frame before it is decoded. A handled frame is not
	// delivered; its reply (nil: none, []byte raw, else JSON) goes back through the connection it arrived on.
	OnFrame func(frame []byte) (reply interface{}, handled bool)
}

// writeAny sends a []byte raw and anything else as JSON.
func (c *WsClient) writeAny(conn *AsyncConn, msg interface{}) *errs.Error {
	if raw, ok := msg.([]byte); ok {
		return c.WriteRaw(conn, raw)
	}
	return c.Write(conn, msg, nil)
}

// runWsPing sends WsPing.Msg to every connection of every client until the exchange closes.
func (e *Exchange) runWsPing() {
	p := e.WsPing
	for e.WaitWsCheck(p.Every) {
		for _, client := range e.WSClientSnapshot() {
			msg := p.Msg(client)
			if msg == nil {
				continue
			}
			conns, lock := client.LockConns()
			conns = maps.Clone(conns)
			lock.Unlock()
			for _, conn := range conns {
				if err := client.writeAny(conn, msg); err != nil {
					log.Warn("send ping fail", zap.String("url", client.LogURL), zap.Int("conn", conn.GetID()), zap.Error(err))
				}
			}
		}
	}
}
