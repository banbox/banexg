package extended

import (
	"encoding/json"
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

// Each stream is one websocket url: <ws host>/stream.extended.exchange/v1/<channel>[/<market>], the subscription
// is the connection itself (see ws_conn.go). A market stream feeds one shared out channel per kind, so a
// Watch* call over several symbols opens one connection per symbol.

const (
	minBookDepth  = 200 // levels kept per side: deltas cannot refill a book that was cut to a few levels
	bookDepthOnly = 1   // limit 1 uses the best bid/ask stream, which always carries snapshots
)

// feed is the state of one stream connection.
type feed struct {
	kind   string // ChanBook, ChanTrades, ChanMarkPrice or ChanAccount
	symbol string
	acc    string // account name (private stream)

	mu        sync.Mutex
	limit     int
	ob        *banexg.OrderBook
	seq       int64 // last book sequence number
	lastTrade int64 // highest trade id pushed
	seeded    bool  // the first trades message of a connection is a backfill
}

// streamURL builds the url of a stream; the market name is path escaped.
func (e *Extended) streamURL(channel, market string) string {
	u := e.GetHost(HostWs) + wsPrefix + channel
	if market != "" {
		u += "/" + url.PathEscape(market)
	}
	return u
}

func (e *Extended) bookURL(market string, limit int) string {
	u := e.streamURL(ChanBook, market)
	if limit == bookDepthOnly {
		u += "?depth=1"
	}
	return u
}

func feedKey(acc, wsURL string) string { return acc + "@" + wsURL }

// outKey is the key of the shared out channel of a kind.
func outKey(acc, name string) string { return acc + "@extended#" + name }

// open starts the stream (the out channel and the feed must exist before the first message arrives).
func (e *Extended) open(wsURL string, f *feed) *errs.Error {
	key := feedKey(f.acc, wsURL)
	if _, loaded := e.feeds.LoadOrStore(key, f); loaded {
		return nil // already streaming
	}
	if _, err := e.GetClient(wsURL, banexg.MarketLinear, f.acc); err != nil {
		e.feeds.Delete(key)
		return err
	}
	return nil
}

func watchMarkets[T any](e *Extended, channel, outName string, symbols []string, limit int, params map[string]interface{}) (chan T, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	ids, err := e.marketIDs(symbols)
	if err != nil {
		return nil, err
	}
	key := outKey("", outName)
	out := banexg.GetWsOutChan(e.Exchange, key, func(n int) chan T { return make(chan T, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(key, symbols...)
	for i, id := range ids {
		wsURL := e.streamURL(channel, id)
		if channel == ChanBook {
			wsURL = e.bookURL(id, limit)
		}
		if err = e.open(wsURL, &feed{kind: channel, symbol: symbols[i], limit: limit}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (e *Extended) unwatchMarkets(channel, outName string, symbols []string) *errs.Error {
	ids, err := e.marketIDs(symbols)
	if err != nil {
		return err
	}
	urls := func(id string) []string {
		if channel == ChanBook {
			return []string{e.bookURL(id, 0), e.bookURL(id, bookDepthOnly)}
		}
		return []string{e.streamURL(channel, id)}
	}
	for _, id := range ids {
		for _, wsURL := range urls(id) {
			if client, ok := e.FindWSClient(feedKey("", wsURL)); ok {
				e.feeds.Delete(feedKey("", wsURL))
				client.Close()
			}
		}
	}
	e.DelWsChanRefs(outKey("", outName), symbols...)
	return nil
}

// WatchOrderBooks streams the full book of each symbol: a snapshot, then deltas applied under the book lock
// (the pushed object is updated in place). limit 1 uses the best bid/ask stream; otherwise the book keeps at
// least 200 levels per side whatever the limit.
func (e *Extended) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	return watchMarkets[*banexg.OrderBook](e, ChanBook, "book", symbols, limit, params)
}

func (e *Extended) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	return e.unwatchMarkets(ChanBook, "book", symbols)
}

// WatchTrades streams the public trades. The backfill that opens each connection is not pushed (after a
// reconnect the trades missed meanwhile are).
func (e *Extended) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	return watchMarkets[*banexg.Trade](e, ChanTrades, "trades", symbols, 0, params)
}

func (e *Extended) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	return e.unwatchMarkets(ChanTrades, "trades", symbols)
}

// WatchMarkPrices streams the mark prices as {symbol: price}.
func (e *Extended) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	return watchMarkets[map[string]float64](e, ChanMarkPrice, "markprice", symbols, 0, params)
}

func (e *Extended) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	return e.unwatchMarkets(ChanMarkPrice, "markprice", symbols)
}

// watchAccount opens the account stream and returns the out channel of one message kind.
func watchAccount[T any](e *Extended, params map[string]interface{}, outName string) (chan T, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	key := outKey(acc.Name, outName)
	out := banexg.GetWsOutChan(e.Exchange, key, func(n int) chan T { return make(chan T, n) }, args)
	e.AddWsChanRefs(key, "account")
	if err = e.open(e.streamURL(ChanAccount, ""), &feed{kind: ChanAccount, acc: acc.Name}); err != nil {
		return nil, err
	}
	return out, nil
}

// WatchMyTrades streams the fills of the account.
func (e *Extended) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	return watchAccount[*banexg.MyTrade](e, params, "mytrades")
}

// WatchBalance streams the collateral balance of the account.
func (e *Extended) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	return watchAccount[*banexg.Balances](e, params, "balance")
}

// WatchPositions streams position changes: each push carries the changed positions (size 0 means closed).
func (e *Extended) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	return watchAccount[[]*banexg.Position](e, params, "positions")
}

type wsMsg struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
	Ts   int64           `json:"ts"`
	Seq  int64           `json:"seq"`
}

func makeHandleWsMsg(e *Extended) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil || !strings.HasPrefix(item.Text, "{") {
			return
		}
		v, ok := e.feeds.Load(client.Key)
		if !ok {
			return
		}
		f := v.(*feed)
		var msg wsMsg
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("extended ws msg unmarshal fail", zap.Error(err))
			return
		}
		var err *errs.Error
		switch f.kind {
		case ChanBook:
			err = e.handleWsBook(client, f, &msg)
		case ChanTrades:
			err = e.handleWsTrades(f, &msg)
		case ChanMarkPrice:
			err = e.handleWsMark(f, &msg)
		case ChanAccount:
			err = e.handleWsAccount(f, &msg)
		}
		if err != nil {
			log.Error("handle extended ws msg fail", zap.String("kind", f.kind), zap.String("err", err.Short()))
		}
	}
}

// wsLevel is one book row: p price, q size (a size change in deltas), c the absolute size of a delta row.
type wsLevel struct {
	Price, Qty, Abs utils.Num
	HasAbs          bool
}

func (l *wsLevel) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	_, l.HasAbs = raw["c"]
	return decodeExact(b, map[string]interface{}{"p": &l.Price, "q": &l.Qty, "c": &l.Abs})
}

type wsBook struct {
	Market string    // m
	Bids   []wsLevel // b
	Asks   []wsLevel // a
}

func (w *wsBook) UnmarshalJSON(b []byte) error {
	return decodeExact(b, map[string]interface{}{"m": &w.Market, "b": &w.Bids, "a": &w.Asks})
}

// absSizes returns [price, size] rows with absolute sizes.
func absSizes(levels []wsLevel, delta bool) [][2]float64 {
	rows := make([][2]float64, len(levels))
	for i, l := range levels {
		size := float64(l.Qty)
		if delta && l.HasAbs {
			size = float64(l.Abs)
		}
		rows[i] = [2]float64{float64(l.Price), size}
	}
	return rows
}

func (e *Extended) handleWsBook(client *banexg.WsClient, f *feed, msg *wsMsg) *errs.Error {
	var data wsBook
	if err := utils.UnmarshalTo(msg.Data, &data); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	depth := max(f.limit, minBookDepth)
	if f.limit == bookDepthOnly {
		depth = bookDepthOnly
	}
	if msg.Type == "SNAPSHOT" || f.ob == nil {
		if msg.Type != "SNAPSHOT" {
			reconnect(client) // no snapshot yet: restart the stream
			return nil
		}
		snap := &banexg.OrderBook{Symbol: f.symbol, TimeStamp: msg.Ts, Limit: f.limit, Nonce: msg.Seq,
			Bids: banexg.NewOdBookSide(true, depth, absSizes(data.Bids, false)), Asks: banexg.NewOdBookSide(false, depth, absSizes(data.Asks, false))}
		if f.ob == nil {
			f.ob = snap
		} else {
			f.ob.Update(snap) // a new snapshot replaces the levels in place
		}
		f.seq = msg.Seq
	} else {
		if msg.Seq != f.seq+1 { // a gap: the book cannot be trusted, restart the stream for a fresh snapshot
			log.Warn("extended book sequence gap, reconnecting", zap.String("symbol", f.symbol), zap.Int64("last", f.seq), zap.Int64("got", msg.Seq))
			f.ob, f.seq = nil, 0
			reconnect(client)
			return nil
		}
		f.ob.Apply(absSizes(data.Asks, true), absSizes(data.Bids, true), msg.Ts, msg.Seq)
		f.seq = msg.Seq
	}
	banexg.WriteOutChan(e.Exchange, outKey("", "book"), f.ob, true)
	return nil
}

// reconnect drops the connections of the client; they dial again and the server starts with a snapshot.
func reconnect(client *banexg.WsClient) {
	conns, lock := client.LockConns()
	list := make([]*banexg.AsyncConn, 0, len(conns))
	for _, c := range conns {
		list = append(list, c)
	}
	lock.Unlock()
	for _, c := range list {
		_ = c.ReConnect()
	}
}

func (e *Extended) handleWsTrades(f *feed, msg *wsMsg) *errs.Error {
	rows, infos, err := utils.DecodeList[Trade](msg.Data)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	seed := !f.seeded // the first message after a (re)connect carries recent history
	f.seeded = true
	last := f.lastTrade
	for i, t := range rows {
		idNum, _ := strconv.ParseInt(string(t.ID), 10, 64)
		f.lastTrade = max(f.lastTrade, idNum)
		if idNum <= last || last == 0 && seed {
			continue
		}
		price, qty := float64(t.Price), float64(t.Qty)
		banexg.WriteOutChan(e.Exchange, outKey("", "trades"), &banexg.Trade{ID: string(t.ID), Symbol: f.symbol, Side: sideOf(t.Side),
			Type: banexg.OdTypeLimit, Amount: qty, Price: price, Cost: price * qty, Timestamp: t.Time, Info: infos[i]}, true)
	}
	return nil
}

func (e *Extended) handleWsMark(f *feed, msg *wsMsg) *errs.Error {
	var d struct {
		P utils.Num `json:"p"`
	}
	if err := decodeExact(msg.Data, map[string]interface{}{"p": &d.P}); err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	banexg.WriteOutChan(e.Exchange, outKey("", "markprice"), map[string]float64{f.symbol: float64(d.P)}, true)
	return nil
}

func (e *Extended) handleWsAccount(f *feed, msg *wsMsg) *errs.Error {
	switch msg.Type {
	case "TRADE":
		var d struct {
			Trades json.RawMessage `json:"trades"`
		}
		if err := utils.UnmarshalTo(msg.Data, &d); err != nil {
			return err
		}
		rows, infos, err := utils.DecodeList[MyTrade](d.Trades)
		if err != nil {
			return err
		}
		for i, r := range rows {
			banexg.WriteOutChan(e.Exchange, outKey(f.acc, "mytrades"), e.parseMyTrade(r, infos[i]), true)
		}
	case "BALANCE":
		var d struct {
			Balance json.RawMessage `json:"balance"`
		}
		if err := utils.UnmarshalTo(msg.Data, &d); err != nil {
			return err
		}
		b, info, err := utils.DecodeItem[Balance](d.Balance)
		if err != nil {
			return err
		}
		banexg.WriteOutChan(e.Exchange, outKey(f.acc, "balance"), parseBalance(b, info), true)
	case "POSITION":
		var d struct {
			Positions json.RawMessage `json:"positions"`
		}
		if err := utils.UnmarshalTo(msg.Data, &d); err != nil {
			return err
		}
		rows, infos, err := utils.DecodeList[Position](d.Positions)
		if err != nil {
			return err
		}
		res := make([]*banexg.Position, 0, len(rows))
		for i, r := range rows {
			pos := e.parsePosition(r, infos[i])
			if pos == nil {
				pos = &banexg.Position{ID: string(r.ID), Symbol: e.SymbolByID(r.Market, ""), TimeStamp: r.UpdatedAt, ContractSize: 1,
					MarginMode: banexg.MarginCross, Info: infos[i]}
			}
			res = append(res, pos)
		}
		banexg.WriteOutChan(e.Exchange, outKey(f.acc, "positions"), res, true)
	}
	return nil
}
