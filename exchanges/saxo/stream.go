package saxo

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// Saxo streaming: one websocket per credential account (context id), subscriptions are created over REST
// with that ContextId and their messages arrive on the socket.
//
// Binary frame layout (little endian), several messages per frame:
//
//	8 bytes  message id (uint64)         2 bytes  reserved
//	1 byte   reference id size S         S bytes  reference id (ASCII)
//	1 byte   payload format (0 JSON, 1 protobuf)
//	4 bytes  payload size (uint32)       N bytes  payload
//
// Reference ids starting with "_" are control messages (_heartbeat, _resetsubscriptions, _disconnect).
const (
	kindPrice   = "book"
	kindBalance = "balance"
	kindEns     = "mytrades"

	frameHead    = 8 + 2 + 1
	maxSeenKeys  = 4096
	refreshRate  = 1000 // ms between price updates
	balanceRate  = 10000
	ensActivity  = "Orders"
	subscribeFmt = "application/json"
)

// frameMsg is one message of a stream frame.
type frameMsg struct {
	ID      uint64
	Ref     string
	Format  byte
	Payload []byte
}

var errFrame = errors.New("saxo stream frame is truncated")

// parseFrames splits a binary websocket frame into its messages.
func parseFrames(raw []byte) ([]frameMsg, error) {
	var res []frameMsg
	for len(raw) > 0 {
		if len(raw) < frameHead {
			return res, errFrame
		}
		id := binary.LittleEndian.Uint64(raw)
		refLen := int(raw[10])
		pos := frameHead + refLen
		if len(raw) < pos+5 {
			return res, errFrame
		}
		ref := string(raw[frameHead:pos])
		format := raw[pos]
		size := int(binary.LittleEndian.Uint32(raw[pos+1:]))
		pos += 5
		if size < 0 || len(raw) < pos+size {
			return res, errFrame
		}
		res = append(res, frameMsg{ID: id, Ref: ref, Format: format, Payload: raw[pos : pos+size]})
		raw = raw[pos+size:]
	}
	return res, nil
}

// sub is one subscription of a stream.
type sub struct {
	base   string // reference id without generation
	ref    string // current reference id on the server
	gen    int
	kind   string
	method string // POST api of the subscription
	del    string // DELETE api, "" when none
	body   map[string]interface{}
	symbol string
	uic    int64
	at     string
	limit  int

	state map[string]interface{} // snapshot with the deltas applied
	ready bool                   // snapshot received
	queue []json.RawMessage      // deltas that arrived before the snapshot
	book  *banexg.OrderBook      // the one book pushed for the symbol
}

type stream struct {
	lock sync.Mutex
	ctx  string // current context id
	subs map[string]*sub
	seen map[string]bool // ENS events already handled
}

func (e *Saxo) streamOf(acc string) *stream {
	e.lock.Lock()
	defer e.lock.Unlock()
	st := e.streams[acc]
	if st == nil {
		st = &stream{subs: map[string]*sub{}, seen: map[string]bool{}}
		e.streams[acc] = st
	}
	return st
}

func chanKey(url, acc, kind string) string { return acc + "@" + url + "#" + kind }

// wsURL is the websocket endpoint without credentials; the context id and token are added per dial.
func (e *Saxo) wsURL() string {
	host := e.GetHost(HostStream)
	if rest, ok := strings.CutPrefix(host, "https"); ok {
		host = "wss" + rest
	} else if rest, ok := strings.CutPrefix(host, "http"); ok {
		host = "ws" + rest
	}
	return host + "/connect"
}

func newContextID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "banexg" + hex.EncodeToString(b)
}

// dialURL is Exchange.WsRefreshURL: a new context id and the current token for every (re)connect.
func (e *Saxo) dialURL(base, _, acc string) (string, error) {
	if err := e.ensureToken(acc, ""); err != nil {
		return "", err
	}
	token, err := e.accessToken(acc)
	if err != nil {
		return "", err
	}
	st := e.streamOf(acc)
	st.lock.Lock()
	st.ctx = newContextID()
	ctx := st.ctx
	st.lock.Unlock()
	return base + "?contextId=" + ctx + "&authorization=" + url.QueryEscape("BEARER "+token), nil
}

// reauthStream tells the stream the access token changed (PUT /authorize), keeping the socket alive.
func (e *Saxo) reauthStream(acc string) {
	st := e.streamOf(acc)
	st.lock.Lock()
	ctx := st.ctx
	st.lock.Unlock()
	if ctx == "" {
		return
	}
	if _, err := e.call("reauthStream", MethodReauth, map[string]interface{}{banexg.ParamAccount: acc, "contextid": ctx}); err != nil {
		log.Warn("saxo stream reauthorize fail", zap.Error(err))
	}
}

// openClient makes sure the websocket of the account is connected.
func (e *Saxo) openClient(acc string) *errs.Error {
	_, err := e.GetClient(e.wsURL(), banexg.MarketSpot, acc)
	return err
}

// payloadItems reads a message payload: an object, or an array of objects.
func payloadItems(payload []byte) []json.RawMessage {
	payload = []byte(strings.TrimSpace(string(payload)))
	if len(payload) == 0 {
		return nil
	}
	if payload[0] == '[' {
		var arr []json.RawMessage
		if json.Unmarshal(payload, &arr) == nil {
			return arr
		}
		return nil
	}
	return []json.RawMessage{payload}
}

// mergeDelta applies a delta on a snapshot: objects merge recursively, everything else (arrays included) replaces.
func mergeDelta(dst, delta map[string]interface{}) {
	for k, v := range delta {
		if dm, ok := v.(map[string]interface{}); ok {
			if cur, ok := dst[k].(map[string]interface{}); ok {
				mergeDelta(cur, dm)
				continue
			}
		}
		dst[k] = v
	}
}

// decodeFrame is Exchange.WsDecode: it handles every message of the frame and reports it as consumed.
func (e *Saxo) decodeFrame(client *banexg.WsClient, raw []byte) (*banexg.WsMsg, *errs.Error) {
	e.handleFrame(client.AccName, raw)
	return nil, nil
}

func (e *Saxo) handleFrame(acc string, raw []byte) {
	msgs, err := parseFrames(raw)
	if err != nil {
		log.Warn("saxo bad stream frame", zap.Error(err))
	}
	for _, m := range msgs {
		if m.Format != 0 {
			log.Warn("saxo stream sent a non JSON payload", zap.String("ref", m.Ref), zap.Uint8("format", m.Format))
			continue
		}
		if strings.HasPrefix(m.Ref, "_") {
			e.handleControl(acc, m)
			continue
		}
		e.handleData(acc, m.Ref, m.Payload)
	}
}

func (e *Saxo) handleControl(acc string, m frameMsg) {
	switch m.Ref {
	case "_heartbeat":
		for _, it := range payloadItems(m.Payload) {
			var hb struct {
				Heartbeats []struct {
					OriginatingReferenceId string `json:"OriginatingReferenceId"`
					Reason                 string `json:"Reason"`
				} `json:"Heartbeats"`
			}
			if json.Unmarshal(it, &hb) == nil {
				for _, h := range hb.Heartbeats {
					if h.Reason == "SubscriptionPermanentlyDisabled" {
						log.Warn("saxo subscription permanently disabled", zap.String("ref", h.OriginatingReferenceId))
					}
				}
			}
		}
	case "_resetsubscriptions":
		var refs []string
		for _, it := range payloadItems(m.Payload) {
			var rs struct {
				TargetReferenceIds []string `json:"TargetReferenceIds"`
			}
			if json.Unmarshal(it, &rs) == nil {
				refs = append(refs, rs.TargetReferenceIds...)
			}
		}
		if !e.IsReplay() {
			go e.resubscribe(acc, refs)
		}
	case "_disconnect":
		log.Warn("saxo stream disconnected by the server, reconnecting")
		if client, ok := e.FindWSClient(acc + "@" + e.wsURL()); ok && !e.IsReplay() {
			go func() {
				conns, lock := client.LockConns()
				defer lock.Unlock()
				for _, conn := range conns {
					_ = conn.ReConnect()
				}
			}()
		}
	}
}

// handleData applies a data message to its subscription.
func (e *Saxo) handleData(acc, ref string, payload []byte) {
	st := e.streamOf(acc)
	st.lock.Lock()
	s := st.subs[ref]
	if s == nil {
		st.lock.Unlock()
		return
	}
	items := payloadItems(payload)
	if !s.ready && s.kind != kindEns {
		s.queue = append(s.queue, items...)
		st.lock.Unlock()
		return
	}
	var out func()
	if s.kind == kindEns {
		out = e.handleEvents(acc, st, items)
	} else {
		for _, it := range items {
			applyDelta(s, it)
		}
		out = e.emit(acc, s)
	}
	st.lock.Unlock()
	if out != nil {
		out()
	}
}

func applyDelta(s *sub, raw json.RawMessage) {
	var delta map[string]interface{}
	if json.Unmarshal(raw, &delta) != nil {
		return
	}
	if s.state == nil {
		s.state = map[string]interface{}{}
	}
	mergeDelta(s.state, delta)
}

// setSnapshot stores the snapshot of a subscription and applies the deltas queued meanwhile.
func (e *Saxo) setSnapshot(acc string, ref string, snapshot json.RawMessage) {
	st := e.streamOf(acc)
	st.lock.Lock()
	s := st.subs[ref]
	if s == nil {
		st.lock.Unlock()
		return
	}
	s.state = map[string]interface{}{}
	if len(snapshot) > 0 {
		_ = json.Unmarshal(snapshot, &s.state)
	}
	for _, it := range s.queue {
		applyDelta(s, it)
	}
	s.queue, s.ready = nil, true
	var out func()
	if s.kind != kindEns {
		out = e.emit(acc, s)
	}
	st.lock.Unlock()
	if out != nil {
		out()
	}
}

// emit builds the output of a price or balance subscription; the returned func writes it (outside the lock).
func (e *Saxo) emit(acc string, s *sub) func() {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return nil
	}
	switch s.kind {
	case kindPrice:
		var p Price
		if json.Unmarshal(raw, &p) != nil {
			return nil
		}
		p.Uic, p.AssetType = s.uic, s.at
		fresh := e.bookOf(&p, s.limit)
		fresh.Symbol = s.symbol
		if s.book == nil {
			s.book = fresh
			e.OdBookLock.Lock()
			e.OrderBooks[s.symbol] = fresh
			e.OdBookLock.Unlock()
		} else {
			s.book.Update(fresh)
		}
		book := s.book
		return func() { banexg.WriteOutChan(e.Exchange, chanKey(e.wsURL(), acc, kindPrice), book, true) }
	case kindBalance:
		var b Balance
		if json.Unmarshal(raw, &b) != nil || b.Currency == "" {
			return nil
		}
		bal := balanceOf(&b, banexg.InfoOf(utils.SafeParams(s.state)), e.MilliSeconds())
		return func() { banexg.WriteOutChan(e.Exchange, chanKey(e.wsURL(), acc, kindBalance), bal, true) }
	}
	return nil
}

// handleEvents converts ENS order events to my trades. Events are not deltas: a message holds the events
// themselves. Replayed events (after a reconnect) are dropped by (OrderId, SequenceId).
func (e *Saxo) handleEvents(acc string, st *stream, items []json.RawMessage) func() {
	var trades []*banexg.MyTrade
	for _, it := range items {
		var wrap struct {
			Data []json.RawMessage `json:"Data"`
		}
		list := []json.RawMessage{it}
		if json.Unmarshal(it, &wrap) == nil && len(wrap.Data) > 0 {
			list = wrap.Data
		}
		for _, raw := range list {
			o, info, err := utils.DecodeItem[OrderRaw](raw)
			if err != nil || o.ActivityType != ensActivity || o.FillAmount <= 0 {
				continue
			}
			key := string(o.OrderId) + ":" + string(o.SequenceId)
			if st.seen[key] {
				continue
			}
			if len(st.seen) >= maxSeenKeys {
				st.seen = map[string]bool{}
			}
			st.seen[key] = true
			trades = append(trades, e.myTrade(o, key, info))
		}
	}
	if len(trades) == 0 {
		return nil
	}
	return func() {
		for _, t := range trades {
			banexg.WriteOutChan(e.Exchange, chanKey(e.wsURL(), acc, kindEns), t, false)
		}
	}
}

// myTrade converts a fill event: FillAmount and ExecutionPrice describe this fill, FilledAmount and
// AveragePrice the whole order.
func (e *Saxo) myTrade(o *OrderRaw, id string, info *banexg.Info) *banexg.MyTrade {
	price := float64(o.ExecutionPrice)
	if price == 0 {
		price = float64(o.AveragePrice)
	}
	amt := float64(o.FillAmount)
	typ := o.OrderType
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: id, Symbol: e.symbolOf(o.Uic, o.AssetType), Side: strings.ToLower(o.BuySell), Type: odTypeOut[typ],
			Amount: amt, Price: price, Cost: amt * price, Order: string(o.OrderId), Timestamp: utils.ParseTimeMs(o.ActivityTime), Info: info},
		Filled: float64(o.FilledAmount), ClientID: o.ExternalReference, Average: float64(o.AveragePrice), State: orderStatus(o), Info: info,
	}
}

// subscribe registers a subscription and, unless replaying, connects the socket and creates it on the server.
func (e *Saxo) subscribe(acc string, s *sub) *errs.Error {
	st := e.streamOf(acc)
	st.lock.Lock()
	if old := st.subs[s.ref]; old != nil {
		st.lock.Unlock()
		return nil // already subscribed
	}
	s.base = s.ref
	st.subs[s.ref] = s
	st.lock.Unlock()
	if e.IsReplay() {
		return nil
	}
	if err := e.openClient(acc); err != nil {
		e.forget(acc, s.ref)
		return err
	}
	if err := e.post(acc, s, ""); err != nil {
		e.forget(acc, s.ref)
		return err
	}
	return nil
}

func (e *Saxo) forget(acc, ref string) {
	st := e.streamOf(acc)
	st.lock.Lock()
	delete(st.subs, ref)
	st.lock.Unlock()
}

// post creates the subscription on the server (replacing the one of oldRef when given) and applies its snapshot.
func (e *Saxo) post(acc string, s *sub, oldRef string) *errs.Error {
	st := e.streamOf(acc)
	st.lock.Lock()
	body := utils.SafeParams(s.body)
	body["ContextId"], body["ReferenceId"], body["Format"] = st.ctx, s.ref, subscribeFmt
	if oldRef != "" {
		body["ReplaceReferenceId"] = oldRef
	}
	s.ready, s.state, s.queue = false, nil, nil
	st.lock.Unlock()
	body[banexg.ParamAccount] = acc
	raw, err := e.call("post", s.method, body)
	if err != nil {
		return err
	}
	var rsp struct {
		Snapshot json.RawMessage `json:"Snapshot"`
	}
	_ = json.Unmarshal(raw, &rsp)
	e.DumpWS("saxoSnap", []string{acc, s.ref, string(rsp.Snapshot)})
	e.setSnapshot(acc, s.ref, rsp.Snapshot)
	return nil
}

// resubscribe recreates subscriptions after _resetsubscriptions (refs empty: all of the account) with a new
// reference id, replacing the old one.
func (e *Saxo) resubscribe(acc string, refs []string) {
	st := e.streamOf(acc)
	st.lock.Lock()
	var list []*sub
	if len(refs) == 0 {
		for _, s := range st.subs {
			list = append(list, s)
		}
	} else {
		for _, r := range refs {
			if s := st.subs[r]; s != nil {
				list = append(list, s)
			}
		}
	}
	st.lock.Unlock()
	for _, s := range list {
		st.lock.Lock()
		old := s.ref
		s.gen++
		s.ref = s.base + "g" + strconv.Itoa(s.gen)
		delete(st.subs, old)
		st.subs[s.ref] = s
		st.lock.Unlock()
		if err := e.post(acc, s, old); err != nil {
			log.Warn("saxo resubscribe fail", zap.String("ref", s.base), zap.Error(err))
		}
	}
}

// onReCon is Exchange.OnWsReCon: the socket has a new context after a reconnect, so every subscription is
// created again. Order events missed meanwhile are not replayed: use FetchOrder / FetchOrders to reconcile.
func (e *Saxo) onReCon(client *banexg.WsClient, _ int) *errs.Error {
	st := e.streamOf(client.AccName)
	st.lock.Lock()
	var list []*sub
	for _, s := range st.subs {
		list = append(list, s)
	}
	st.lock.Unlock()
	for _, s := range list {
		if err := e.post(client.AccName, s, ""); err != nil {
			return err
		}
	}
	return nil
}

// unsubscribe removes subscriptions from the server (best effort) and the registry.
func (e *Saxo) unsubscribe(acc string, refs ...string) {
	st := e.streamOf(acc)
	for _, ref := range refs {
		st.lock.Lock()
		s := st.subs[ref]
		ctx := st.ctx
		delete(st.subs, ref)
		st.lock.Unlock()
		if s == nil || s.del == "" || e.IsReplay() {
			continue
		}
		p := map[string]interface{}{banexg.ParamAccount: acc, "ContextId": ctx, "ReferenceId": s.ref}
		if _, err := e.call("unsubscribe", s.del, p); err != nil {
			log.Warn("saxo unsubscribe fail", zap.String("ref", s.ref), zap.Error(err))
		}
	}
	st.lock.Lock()
	empty := len(st.subs) == 0
	st.lock.Unlock()
	if client, ok := e.FindWSClient(acc + "@" + e.wsURL()); ok && empty {
		client.Close()
	}
}
