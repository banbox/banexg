package longbridge

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// Binary packet framing of the Longbridge quote/trade gateways
// (https://open.longbridge.com/docs/socket/protocol/overview).
const (
	pktRequest  = 1
	pktResponse = 2
	pktPush     = 3
	flagGzip    = 0x20
	flagVerify  = 0x10

	cmdClose     = 0
	cmdHeartbeat = 1
	cmdAuth      = 2

	wsQuery        = "?version=1&codec=1&platform=9"
	heartbeatEvery = 30 * time.Second
	callTimeout    = 15 * time.Second
)

type frame struct {
	status byte
	body   []byte
}

// lbConn is one authenticated gateway connection: request/response by request id, server pushes
// delivered to onPush, 30s heartbeat, and automatic reconnect (fresh OTP) when keep is set.
type lbConn struct {
	url     string
	otp     func() (string, *errs.Error)
	proxy   func(*http.Request) (*url.URL, error)
	onPush  func(cmd byte, body []byte)
	onReady func() // after an automatic reconnect: restore subscriptions

	connMu sync.Mutex // serializes connecting
	mu     sync.Mutex // guards the fields below
	ws     *websocket.Conn
	wmu    sync.Mutex
	rpc    banexg.WsRpc[uint32, frame]
	closed bool
	keep   bool // reconnect automatically after a drop
}

func (c *lbConn) setKeep(v bool) {
	c.mu.Lock()
	c.keep = v
	c.mu.Unlock()
}

func (c *lbConn) up() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ws != nil
}

func (c *lbConn) ensure() *errs.Error {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	if c.up() {
		return nil
	}
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return errs.NewMsg(errs.CodeShutdown, "longbridge connection closed")
	}
	otp, err := c.otp()
	if err != nil {
		return err
	}
	d := websocket.Dialer{HandshakeTimeout: callTimeout, Proxy: c.proxy}
	ws, _, err_ := d.Dial(c.url+wsQuery, nil)
	if err_ != nil {
		return errs.New(errs.CodeConnectFail, err_)
	}
	c.mu.Lock()
	c.ws = ws
	c.rpc.Open()
	c.mu.Unlock()
	go c.readLoop(ws)
	if _, err = c.send(cmdAuth, pbEnc{}.str(1, otp), callTimeout); err != nil {
		c.drop(ws)
		return err
	}
	go c.heartbeat(ws)
	return nil
}

// call sends a request over a live connection (connecting first) and returns the response body.
func (c *lbConn) call(cmd byte, body []byte) ([]byte, *errs.Error) {
	if err := c.ensure(); err != nil {
		return nil, err
	}
	return c.send(cmd, body, callTimeout)
}

func (c *lbConn) send(cmd byte, body []byte, timeout time.Duration) ([]byte, *errs.Error) {
	c.mu.Lock()
	ws := c.ws
	c.mu.Unlock()
	if ws == nil {
		return nil, errs.NewMsg(errs.CodeNetFail, "longbridge connection is down")
	}
	id := uint32(c.rpc.NextID())
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	f, err := c.rpc.Call(ctx, id, func() *errs.Error {
		pkt := make([]byte, 0, 11+len(body))
		pkt = append(pkt, pktRequest, cmd)
		pkt = binary.BigEndian.AppendUint32(pkt, id)
		pkt = binary.BigEndian.AppendUint16(pkt, uint16(timeout.Milliseconds()))
		pkt = append(pkt, byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
		pkt = append(pkt, body...)
		c.wmu.Lock()
		err := ws.WriteMessage(websocket.BinaryMessage, pkt)
		c.wmu.Unlock()
		if err != nil {
			c.drop(ws)
			return errs.New(errs.CodeNetFail, err)
		}
		return nil
	})
	if err != nil {
		if err.Code == errs.CodeTimeout {
			err = errs.NewMsg(errs.CodeTimeout, "longbridge request timeout, cmd %d", cmd)
		}
		return nil, err
	}
	if f.status != 0 {
		return nil, gatewayError(f.status, f.body)
	}
	return f.body, nil
}

// drop closes ws if it is still the current connection and fails all pending requests.
func (c *lbConn) drop(ws *websocket.Conn) {
	_ = ws.Close()
	c.mu.Lock()
	if c.ws != ws {
		c.mu.Unlock()
		return
	}
	c.ws = nil
	c.rpc.Fail()
	keep, closed := c.keep, c.closed
	c.mu.Unlock()
	if keep && !closed {
		go c.reconnect()
	}
}

func (c *lbConn) reconnect() {
	for wait := time.Second; ; wait = min(wait*2, 30*time.Second) {
		time.Sleep(wait)
		c.mu.Lock()
		stop := c.closed || !c.keep
		c.mu.Unlock()
		if stop {
			return
		}
		if err := c.ensure(); err != nil {
			log.Warn("longbridge reconnect failed", zap.String("err", err.Short()))
			continue
		}
		if c.onReady != nil {
			c.onReady()
		}
		return
	}
}

func (c *lbConn) heartbeat(ws *websocket.Conn) {
	for {
		time.Sleep(heartbeatEvery)
		c.mu.Lock()
		cur := c.ws
		c.mu.Unlock()
		if cur != ws {
			return
		}
		if _, err := c.send(cmdHeartbeat, pbEnc{}.int(1, time.Now().UnixMilli()), callTimeout); err != nil {
			c.drop(ws)
			return
		}
	}
}

func (c *lbConn) readLoop(ws *websocket.Conn) {
	defer c.drop(ws)
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		c.handlePacket(ws, data)
	}
}

// packet is a decoded gateway frame.
type packet struct {
	typ, cmd, status byte
	reqID            uint32
	body             []byte
}

// parsePacket decodes one binary frame (gunzipping the body when flagged).
func parsePacket(p []byte) (*packet, bool) {
	if len(p) < 5 {
		return nil, false
	}
	pk := &packet{typ: p[0] & 0x0f, cmd: p[1]}
	var bodyLen int
	var off int
	switch pk.typ {
	case pktPush:
		bodyLen, off = int(p[2])<<16|int(p[3])<<8|int(p[4]), 5
	case pktResponse:
		if len(p) < 10 {
			return nil, false
		}
		pk.reqID, pk.status = binary.BigEndian.Uint32(p[2:6]), p[6]
		bodyLen, off = int(p[7])<<16|int(p[8])<<8|int(p[9]), 10
	case pktRequest:
		if len(p) < 11 {
			return nil, false
		}
		pk.reqID = binary.BigEndian.Uint32(p[2:6])
		bodyLen, off = int(p[8])<<16|int(p[9])<<8|int(p[10]), 11
	default:
		return nil, false
	}
	if len(p) < off+bodyLen {
		return nil, false
	}
	pk.body = p[off : off+bodyLen]
	if p[0]&flagGzip != 0 {
		zr, err := gzip.NewReader(bytes.NewReader(pk.body))
		if err != nil {
			return nil, false
		}
		raw, err := io.ReadAll(zr)
		if err != nil {
			return nil, false
		}
		pk.body = raw
	}
	return pk, true
}

func (c *lbConn) handlePacket(ws *websocket.Conn, data []byte) {
	pk, ok := parsePacket(data)
	if !ok {
		return
	}
	switch pk.typ {
	case pktResponse:
		c.rpc.Deliver(pk.reqID, frame{status: pk.status, body: pk.body})
	case pktRequest: // the server may ping with a heartbeat request: echo the body
		if pk.cmd == cmdHeartbeat {
			rsp := []byte{pktResponse, pk.cmd}
			rsp = binary.BigEndian.AppendUint32(rsp, pk.reqID)
			rsp = append(rsp, 0, byte(len(pk.body)>>16), byte(len(pk.body)>>8), byte(len(pk.body)))
			c.wmu.Lock()
			_ = ws.WriteMessage(websocket.BinaryMessage, append(rsp, pk.body...))
			c.wmu.Unlock()
		}
	case pktPush:
		if pk.cmd != cmdClose && c.onPush != nil {
			c.onPush(pk.cmd, pk.body)
		}
	}
}

func (c *lbConn) close() {
	c.mu.Lock()
	c.closed, c.keep = true, false
	ws := c.ws
	c.mu.Unlock()
	if ws != nil {
		c.drop(ws)
	}
}
