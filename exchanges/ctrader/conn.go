package ctrader

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// The Open API speaks one envelope ({clientMsgId, payloadType, payload}) over a long lived connection: requests are
// answered by a message carrying the same clientMsgId, everything else (quotes, executions ...) is pushed. JSON is
// used on port 5036 (the protobuf port 5035 carries the same messages, see readme.md for the choice).
const (
	callTimeout    = 15 * time.Second
	heartbeatEvery = 10 * time.Second // the Open API asks for a heartbeat every 10s
	readIdle       = 40 * time.Second // the proxy answers pings, so every healthy connection gets a pong within 10s
	quoteWait      = 5 * time.Second
	subChunk       = 200
	gapNormal      = 25 * time.Millisecond  // limit: 50 requests/s per connection
	gapHistory     = 220 * time.Millisecond // limit: 5 historical requests/s per connection
)

// pace spaces requests by a minimal gap.
type pace struct {
	mu   sync.Mutex
	next time.Time
	gap  time.Duration
}

func (p *pace) wait() {
	p.mu.Lock()
	now := time.Now()
	at := now
	if p.next.After(now) {
		at = p.next
	}
	p.next = at.Add(p.gap)
	p.mu.Unlock()
	if d := at.Sub(now); d > 0 {
		time.Sleep(d)
	}
}

// quote is the last known top of book of a symbol (a spot event may update one side only).
type quote struct {
	bid, ask, sessionClose float64
	ts                     int64
}

type depthQ struct {
	isBid       bool
	price, size float64
}

// sess is the connection of one credential account: authentication, request/response matching, heartbeat,
// reconnect with subscription restore, and the state fed by pushes (quotes, depth, bars).
type sess struct {
	e   *CTrader
	acc string

	connMu sync.Mutex // serializes connecting
	mu     sync.Mutex // guards everything below
	wmu    sync.Mutex // serializes writes
	ws     *websocket.Conn
	ready  bool
	closed bool
	keep   bool // reconnect automatically after a drop
	ctid   int64
	rpcs   banexg.WsRpc[string, *Frame] // request waiters by clientMsgId
	byOrd  map[int64]string             // order id -> clientMsgId of the request waiting for its later execution events

	spots   map[int64]map[string]bool // symbol id -> owners of the spot subscription
	depth   map[int64]int             // symbol id -> order book limit
	bars    map[string]bool           // "id:period"
	quotes  map[int64]*quote
	books   map[int64]map[int64]depthQ // symbol id -> depth quote id -> quote
	sched   map[string]bool            // pending coalesced refreshes
	watch   map[string]bool            // balance / positions pushes requested
	info    *accInfo
	timeout time.Duration // request timeout
	beat    time.Duration // heartbeat interval
	paceN   pace
	paceH   pace
	subSeq  int
}

func newSess(e *CTrader, acc string) *sess {
	return &sess{e: e, acc: acc, rpcs: banexg.WsRpc[string, *Frame]{Buf: 16}, byOrd: map[int64]string{},
		spots: map[int64]map[string]bool{}, depth: map[int64]int{}, bars: map[string]bool{},
		quotes: map[int64]*quote{}, books: map[int64]map[int64]depthQ{}, sched: map[string]bool{}, watch: map[string]bool{},
		timeout: callTimeout, beat: heartbeatEvery, paceN: pace{gap: gapNormal}, paceH: pace{gap: gapHistory}}
}

func (s *sess) setKeep(v bool) {
	s.mu.Lock()
	s.keep = v
	s.mu.Unlock()
}

func (s *sess) ctidID() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctid
}

// ensure connects and authenticates when the connection is down.
func (s *sess) ensure() *errs.Error {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	s.mu.Lock()
	closed, ready := s.closed, s.ready
	s.mu.Unlock()
	if closed {
		return errs.NewMsg(errs.CodeShutdown, "ctrader connection closed")
	}
	if ready {
		return nil
	}
	return s.connect()
}

func (s *sess) connect() *errs.Error {
	d := websocket.Dialer{HandshakeTimeout: s.timeout, Proxy: s.e.Proxy}
	ws, _, err := d.Dial(s.e.GetHost(HostWs), nil)
	if err != nil {
		return errs.New(errs.CodeConnectFail, err)
	}
	s.mu.Lock()
	s.ws = ws
	s.rpcs.Open()
	s.mu.Unlock()
	go s.readLoop(ws)
	go s.heartbeat(ws)
	if err2 := s.authenticate(); err2 != nil {
		s.drop(ws)
		return err2
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	return nil
}

// authenticate runs the two step login: application (client id and secret), then the trading account (OAuth
// access token). An invalid access token is renewed once with the refresh token.
func (s *sess) authenticate() *errs.Error {
	_, creds, err := s.e.GetAccountCreds(s.acc)
	if err != nil {
		return err
	}
	appReq := map[string]interface{}{"clientId": creds.ApiKey, "clientSecret": creds.Secret}
	if err = s.rpc(ptAppAuthReq, appReq, s.answer(ptAppAuthReq, nil)); err != nil {
		return err
	}
	err = s.authAccount()
	if isUnauthorized(err) && s.e.refreshToken(s) == nil {
		err = s.authAccount()
	}
	return err
}

func (s *sess) authAccount() *errs.Error {
	token, uid := s.e.tokenOf(s.acc)
	ctid, _ := strconv.ParseInt(uid, 10, 64)
	if ctid == 0 {
		var err *errs.Error
		if ctid, err = s.discoverAccount(token); err != nil {
			return err
		}
	}
	err := s.rpc(ptAccountAuth, map[string]interface{}{"ctidTraderAccountId": ctid, "accessToken": token},
		s.answer(ptAccountAuth, nil))
	if err == nil {
		s.mu.Lock()
		s.ctid = ctid
		s.mu.Unlock()
	}
	return err
}

// discoverAccount picks the only account of the token that matches the environment (live or demo).
func (s *sess) discoverAccount(token string) (int64, *errs.Error) {
	var rsp struct {
		Accounts []struct {
			ID    int64  `json:"ctidTraderAccountId"`
			Live  bool   `json:"isLive"`
			Login int64  `json:"traderLogin"`
			Title string `json:"brokerTitleShort"`
		} `json:"ctidTraderAccount"`
	}
	if err := s.rpc(ptAccountsReq, map[string]interface{}{"accessToken": token}, s.answer(ptAccountsReq, &rsp)); err != nil {
		return 0, err
	}
	var ids []int64
	var desc []string
	for _, a := range rsp.Accounts {
		if a.Live == !s.e.Hosts.TestNet {
			ids = append(ids, a.ID)
			desc = append(desc, strconv.FormatInt(a.ID, 10)+" ("+a.Title+" login "+strconv.FormatInt(a.Login, 10)+")")
		}
	}
	if len(ids) != 1 {
		return 0, errs.NewMsg(errs.CodeParamRequired, "token has %d accounts in this environment, set UID to one of %v", len(ids), desc)
	}
	s.e.setUID(s.acc, strconv.FormatInt(ids[0], 10))
	return ids[0], nil
}

// answer returns the frame handler of a plain request: done at the response type, decoding it into out.
func (s *sess) answer(typ int, out interface{}) func(*Frame) (bool, *errs.Error) {
	return func(f *Frame) (bool, *errs.Error) {
		if f.PayloadType != resOf(typ) {
			return false, nil
		}
		if out != nil {
			if err := utils.UnmarshalTo(f.Payload, out); err != nil {
				return false, err
			}
		}
		return true, nil
	}
}

// call sends an account scoped request (connecting first) and decodes the response into out.
// okCodes are error codes that count as success.
func (s *sess) call(typ int, body map[string]interface{}, out interface{}, okCodes ...string) *errs.Error {
	if err := s.ensure(); err != nil {
		return err
	}
	if body == nil {
		body = map[string]interface{}{}
	}
	body["ctidTraderAccountId"] = s.ctidID()
	return s.rpc(typ, body, s.answer(typ, out), okCodes...)
}

func (s *sess) unregister(id string) {
	s.mu.Lock()
	s.rpcs.Forget(id)
	for oid, rid := range s.byOrd {
		if rid == id {
			delete(s.byOrd, oid)
		}
	}
	s.mu.Unlock()
}

func (s *sess) write(ws *websocket.Conn, f *outFrame) *errs.Error {
	data, err := json.Marshal(f)
	if err != nil {
		return errs.New(errs.CodeMarshalFail, err)
	}
	s.wmu.Lock()
	_ = ws.SetWriteDeadline(time.Now().Add(s.timeout))
	err = ws.WriteMessage(websocket.TextMessage, data)
	s.wmu.Unlock()
	if err != nil {
		s.drop(ws)
		return errs.New(errs.CodeNetFail, err)
	}
	return nil
}

// rpc sends one request and feeds every frame answering it to on until it reports done. Error responses end
// the call with a neutral error, except for okCodes.
func (s *sess) rpc(typ int, body interface{}, on func(*Frame) (bool, *errs.Error), okCodes ...string) *errs.Error {
	s.mu.Lock()
	ws := s.ws
	s.mu.Unlock()
	if ws == nil {
		return errs.NewMsg(errs.CodeConnectFail, "ctrader connection is down") // nothing was sent
	}
	id := strconv.FormatUint(s.rpcs.NextID(), 10)
	w, err := s.rpcs.Start(id, nil)
	if err != nil {
		return err
	}
	defer s.unregister(id)
	if histTypes[typ] {
		s.paceH.wait()
	} else {
		s.paceN.wait()
	}
	if err = s.write(ws, &outFrame{ClientMsgID: id, PayloadType: typ, Payload: body}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	for {
		f, err := w.Recv(ctx)
		if err != nil {
			if err.Code == errs.CodeTimeout {
				err = errs.NewMsg(errs.CodeTimeout, "ctrader request %d timeout", typ)
			}
			return err
		}
		switch f.PayloadType {
		case ptErrorRes, ptErrorCommon, ptOrderErrEvent:
			var er ErrorRes
			_ = json.Unmarshal(f.Payload, &er)
			if slices.Contains(okCodes, er.ErrorCode) {
				return nil
			}
			return apiError(er.ErrorCode, er.Description)
		}
		done, err := on(f)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
	}
}

func (s *sess) readLoop(ws *websocket.Conn) {
	defer s.drop(ws)
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(readIdle)) })
	for {
		_ = ws.SetReadDeadline(time.Now().Add(readIdle))
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		s.dispatch(data)
	}
}

// dispatch hands a frame to the request waiting for it, and events to the push handler.
func (s *sess) dispatch(data []byte) {
	var f Frame
	if err := json.Unmarshal(data, &f); err != nil {
		log.Warn("ctrader invalid frame", zap.Error(err))
		return
	}
	f.Payload = normalizeNums(f.Payload)
	s.route(&f)
	if eventTypes[f.PayloadType] {
		s.e.DumpWS("wsMsg", []string{s.acc, string(data)})
		s.handle(&f)
	}
}

// route delivers a frame to the request waiting for it: by request id, or for later execution events of an order
// (which the server may send without the request id) by order id. The order is bound to the waiter here, in
// read order, so an event that follows its acceptance immediately cannot be missed.
func (s *sess) route(f *Frame) {
	var oid int64
	if f.PayloadType == ptExecEvent {
		var p struct {
			Order *struct {
				OrderID int64 `json:"orderId"`
			} `json:"order"`
		}
		if json.Unmarshal(f.Payload, &p) == nil && p.Order != nil {
			oid = p.Order.OrderID
		}
	}
	found, sent := s.rpcs.Route(f.ClientMsgID, f)
	if oid > 0 {
		s.mu.Lock()
		if found {
			s.byOrd[oid] = f.ClientMsgID
		} else if id, ok := s.byOrd[oid]; ok {
			if found, sent = s.rpcs.Route(id, f); !found {
				delete(s.byOrd, oid) // its request is gone
			}
		}
		s.mu.Unlock()
	}
	if found && !sent {
		log.Warn("ctrader waiter full, frame dropped", zap.Int("type", f.PayloadType))
	}
}

func (s *sess) heartbeat(ws *websocket.Conn) {
	t := time.NewTicker(s.beat)
	defer t.Stop()
	for range t.C {
		s.mu.Lock()
		cur := s.ws
		s.mu.Unlock()
		if cur != ws {
			return
		}
		if s.write(ws, &outFrame{PayloadType: ptHeartbeat, Payload: struct{}{}}) != nil {
			return
		}
		s.wmu.Lock()
		_ = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(s.timeout))
		s.wmu.Unlock()
	}
}

// drop closes ws when it is still the current connection and fails every pending request.
func (s *sess) drop(ws *websocket.Conn) {
	_ = ws.Close()
	s.mu.Lock()
	if s.ws != ws {
		s.mu.Unlock()
		return
	}
	s.ws, s.ready = nil, false
	s.rpcs.Fail()
	s.byOrd = map[int64]string{}
	keep, closed := s.keep, s.closed
	s.mu.Unlock()
	if keep && !closed {
		go s.reconnect()
	}
}

func (s *sess) reconnect() {
	stopped := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.closed || !s.keep
	}
	banexg.Reconnect("ctrader", stopped, s.ensure, s.restore, zap.String("acc", s.acc))
}

func (s *sess) close() {
	s.mu.Lock()
	s.closed, s.keep = true, false
	ws := s.ws
	s.mu.Unlock()
	if ws != nil {
		s.drop(ws)
	}
}

// ---- subscriptions (tracked per session so a reconnect can restore them) ----

func chunks(ids []int64) [][]int64 {
	var res [][]int64
	for len(ids) > 0 {
		n := min(len(ids), subChunk)
		res, ids = append(res, ids[:n]), ids[n:]
	}
	return res
}

// subSpots subscribes spot quotes of ids for an owner; the server subscription exists while any owner holds it.
func (s *sess) subSpots(owner string, ids []int64) *errs.Error {
	s.mu.Lock()
	var fresh []int64
	for _, id := range ids {
		if s.spots[id] == nil {
			s.spots[id] = map[string]bool{}
			fresh = append(fresh, id)
		}
		s.spots[id][owner] = true
	}
	s.mu.Unlock()
	for _, part := range chunks(fresh) {
		body := map[string]interface{}{"symbolId": part, "subscribeToSpotTimestamp": true}
		if err := s.call(ptSubSpotsReq, body, nil, "ALREADY_SUBSCRIBED"); err != nil {
			s.releaseSpots(owner, ids)
			return err
		}
	}
	return nil
}

// releaseSpots removes the owner and returns the ids nobody holds any more.
func (s *sess) releaseSpots(owner string, ids []int64) []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var gone []int64
	for _, id := range ids {
		if m := s.spots[id]; m != nil {
			delete(m, owner)
			if len(m) == 0 {
				delete(s.spots, id)
				delete(s.quotes, id)
				gone = append(gone, id)
			}
		}
	}
	return gone
}

func (s *sess) unsubSpots(owner string, ids []int64) {
	for _, part := range chunks(s.releaseSpots(owner, ids)) {
		_ = s.call(ptUnsubSpotsReq, map[string]interface{}{"symbolId": part}, nil, "NOT_SUBSCRIBED_TO_SPOTS")
	}
}

func (s *sess) subDepth(ids []int64, limit int) *errs.Error {
	s.mu.Lock()
	var fresh []int64
	for _, id := range ids {
		if _, ok := s.depth[id]; !ok {
			fresh = append(fresh, id)
		}
		s.depth[id] = limit
	}
	s.mu.Unlock()
	for _, part := range chunks(fresh) {
		if err := s.call(ptSubDepthReq, map[string]interface{}{"symbolId": part}, nil, "ALREADY_SUBSCRIBED"); err != nil {
			s.mu.Lock()
			for _, id := range part {
				delete(s.depth, id)
			}
			s.mu.Unlock()
			return err
		}
	}
	return nil
}

func (s *sess) unsubDepth(ids []int64) {
	s.mu.Lock()
	var gone []int64
	for _, id := range ids {
		if _, ok := s.depth[id]; ok {
			delete(s.depth, id)
			delete(s.books, id)
			gone = append(gone, id)
		}
	}
	s.mu.Unlock()
	for _, part := range chunks(gone) {
		_ = s.call(ptUnsubDepthReq, map[string]interface{}{"symbolId": part}, nil, "NOT_SUBSCRIBED_TO_SPOTS")
	}
}

func barKey(id int64, period int) string {
	return strconv.FormatInt(id, 10) + ":" + strconv.Itoa(period)
}

func (s *sess) subBars(id int64, period int, on bool) *errs.Error {
	key := barKey(id, period)
	s.mu.Lock()
	had := s.bars[key]
	if on {
		s.bars[key] = true
	} else {
		delete(s.bars, key)
	}
	s.mu.Unlock()
	if had == on {
		return nil
	}
	typ := ptSubBarsReq
	if !on {
		typ = ptUnsubBarsReq
	}
	err := s.call(typ, map[string]interface{}{"symbolId": id, "period": period}, nil, "ALREADY_SUBSCRIBED")
	if err != nil && on {
		s.mu.Lock()
		delete(s.bars, key)
		s.mu.Unlock()
	}
	return err
}

// restore resubscribes everything after an automatic reconnect.
func (s *sess) restore() {
	s.mu.Lock()
	spots := make([]int64, 0, len(s.spots))
	for id := range s.spots {
		spots = append(spots, id)
	}
	depth := make([]int64, 0, len(s.depth))
	for id := range s.depth {
		depth = append(depth, id)
	}
	bars := make([]string, 0, len(s.bars))
	for k := range s.bars {
		bars = append(bars, k)
	}
	s.books = map[int64]map[int64]depthQ{}
	s.mu.Unlock()
	for _, part := range chunks(spots) {
		if err := s.call(ptSubSpotsReq, map[string]interface{}{"symbolId": part, "subscribeToSpotTimestamp": true}, nil,
			"ALREADY_SUBSCRIBED"); err != nil {
			log.Warn("ctrader resubscribe spots failed", zap.String("err", err.Short()))
		}
	}
	for _, part := range chunks(depth) {
		if err := s.call(ptSubDepthReq, map[string]interface{}{"symbolId": part}, nil, "ALREADY_SUBSCRIBED"); err != nil {
			log.Warn("ctrader resubscribe depth failed", zap.String("err", err.Short()))
		}
	}
	for _, k := range bars {
		var id, period int64
		if n, _ := splitBarKey(k); n != nil {
			id, period = n[0], n[1]
		}
		body := map[string]interface{}{"symbolId": id, "period": period}
		if err := s.call(ptSubBarsReq, body, nil, "ALREADY_SUBSCRIBED"); err != nil {
			log.Warn("ctrader resubscribe bars failed", zap.String("err", err.Short()))
		}
	}
	s.e.afterReconnect(s)
}

func splitBarKey(k string) ([]int64, bool) {
	a, b, ok := strings.Cut(k, ":")
	if !ok {
		return nil, false
	}
	id, _ := strconv.ParseInt(a, 10, 64)
	p, _ := strconv.ParseInt(b, 10, 64)
	return []int64{id, p}, true
}

// getQuotes returns the top of book of ids, subscribing temporarily to symbols nobody watches. Symbols
// without a quote after quoteWait (closed market) are missing from the result.
func (s *sess) getQuotes(ids []int64) (map[int64]quote, *errs.Error) {
	s.mu.Lock()
	s.subSeq++
	owner := "rest" + strconv.Itoa(s.subSeq)
	s.mu.Unlock()
	if err := s.subSpots(owner, ids); err != nil {
		return nil, err
	}
	defer s.unsubSpots(owner, ids)
	end := time.Now().Add(quoteWait)
	for {
		res := make(map[int64]quote, len(ids))
		s.mu.Lock()
		for _, id := range ids {
			if q := s.quotes[id]; q != nil && q.bid > 0 && q.ask > 0 {
				res[id] = *q
			}
		}
		s.mu.Unlock()
		if len(res) == len(ids) || time.Now().After(end) {
			return res, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}
