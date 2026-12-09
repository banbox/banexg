package oanda

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// OANDA streams are plain HTTP responses with chunked encoding, one JSON object per line, and a HEARTBEAT
// every 5 seconds. streamConn adapts one to banexg.WsConn (via Exchange.WsDial) so the root WsClient owns
// the lifecycle: frame recording, output channels and client cleanup. The conn itself reconnects.
const (
	streamPricing = "pricing"
	streamTx      = "transactions"
	streamIdle    = 20 * time.Second // four missed heartbeats: the connection is dead
	streamMaxWait = 30 * time.Second
	streamScheme  = "oanda://"
)

func streamURL(name string) string { return streamScheme + name }

// streamName is the stream (pricing | transactions) of a client url.
func streamName(url string) string { return strings.TrimPrefix(url, streamScheme) }

var errReadOnly = errors.New("oanda stream is read only")

type streamConn struct {
	e        *Oanda
	name     string // streamPricing | streamTx
	acc      string // credential account name
	onReConn func() *errs.Error
	ctx      context.Context
	stop     context.CancelFunc
	id       int
	dead     atomic.Bool // permanently failed: retrying cannot help
	reload   atomic.Bool // ReConnect requested: reconnect now with the current instruments

	mu     sync.Mutex
	cancel context.CancelFunc // aborts the current response

	// below: used by the reading goroutine only
	sc        *bufio.Scanner
	idle      *time.Timer
	wait      time.Duration
	gotData   bool
	connected bool   // has connected before: the next connect is a reconnect
	lastTx    string // transactions: id of the last delivered transaction
	pending   [][]byte
}

// dialStream is Exchange.WsDial. The connection opens lazily on the first read and retries internally.
func (e *Oanda) dialStream(_ context.Context, url, _, acc string, onReConn func() *errs.Error) (banexg.WsConn, error) {
	ctx, stop := context.WithCancel(context.Background())
	return &streamConn{e: e, name: streamName(url), acc: acc, onReConn: onReConn, ctx: ctx, stop: stop,
		wait: time.Second}, nil
}

func (c *streamConn) Close() error                        { c.stop(); return nil }
func (c *streamConn) WriteClose() error                   { return c.Close() }
func (c *streamConn) NextWriter() (io.WriteCloser, error) { return nil, errReadOnly }
func (c *streamConn) IsOK() bool                          { return c.ctx.Err() == nil && !c.dead.Load() }
func (c *streamConn) GetID() int                          { return c.id }
func (c *streamConn) SetID(id int)                        { c.id = id }

// ReConnect drops the current response so the stream reconnects at once (the pricing instruments changed).
func (c *streamConn) ReConnect() error {
	c.reload.Store(true)
	c.mu.Lock()
	if c.cancel != nil {
		c.cancel()
	}
	c.mu.Unlock()
	return nil
}

// ReadMsg returns the next stream line, with heartbeats and already delivered transactions dropped.
// Connection failures are retried with backoff here; only a permanent failure or Close returns an error.
func (c *streamConn) ReadMsg() ([]byte, error) {
	for c.ctx.Err() == nil {
		if len(c.pending) == 0 && c.sc == nil {
			if err := c.reconnect(); err != nil {
				return nil, err
			}
			continue
		}
		var line []byte
		if len(c.pending) > 0 {
			line, c.pending = c.pending[0], c.pending[1:]
		} else if c.sc.Scan() {
			c.idle.Reset(streamIdle)
			line = bytes.Clone(bytes.TrimSpace(c.sc.Bytes()))
		} else {
			c.drop()
			continue
		}
		if c.accept(line) {
			c.gotData = true
			return line, nil
		}
	}
	return nil, io.EOF
}

// drop ends the current response and, unless a reload was requested, backs off before reconnecting.
func (c *streamConn) drop() {
	c.mu.Lock()
	if c.cancel != nil {
		c.cancel()
	}
	c.sc = nil
	c.mu.Unlock()
	if c.idle != nil {
		c.idle.Stop()
	}
	if c.reload.Load() {
		return
	}
	if c.gotData {
		c.wait, c.gotData = time.Second, false
	}
	select {
	case <-c.ctx.Done():
	case <-time.After(c.wait):
	}
	c.wait = min(c.wait*2, streamMaxWait)
}

// accept drops heartbeats and transactions already delivered, and tracks the last transaction id.
func (c *streamConn) accept(line []byte) bool {
	var h struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if len(line) == 0 || json.Unmarshal(line, &h) != nil || h.Type == "HEARTBEAT" {
		return false
	}
	if c.name == streamTx {
		if c.lastTx != "" && idNum(h.ID) <= idNum(c.lastTx) {
			return false
		}
		c.lastTx = h.ID
	}
	return true
}

// reconnect opens the response. A transient failure waits and returns nil to retry; a permanent one
// (bad token or account) marks the conn dead and is returned.
func (c *streamConn) reconnect() error {
	c.reload.Store(false) // the instruments are read below, after the flag is cleared
	sc, cancel, permanent, err := c.open()
	if err != nil {
		if permanent {
			c.dead.Store(true)
			return err
		}
		log.Warn("oanda stream connect fail", zap.String("name", c.name), zap.Error(err))
		c.drop()
		return nil
	}
	c.mu.Lock()
	c.sc, c.cancel = sc, cancel
	c.mu.Unlock()
	c.idle = time.AfterFunc(streamIdle, cancel)
	if c.connected {
		if c.name == streamTx && c.lastTx != "" {
			c.catchUp() // transactions created while disconnected
		}
		if c.onReConn != nil {
			_ = c.onReConn()
		}
	}
	c.connected = true
	return nil
}

func (c *streamConn) params() (map[string]interface{}, error) {
	acc, id, err := c.e.accountID(c.acc)
	if err != nil {
		return nil, err
	}
	p := map[string]interface{}{banexg.ParamAccount: acc, "accountID": id}
	if c.name == streamPricing {
		c.e.streamLock.Lock()
		ids := utils.KeysOfMap(c.e.priceSyms[c.acc])
		c.e.streamLock.Unlock()
		p["instruments"] = strings.Join(ids, ",")
	}
	return p, nil
}

// open sends the streaming request. permanent marks errors retrying cannot fix.
func (c *streamConn) open() (sc *bufio.Scanner, cancel context.CancelFunc, permanent bool, err error) {
	e := c.e
	params, err := c.params()
	if err != nil {
		return nil, nil, true, err
	}
	method := MethodPricingStream
	if c.name == streamTx {
		method = MethodTxStream
	}
	api := *e.Apis[method]
	api.Url = e.GetHost(api.Host) + "/" + api.Path
	sign := e.Sign(&api, params)
	if sign.Error != nil {
		return nil, nil, true, sign.Error
	}
	connCtx, cancelConn := context.WithCancel(c.ctx)
	req, err := http.NewRequestWithContext(connCtx, http.MethodGet, sign.Url, nil)
	if err != nil {
		cancelConn()
		return nil, nil, true, err
	}
	req.Header = sign.Headers
	rsp, err := e.HttpClient.Do(req)
	if err != nil {
		cancelConn()
		return nil, nil, false, err
	}
	if rsp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(rsp.Body, 2048))
		_ = rsp.Body.Close()
		cancelConn()
		return nil, nil, rsp.StatusCode >= 400 && rsp.StatusCode < 500 && rsp.StatusCode != http.StatusTooManyRequests,
			fmt.Errorf("oanda stream %s rejected: status %d %s", c.name, rsp.StatusCode, body)
	}
	sc = bufio.NewScanner(rsp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	return sc, func() { cancelConn(); _ = rsp.Body.Close() }, false, nil
}

// catchUp queues the fills and cash transactions missed since lastTx; accept drops the repeated ones.
func (c *streamConn) catchUp() {
	acc, id, err := c.e.accountID(c.acc)
	if err != nil {
		return
	}
	p := banexg.AccParams(map[string]interface{}{banexg.ParamAccount: acc}, "accountID", id, "id", c.lastTx, "type", strings.Join(allTxTypes, ","))
	raw, err := c.e.call("catchUp", MethodTxSinceId, p, false)
	if err != nil {
		log.Warn("oanda transaction catch-up fail", zap.Error(err))
		return
	}
	var rsp struct {
		Transactions []json.RawMessage `json:"transactions"`
	}
	if json.Unmarshal(raw, &rsp) == nil {
		for _, tx := range rsp.Transactions {
			c.pending = append(c.pending, tx)
		}
	}
}

// decodeStream is Exchange.WsDecode: the stream name goes to Event, the line stays as Text.
func decodeStream(client *banexg.WsClient, raw []byte) (*banexg.WsMsg, *errs.Error) {
	return &banexg.WsMsg{Event: streamName(client.URL), Text: string(raw)}, nil
}
