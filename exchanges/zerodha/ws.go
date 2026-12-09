package zerodha

import (
	"encoding/json"
	"net/url"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

const (
	wsMaxTokens   = 3000             // instruments per connection
	chDepth       = "depth"          // subscription key channel: payload is the instrument token
	chOrders      = "orders"         // pseudo subscription that keeps a connection open for order postbacks
	wsStaleAfter  = 10 * time.Second // the server sends a heartbeat every second or so
	wsCheckPeriod = 2 * time.Second
	evTicks       = "ticks"
	evOrder       = "order"
)

// decodeFrame is the WsDecode hook. Market data frames are binary and pass on as they are; text frames are JSON
// {"type": order|error|message, "data": ...}: only orders are dispatched. Heartbeats (1 byte) and the other text
// frames are handled here. A frame of any kind refreshes the liveness stamp.
func decodeFrame(e *Zerodha) banexg.FuncWsDecode {
	return func(client *banexg.WsClient, raw []byte) (*banexg.WsMsg, *errs.Error) {
		e.lastFrame.Store(e.MilliSeconds())
		if len(raw) < 2 {
			return nil, nil
		}
		if raw[0] != '{' { // a binary frame starts with a packet count, never with '{'
			return &banexg.WsMsg{Event: evTicks, Text: string(raw)}, nil
		}
		var msg struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			return nil, errs.New(errs.CodeWsInvalidMsg, err)
		}
		switch msg.Type {
		case evOrder:
			return &banexg.WsMsg{Event: evOrder, Text: string(msg.Data)}, nil
		case "error":
			log.Error("zerodha ws error", zap.String("msg", banexg.RedactLogText(string(msg.Data))))
		case "message":
			log.Info("zerodha ws message", zap.String("msg", banexg.RedactLogText(string(msg.Data))))
		}
		return nil, nil
	}
}

// dialURL builds the websocket URL with the credentials of the account before every (re)connect.
func (e *Zerodha) dialURL(base, _, acc string) (string, error) {
	name, creds, err := e.GetAccountCreds(acc)
	if err != nil {
		return "", err
	}
	tok := e.accessToken(name, creds)
	if tok == "" {
		return "", errs.NewMsg(errs.CodeCredsRequired, "access token required for the stream")
	}
	return base + "?" + url.Values{"api_key": {creds.ApiKey}, "access_token": {tok}}.Encode(), nil
}

// makeCheckWsTimeout reconnects a stream that went silent: Kite sends a heartbeat when idle, so a long gap means a
// dead connection (the SDKs use 5 seconds).
func makeCheckWsTimeout(e *Zerodha) func() {
	return func() {
		for e.WaitWsCheck(wsCheckPeriod) {
			now := e.MilliSeconds()
			last := e.lastFrame.Load()
			if last == 0 || now-last < wsStaleAfter.Milliseconds() {
				continue
			}
			e.lastFrame.Store(now)
			for _, client := range e.WSClientSnapshot() {
				conns, lock := client.LockConns()
				for id := range conns {
					log.Warn("zerodha ws silent, reconnecting", zap.Int("conn", id))
					client.FailConn(id, 0, false)
				}
				lock.Unlock()
			}
		}
	}
}

func subMsgs(tokens []string, unsub bool) []map[string]interface{} {
	vals := make([]uint32, len(tokens))
	for i, t := range tokens {
		n, _ := strconv.ParseUint(t, 10, 32)
		vals[i] = uint32(n)
	}
	if unsub {
		return []map[string]interface{}{{"a": "unsubscribe", "v": vals}}
	}
	return []map[string]interface{}{{"a": "subscribe", "v": vals}, {"a": "mode", "v": []interface{}{"full", vals}}}
}

func (e *Zerodha) wsClient(params map[string]interface{}) (*banexg.WsClient, *errs.Error) {
	return e.GetClient(e.GetHost(HostWs), banexg.MarketSpot, e.GetAccName(params))
}

// depthTokens returns the tokens of the depth keys.
func depthTokens(keys []string) []string {
	res := make([]string, 0, len(keys))
	for _, k := range keys {
		if _, payload := banexg.ParseWsKey(k); len(payload) > 0 {
			res = append(res, payload[0])
		}
	}
	return res
}

// WatchOrderBooks streams the 5 level book of stocks and derivatives (full mode packets). Every push is a new snapshot;
// limit is ignored.
func (e *Zerodha) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	var keys, tokens []string
	for _, sym := range symbols {
		m, err := e.marketOf(sym)
		if err != nil {
			return nil, err
		}
		tok := strconv.FormatUint(uint64(token(m)), 10)
		e.tokenMarkets.Store(token(m), m)
		keys, tokens = append(keys, banexg.WsKey(chDepth, tok)), append(tokens, tok)
	}
	client, err := e.wsClient(params)
	if err != nil {
		return nil, err
	}
	out := banexg.GetWsOutChan(e.Exchange, client.Prefix("book"), func(n int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, n) }, utils.SafeParams(params))
	if len(client.GetSubKeys(0))+len(keys) > wsMaxTokens {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "zerodha allows %d instruments per connection", wsMaxTokens)
	}
	e.lastFrame.Store(e.MilliSeconds())
	conn, err := client.AddSubs(0, keys)
	if err != nil {
		return nil, err
	}
	for _, msg := range subMsgs(tokens, false) {
		if err = client.Write(conn, msg, nil); err != nil {
			return nil, err
		}
	}
	e.AddWsChanRefs(client.Prefix("book"), symbols...)
	e.DumpWS("WatchOrderBooks", symbols)
	return out, nil
}

func (e *Zerodha) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	want := map[string]bool{}
	for _, sym := range symbols {
		m, err := e.marketOf(sym)
		if err != nil {
			return err
		}
		want[strconv.FormatUint(uint64(token(m)), 10)] = true
	}
	client, err := e.wsClient(params)
	if err != nil {
		return err
	}
	byConn := banexg.MatchSubKeys(client, chDepth, func(p []string) bool { return len(p) > 0 && want[p[0]] })
	err = banexg.WriteUnsubs(client, byConn, func(keys []string) ([]map[string]interface{}, *errs.Error) {
		return subMsgs(depthTokens(keys), true), nil
	})
	if err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix("book"), symbols...)
	return nil
}

// WatchMyTrades streams the fills of the account derived from the order postbacks of the stream (the cumulative fill of
// each pushed order is compared with the previous push). Orders placed outside this process are included.
func (e *Zerodha) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	client, err := e.wsClient(params)
	if err != nil {
		return nil, err
	}
	out := banexg.GetWsOutChan(e.Exchange, client.Prefix("mytrades"), func(n int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, n) }, utils.SafeParams(params))
	e.lastFrame.Store(e.MilliSeconds())
	if _, err := client.AddSubs(0, []string{banexg.WsKey(chOrders)}); err != nil {
		return nil, err
	}
	e.AddWsChanRefs(client.Prefix("mytrades"), "account")
	e.DumpWS("WatchMyTrades", []string{"account"})
	return out, nil
}

// makeHandleWsReCon subscribes the instruments again on the new connection (the server forgets them).
func makeHandleWsReCon(e *Zerodha) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		e.lastFrame.Store(e.MilliSeconds())
		tokens := depthTokens(filterKeys(client.GetSubKeys(connID), chDepth))
		if len(tokens) == 0 {
			return nil
		}
		conns, lock := client.LockConns()
		conn := conns[connID]
		lock.Unlock()
		for _, msg := range subMsgs(tokens, false) {
			if err := client.WriteRecoveryFor(conn, 0, msg, nil); err != nil {
				return err
			}
		}
		return nil
	}
}

func filterKeys(keys []string, channel string) []string {
	var res []string
	for _, k := range keys {
		if ch, _ := banexg.ParseWsKey(k); ch == channel {
			res = append(res, k)
		}
	}
	return res
}

func makeHandleWsMsg(e *Zerodha) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var err *errs.Error
		switch item.Event {
		case evTicks:
			err = e.handleTicks(client, []byte(item.Text))
		case evOrder:
			err = e.handleOrder(client, []byte(item.Text))
		}
		if err != nil {
			log.Error("handle zerodha ws msg fail", zap.String("event", item.Event), zap.String("err", err.Short()))
		}
	}
}

// handleTicks pushes a book for every full mode packet of a subscribed instrument.
func (e *Zerodha) handleTicks(client *banexg.WsClient, raw []byte) *errs.Error {
	ticks, err := parseFrame(raw)
	for _, t := range ticks {
		if t.Mode != "full" || !t.Tradable {
			continue
		}
		v, ok := e.tokenMarkets.Load(t.Token)
		if !ok {
			continue
		}
		m := v.(*banexg.Market)
		lot := lotOf(m)
		side := func(levels [5]level) [][2]float64 {
			var res [][2]float64
			for _, l := range levels {
				if l.Price > 0 {
					res = append(res, [2]float64{l.Price, float64(l.Qty) / lot})
				}
			}
			return res
		}
		ts := t.Time
		if ts == 0 {
			ts = e.MilliSeconds()
		}
		banexg.WriteOutChan(e.Exchange, client.Prefix("book"), newBook(m.Symbol, ts, bookDepth, side(t.Asks), side(t.Bids)), true)
	}
	if err != nil {
		return errs.New(errs.CodeWsInvalidMsg, err)
	}
	return nil
}

// decodeOrder decodes the order of a postback. The checksum of the postback (a hash that includes the api secret) is
// dropped from the raw info so it never reaches callers.
func decodeOrder(raw string) (*orderRow, *banexg.Info, *errs.Error) {
	row, info, err := utils.DecodeItem[orderRow]([]byte(raw))
	if err != nil {
		return nil, nil, err
	}
	m := info.Map()
	delete(m, "checksum")
	return row, banexg.InfoOf(m), nil
}

func (e *Zerodha) handleOrder(client *banexg.WsClient, raw []byte) *errs.Error {
	row, info, err := decodeOrder(string(raw))
	if err != nil {
		return err
	}
	if mt := e.fills.MyTrade(e.Exchange, e.parseOrder(row, info), false); mt != nil {
		banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), mt, true)
	}
	return nil
}
