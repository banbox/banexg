package ig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// IG streams prices and deal updates over Lightstreamer. This is the text protocol TLCP over a websocket
// (subprotocol TLCP-2.4.0.lightstreamer.com): wsok, create_session, then control requests (LS_op=add) on the same
// socket; the server answers with CONOK / SUBOK / U (updates) / PROBE (keepalive) / LOOP / END lines.
// streamConn adapts one session to banexg.WsConn (via Exchange.WsDial) so the root WsClient owns the lifecycle:
// frame recording, output channels and client cleanup. The conn reconnects and re-subscribes by itself.
const (
	streamURL     = "ig://stream"
	tlcpProto     = "TLCP-2.4.0.lightstreamer.com"
	lsClientID    = "mgQkwtwdysogQz2BJ4Ji kOj2Bg" // the generic client id of the TLCP specification
	streamMaxWait = 30 * time.Second
	minIdle       = 15 * time.Second
	maxConErrs    = 3
)

const (
	kindMarket = "market"
	kindTrade  = "trade"
	// Schemas of the MARKET:<epic> and TRADE:<accountId> items.
	marketSchema = "BID OFFER UPDATE_TIME MARKET_STATE"
	tradeSchema  = "CONFIRMS OPU WOU"
)

var errReadOnly = errors.New("ig stream is read only")

// frame is the JSON form of one update handed to the root client (and recorded for replay). Fields is the full
// state of the item, Changed only the fields this update carried.
type frame struct {
	Kind    string            `json:"kind"`
	Item    string            `json:"item"`
	Fields  map[string]string `json:"fields"`
	Changed map[string]string `json:"changed"`
}

// subscription is one LS_op=add request made after the session is created.
type subscription struct {
	kind   string
	mode   string
	items  []string
	schema []string
}

type streamConn struct {
	e        *IG
	acc      string // credential account name
	onReConn func() *errs.Error
	ctx      context.Context
	stop     context.CancelFunc
	id       int
	dead     atomic.Bool // permanently failed: retrying cannot help
	reload   atomic.Bool // ReConnect requested: reconnect now with the current subscriptions

	mu sync.Mutex
	ws *websocket.Conn // set by the reading goroutine, closed by anyone

	// below: used by the reading goroutine only
	subs      map[string]*subscription // by LS_subId
	state     map[string][]string      // "subId/itemIdx" -> last field values
	idle      time.Duration
	wait      time.Duration
	gotData   bool
	connected bool
	conErrs   int
	freshAuth bool
	reqID     int
	pending   [][]byte
}

// dialStream is Exchange.WsDial. The connection opens lazily on the first read and retries internally.
func (e *IG) dialStream(_ context.Context, _, _, acc string, onReConn func() *errs.Error) (banexg.WsConn, error) {
	ctx, stop := context.WithCancel(context.Background())
	return &streamConn{e: e, acc: acc, onReConn: onReConn, ctx: ctx, stop: stop, wait: time.Second, idle: minIdle}, nil
}

func (c *streamConn) Close() error                        { c.stop(); c.closeWs(); return nil }
func (c *streamConn) WriteClose() error                   { return c.Close() }
func (c *streamConn) NextWriter() (io.WriteCloser, error) { return nil, errReadOnly }
func (c *streamConn) IsOK() bool                          { return c.ctx.Err() == nil && !c.dead.Load() }
func (c *streamConn) GetID() int                          { return c.id }
func (c *streamConn) SetID(id int)                        { c.id = id }

func (c *streamConn) socket() *websocket.Conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ws
}

func (c *streamConn) closeWs() {
	if ws := c.socket(); ws != nil {
		_ = ws.Close()
	}
}

// ReConnect drops the session so the stream reconnects at once with the current subscriptions.
func (c *streamConn) ReConnect() error {
	c.reload.Store(true)
	c.closeWs()
	return nil
}

// ReadMsg returns the next update frame. Connection failures are retried with backoff here; only a permanent
// failure or Close returns an error.
func (c *streamConn) ReadMsg() ([]byte, error) {
	for c.ctx.Err() == nil {
		if len(c.pending) > 0 {
			line := c.pending[0]
			c.pending = c.pending[1:]
			c.gotData = true
			return line, nil
		}
		ws := c.socket()
		if ws == nil {
			if err := c.connect(); err != nil {
				return nil, err
			}
			continue
		}
		_ = ws.SetReadDeadline(time.Now().Add(c.idle))
		_, msg, err := ws.ReadMessage()
		if err != nil {
			if c.ctx.Err() == nil {
				log.Warn("ig stream read fail", zap.Error(err))
			}
			c.drop()
			continue
		}
		c.handle(string(msg))
	}
	return nil, io.EOF
}

// drop ends the session and, unless a reload was requested, backs off before reconnecting.
func (c *streamConn) drop() {
	c.mu.Lock()
	if c.ws != nil {
		_ = c.ws.Close()
	}
	c.ws = nil
	c.mu.Unlock()
	c.state, c.subs = nil, nil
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

// connect opens a session. A transient failure waits and returns nil to retry; a permanent one marks the conn dead.
func (c *streamConn) connect() error {
	c.reload.Store(false) // the subscriptions are read below, after the flag is cleared
	err := c.open()
	if err == nil {
		c.conErrs = 0
		if c.connected && c.onReConn != nil {
			_ = c.onReConn()
		}
		c.connected = true
		return nil
	}
	var ce *conError
	if errors.As(err, &ce) {
		if c.conErrs++; c.conErrs >= maxConErrs {
			c.dead.Store(true)
			return err
		}
		c.freshAuth = true // the tokens may have expired: log in again
	}
	log.Warn("ig stream connect fail", zap.Error(err))
	c.drop()
	return nil
}

// conError is a CONERR answer of the server (rejected credentials or session request).
type conError struct{ code, msg string }

func (c *conError) Error() string { return fmt.Sprintf("lightstreamer CONERR %s %s", c.code, c.msg) }

func (c *streamConn) open() error {
	s, aerr := c.e.streamAuth(c.acc, c.freshAuth)
	if aerr != nil {
		return aerr
	}
	c.freshAuth = false
	if s.lsURL == "" {
		return errors.New("ig login returned no lightstreamerEndpoint")
	}
	u, err := url.Parse(s.lsURL)
	if err != nil {
		return err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	u.Path = "/lightstreamer"
	dialer := websocket.Dialer{Subprotocols: []string{tlcpProto}, HandshakeTimeout: 15 * time.Second, Proxy: c.e.Proxy}
	ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	defer cancel()
	ws, _, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.ws = ws
	c.mu.Unlock()
	_ = ws.SetReadDeadline(time.Now().Add(30 * time.Second))
	if err = c.send("wsok"); err != nil {
		return err
	}
	if _, err = c.expect("WSOK"); err != nil {
		return err
	}
	vals := url.Values{"LS_reduce_head": {"true"}, "LS_cid": {lsClientID}, "LS_user": {s.accountID},
		"LS_password": {"CST-" + s.cst + "|XST-" + s.xst}}
	if err = c.send("create_session", vals); err != nil {
		return err
	}
	conok, err := c.expect("CONOK")
	if err != nil {
		return err
	}
	c.idle = minIdle
	if f := strings.Split(conok, ","); len(f) > 3 { // CONOK,<session>,<request limit>,<keepalive ms>,<control link>
		if ms, err := strconv.Atoi(f[3]); err == nil {
			c.idle = max(minIdle, 3*time.Duration(ms)*time.Millisecond)
		}
	}
	return c.subscribe(s.accountID)
}

// send writes one TLCP request: a request name line and the form encoded parameters.
func (c *streamConn) send(name string, vals ...url.Values) error {
	msg := name
	if len(vals) > 0 {
		msg += "\r\n" + strings.ReplaceAll(vals[0].Encode(), "+", "%20")
	}
	ws := c.socket()
	if ws == nil {
		return io.EOF
	}
	_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return ws.WriteMessage(websocket.TextMessage, []byte(msg))
}

// expect reads lines until one starts with want; CONERR / ERROR / END lines fail the handshake.
func (c *streamConn) expect(want string) (string, error) {
	for {
		ws := c.socket()
		if ws == nil {
			return "", io.EOF
		}
		_, msg, err := ws.ReadMessage()
		if err != nil {
			return "", err
		}
		for _, line := range strings.Split(string(msg), "\r\n") {
			cmd, rest, _ := strings.Cut(line, ",")
			switch cmd {
			case want:
				return line, nil
			case "CONERR":
				code, text, _ := strings.Cut(rest, ",")
				return "", &conError{code, text}
			case "ERROR", "END":
				return "", fmt.Errorf("lightstreamer %s", line)
			}
		}
	}
}

// subscribe adds the market items and the deal updates of the account wanted by the watchers.
func (c *streamConn) subscribe(accountID string) error {
	c.state = map[string][]string{}
	c.subs = map[string]*subscription{}
	c.e.streamLock.Lock()
	epics := make([]string, 0, len(c.e.epics[c.acc]))
	for epic := range c.e.epics[c.acc] {
		epics = append(epics, epic)
	}
	trades := c.e.tradeWatch[c.acc]
	c.e.streamLock.Unlock()
	sort.Strings(epics)
	var list []*subscription
	if len(epics) > 0 {
		items := make([]string, len(epics))
		for i, ep := range epics {
			items[i] = "MARKET:" + ep
		}
		list = append(list, &subscription{kind: kindMarket, mode: "MERGE", items: items, schema: strings.Fields(marketSchema)})
	}
	if trades {
		list = append(list, &subscription{kind: kindTrade, mode: "DISTINCT", items: []string{"TRADE:" + accountID},
			schema: strings.Fields(tradeSchema)})
	}
	for i, sub := range list {
		id := strconv.Itoa(i + 1)
		c.subs[id] = sub
		c.reqID++
		err := c.send("control", url.Values{"LS_reqId": {strconv.Itoa(c.reqID)}, "LS_op": {"add"}, "LS_subId": {id},
			"LS_mode": {sub.mode}, "LS_group": {strings.Join(sub.items, " ")}, "LS_schema": {strings.Join(sub.schema, " ")},
			"LS_snapshot": {"true"}})
		if err != nil {
			return err
		}
	}
	return nil
}

// handle processes the lines of one server message and queues the update frames.
func (c *streamConn) handle(msg string) {
	for _, line := range strings.Split(msg, "\r\n") {
		cmd, rest, _ := strings.Cut(line, ",")
		switch cmd {
		case "U":
			if f := c.update(rest); f != nil {
				if raw, err := json.Marshal(f); err == nil {
					c.pending = append(c.pending, raw)
				}
			}
		case "REQERR":
			log.Warn("ig stream request rejected", zap.String("line", line))
		case "ERROR", "END":
			log.Warn("ig stream ended by server", zap.String("line", line))
			c.closeWs()
		case "LOOP": // the server asks for a new session
			c.reload.Store(true)
			c.closeWs()
		}
	}
}

// update decodes "<subId>,<item>,<f1>|<f2>|..." (the leading U, is already cut) into a frame.
func (c *streamConn) update(rest string) *frame {
	parts := strings.SplitN(rest, ",", 3)
	if len(parts) < 3 {
		return nil
	}
	sub := c.subs[parts[0]]
	idx, err := strconv.Atoi(parts[1])
	if sub == nil || err != nil || idx < 1 || idx > len(sub.items) {
		return nil
	}
	key := parts[0] + "/" + parts[1]
	cur, changed, err := decodeFields(c.state[key], parts[2], len(sub.schema))
	if err != nil {
		log.Warn("ig stream bad update", zap.Error(err), zap.String("update", rest))
		return nil
	}
	c.state[key] = cur
	f := &frame{Kind: sub.kind, Item: sub.items[idx-1], Fields: map[string]string{}, Changed: map[string]string{}}
	for i, name := range sub.schema {
		f.Fields[name] = cur[i]
		if changed[i] {
			f.Changed[name] = cur[i]
		}
	}
	return f
}

// decodeFields applies a TLCP delta update on prev: an empty field is unchanged, ^N means N unchanged fields,
// # is null, $ is the empty string, any other value is percent encoded text.
func decodeFields(prev []string, data string, n int) (cur []string, changed []bool, err error) {
	cur, changed = make([]string, n), make([]bool, n)
	copy(cur, prev)
	pos := 0
	for _, tok := range strings.Split(data, "|") {
		switch {
		case tok == "":
			pos++
		case tok[0] == '^':
			skip, perr := strconv.Atoi(tok[1:])
			if perr != nil {
				return nil, nil, fmt.Errorf("bad unchanged count %q", tok)
			}
			pos += skip
		default:
			if pos >= n {
				return nil, nil, fmt.Errorf("update has more than %d fields", n)
			}
			val := ""
			if tok != "#" && tok != "$" {
				var uerr error
				if val, uerr = url.PathUnescape(tok); uerr != nil {
					return nil, nil, uerr
				}
			}
			cur[pos], changed[pos] = val, true
			pos++
		}
	}
	return cur, changed, nil
}

// streamAuth returns session tokens usable by Lightstreamer (v2 CST tokens). OAuth mode logs in separately for them.
func (e *IG) streamAuth(acc string, fresh bool) (*session, *errs.Error) {
	if e.useOAuth() {
		return e.login(acc, false)
	}
	if fresh {
		e.setSession(acc, nil)
	}
	return e.ensureSession(acc)
}

// decodeStream is Exchange.WsDecode: the frame stays as Text.
func decodeStream(client *banexg.WsClient, raw []byte) (*banexg.WsMsg, *errs.Error) {
	return &banexg.WsMsg{Event: "update", Text: string(raw)}, nil
}
