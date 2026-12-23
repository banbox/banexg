package edgex

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// Subscription keys are banexg.WsKey(channel, payload...):
//
//	depth   [contractId, level]              -> depth.<contractId>.<level>
//	trades  [contractId]                     -> trades.<contractId>
//	kline   [contractId, klineType]          -> kline.LAST_PRICE.<contractId>.<klineType>
//	private []                               -> no subscribe message (the signed handshake selects the account)

const keyPrivate = "private"

type wsFrame struct {
	Type    string `json:"type"`
	Channel string `json:"channel"`
	Content struct {
		DataType string          `json:"dataType"`
		Data     json.RawMessage `json:"data"`
		Event    string          `json:"event"`
	} `json:"content"`
	Code    string `json:"code"`
	Message string `json:"msg"`
}

// bookState is the local copy of a depth channel: deltas are valid only when startVersion continues the last
// endVersion.
type bookState struct {
	mu   sync.Mutex
	book *banexg.OrderBook
	ver  int64
}

func (e *Edgex) wsClient(private bool, accName string) (*banexg.WsClient, *errs.Error) {
	path := "/api/v1/public/ws"
	if private {
		path = privPath
	} else {
		accName = ""
	}
	return e.GetClient(e.GetHost(HostWs)+path, banexg.MarketLinear, accName)
}

// serverChannel maps a subscription key to the channel name of the API.
func serverChannel(key string) string {
	ch, p := banexg.ParseWsKey(key)
	switch ch {
	case chanDepth:
		return "depth." + p[0] + "." + p[1]
	case chanKline:
		return "kline." + pricesLast + "." + p[0] + "." + p[1]
	}
	return ch + "." + p[0]
}

func wsReq(typ, channel string) map[string]interface{} {
	return map[string]interface{}{"type": typ, "channel": channel}
}

// subMsgs builds the (un)subscribe messages; the private feed needs none (the handshake authenticates it).
func (e *Edgex) subMsgs(_ *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
	var reqs []interface{}
	for _, key := range keys {
		ch, p := banexg.ParseWsKey(key)
		if ch == keyPrivate {
			continue
		}
		if method == banexg.WsUnsubscribe && ch == chanDepth {
			e.books.Delete(p[0])
		}
		reqs = append(reqs, wsReq(method, serverChannel(key)))
	}
	return reqs, nil
}

func makeHandleWsReCon(e *Edgex) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		keys := client.GetSubKeys(connID)
		if len(keys) == 0 {
			return nil
		}
		for _, k := range keys { // the snapshot that follows a resubscribe replaces the local book
			if ch, p := banexg.ParseWsKey(k); ch == chanDepth {
				e.books.Delete(p[0])
			}
		}
		return client.Subscribe(connID, keys, true)
	}
}

func watch[T any](e *Edgex, private bool, accName, outName string, keys, refs []string, params map[string]interface{}) (chan T, *errs.Error) {
	client, err := e.wsClient(private, accName)
	if err != nil {
		return nil, err
	}
	return banexg.Watch[T](e.Exchange, client, outName, "", keys, refs, params)
}

func (e *Edgex) unwatch(keys, refs []string, outName string) *errs.Error {
	client, err := e.wsClient(false, "")
	if err != nil {
		return err
	}
	var held []string
	for _, key := range keys {
		ch, payload := banexg.ParseWsKey(key)
		held = append(held, banexg.FlatKeys(banexg.MatchSubKeys(client, ch, func(p []string) bool { return p[0] == payload[0] }))...)
	}
	return e.Unwatch(client, outName, held, refs)
}

func (e *Edgex) wsMarkets(symbols []string) ([]*banexg.Market, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	return e.symbolsOrAll(symbols)
}

func keysOf(channel string, markets []*banexg.Market, extra ...string) []string {
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = banexg.WsKey(channel, append([]string{m.ID}, extra...)...)
	}
	return keys
}

// WatchOrderBooks streams the local book: a snapshot, then deltas chained by version (a gap resubscribes).
// The depth channel has 15 or 200 levels: limit <= 15 uses the small one.
func (e *Edgex) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.wsMarkets(symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient(false, "")
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, m := range markets {
		limits[m.ID] = limit
	}
	lock.Unlock()
	return watch[*banexg.OrderBook](e, false, "", "book", keysOf(chanDepth, markets, strconv.Itoa(bookLevel(limit))), symbols, params)
}

func (e *Edgex) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.wsMarkets(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(keysOf(chanDepth, markets, "0"), symbols, "book")
}

func (e *Edgex) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	markets, err := e.wsMarkets(symbols)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, false, "", "trades", keysOf(chanTrade, markets), symbols, params)
}

func (e *Edgex) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.wsMarkets(symbols)
	if err != nil {
		return err
	}
	return e.unwatch(keysOf(chanTrade, markets), symbols, "trades")
}

func (e *Edgex) klineKeys(jobs [][2]string) ([]string, []string, *errs.Error) {
	if len(jobs) == 0 {
		return nil, nil, errs.NewMsg(errs.CodeParamRequired, "jobs required")
	}
	var keys, refs []string
	for _, job := range jobs {
		kt, err := e.TimeFrame(job[1])
		if err != nil {
			return nil, nil, err
		}
		ms, err := e.wsMarkets([]string{job[0]})
		if err != nil {
			return nil, nil, err
		}
		keys = append(keys, banexg.WsKey(chanKline, ms[0].ID, kt))
		refs = append(refs, job[0]+"@"+job[1])
	}
	return keys, refs, nil
}

func (e *Edgex) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	keys, refs, err := e.klineKeys(jobs)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.PairTFKline](e, false, "", "kline", keys, refs, params)
}

func (e *Edgex) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	keys, refs, err := e.klineKeys(jobs)
	if err != nil {
		return err
	}
	client, err := e.wsClient(false, "")
	if err != nil {
		return err
	}
	byConn := map[int][]string{}
	for _, key := range keys {
		for connID, ks := range banexg.MatchSubKeys(client, chanKline, func(p []string) bool { return strings.Join(p, ",") == strings.Join(keyPayload(key), ",") }) {
			byConn[connID] = append(byConn[connID], ks...)
		}
	}
	err = banexg.WriteUnsubs(client, byConn, func(ks []string) ([]map[string]interface{}, *errs.Error) {
		reqs := make([]map[string]interface{}, len(ks))
		for i, k := range ks {
			reqs[i] = wsReq("unsubscribe", serverChannel(k))
		}
		return reqs, nil
	})
	if err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix("kline"), refs...)
	return nil
}

func keyPayload(key string) []string {
	_, p := banexg.ParseWsKey(key)
	return p
}

// watchPrivate opens the signed account stream (no subscribe message is needed).
func watchPrivate[T any](e *Edgex, params map[string]interface{}, outName string) (chan T, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	return watch[T](e, true, acc.Name, outName, []string{banexg.WsKey(keyPrivate, "account")}, []string{"account"}, args)
}

// WatchMyTrades streams the fills of the account.
func (e *Edgex) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	return watchPrivate[*banexg.MyTrade](e, params, "mytrades")
}

// WatchPositions streams position changes: each push carries the changed markets (size 0 means closed).
func (e *Edgex) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	return watchPrivate[[]*banexg.Position](e, params, "positions")
}

func makeHandleWsMsg(e *Edgex) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil || !strings.HasPrefix(item.Text, "{") {
			return
		}
		var f wsFrame
		if err := json.Unmarshal([]byte(item.Text), &f); err != nil {
			log.Error("edgex ws msg unmarshal fail", zap.Error(err))
			return
		}
		var err *errs.Error
		switch f.Type {
		case "quote-event":
			err = e.handleQuote(client, &f)
		case "trade-event":
			err = e.handleTradeEvent(client, f.Content.Data, strings.EqualFold(f.Content.Event, evSnapshot))
		case "error":
			log.Error("edgex ws error", zap.String("channel", f.Channel), zap.String("msg", item.Text))
		}
		if err != nil {
			log.Error("handle edgex ws msg fail", zap.String("type", f.Type), zap.String("channel", f.Channel), zap.String("err", err.Short()))
		}
	}
}

func (e *Edgex) handleQuote(client *banexg.WsClient, f *wsFrame) *errs.Error {
	snapshot := strings.EqualFold(f.Content.DataType, evSnapshot)
	parts := strings.Split(f.Channel, ".")
	switch parts[0] {
	case chanDepth:
		return e.handleWsBook(client, f.Content.Data)
	case chanTrade:
		if snapshot {
			return nil // the snapshot is recent history, not live trades
		}
		return e.handleWsTrade(client, f.Content.Data)
	case chanKline:
		return e.handleWsKline(client, f.Content.Data, parts)
	}
	return nil
}

// applyDepth merges one depth message into its local book and returns the book to publish, or nil when the
// message was out of sequence (the caller resubscribes).
func applyDepth(st *bookState, symbol string, d *Depth, limit int) (out *banexg.OrderBook, resync bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	start, end := msOf(d.StartVersion), msOf(d.EndVersion)
	if strings.EqualFold(d.DepthType, "SNAPSHOT") {
		st.book = parseBook(symbol, d, 0)
		st.ver = end
	} else {
		if st.book == nil || start != st.ver {
			st.book, st.ver = nil, 0
			return nil, true
		}
		st.book.Bids.Update(bookRows(d.Bids, 0))
		st.book.Asks.Update(bookRows(d.Asks, 0))
		st.ver = end
	}
	st.book.Nonce = end
	return cutBook(st.book, limit), false
}

// cutBook copies the best limit levels of a book (limit <= 0: all).
func cutBook(b *banexg.OrderBook, limit int) *banexg.OrderBook {
	side := func(s *banexg.OdBookSide) *banexg.OdBookSide {
		s.Lock.Lock()
		defer s.Lock.Unlock()
		n := len(s.Price)
		if limit > 0 && n > limit {
			n = limit
		}
		rows := make([][2]float64, n)
		for i := 0; i < n; i++ {
			rows[i] = [2]float64{s.Price[i], s.Size[i]}
		}
		return banexg.NewOdBookSide(s.IsBuy, max(n, 1), rows)
	}
	return &banexg.OrderBook{Symbol: b.Symbol, TimeStamp: b.TimeStamp, Nonce: b.Nonce, Limit: limit,
		Bids: side(b.Bids), Asks: side(b.Asks)}
}

func (e *Edgex) handleWsBook(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	rows, _, err := utils.DecodeList[Depth](raw)
	if err != nil {
		return err
	}
	for _, d := range rows {
		v, _ := e.books.LoadOrStore(d.ContractID, &bookState{})
		limits, lock := client.LockOdBookLimits()
		limit := limits[d.ContractID]
		lock.Unlock()
		out, resync := applyDepth(v.(*bookState), e.SymbolByID(d.ContractID, ""), d, limit)
		if resync {
			e.resubscribeDepth(client, d)
			continue
		}
		out.TimeStamp, out.LocalStamp = e.MilliSeconds(), true // depth pushes carry no time: receive time
		banexg.WriteOutChan(e.Exchange, client.Prefix("book"), out, true)
	}
	return nil
}

// resubscribeDepth requests a fresh snapshot of a channel whose deltas lost continuity.
func (e *Edgex) resubscribeDepth(client *banexg.WsClient, d *Depth) {
	log.Warn("edgex depth gap, resubscribe", zap.String("contract", d.ContractID))
	level := strconv.Itoa(d.Level)
	if d.Level == 0 {
		level = strconv.Itoa(maxOdBook)
	}
	channel := "depth." + d.ContractID + "." + level
	conns, lock := client.LockConns()
	conns = maps.Clone(conns)
	lock.Unlock()
	for connID := range banexg.MatchSubKeys(client, chanDepth, func(p []string) bool { return p[0] == d.ContractID }) {
		for _, typ := range []string{"unsubscribe", "subscribe"} {
			if err := client.Write(conns[connID], wsReq(typ, channel), nil); err != nil {
				log.Warn("edgex depth resubscribe fail", zap.String("err", err.Short()))
				return
			}
		}
	}
}

func (e *Edgex) handleWsTrade(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	rows, infos, err := utils.DecodeList[WsTrade](raw)
	if err != nil {
		return err
	}
	for i, t := range rows {
		price, size := float64(t.Price), float64(t.Size)
		side := banexg.OdSideBuy // the taker side: a buyer maker means the taker sold
		if t.IsBuyerMaker {
			side = banexg.OdSideSell
		}
		banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{ID: t.TicketID, Symbol: e.SymbolByID(t.ContractID, ""),
			Side: side, Type: banexg.OdTypeLimit, Amount: size, Price: price, Cost: price * size, Timestamp: msOf(t.Time),
			Maker: false, Info: infos[i]}, true)
	}
	return nil
}

func (e *Edgex) handleWsKline(client *banexg.WsClient, raw json.RawMessage, parts []string) *errs.Error {
	rows, _, err := utils.DecodeList[Kline](raw)
	if err != nil {
		return err
	}
	if len(parts) < 4 {
		return nil
	}
	tf := ""
	for k, v := range timeFrameMap {
		if v == parts[3] {
			tf = k
		}
	}
	slices.SortFunc(rows, func(a, b *Kline) int { return int(msOf(a.KlineTime) - msOf(b.KlineTime)) })
	for _, k := range rows {
		banexg.WriteOutChan(e.Exchange, client.Prefix("kline"), &banexg.PairTFKline{Kline: *parseKline(k),
			Symbol: e.SymbolByID(parts[2], ""), TimeFrame: tf}, true)
	}
	return nil
}

type tradeEventData struct {
	Order    []json.RawMessage `json:"order"`
	Fills    []json.RawMessage `json:"orderFillTransaction"`
	Position []json.RawMessage `json:"position"`
}

// handleTradeEvent publishes the fills and positions of a private push. The initial snapshot only seeds state.
func (e *Edgex) handleTradeEvent(client *banexg.WsClient, raw json.RawMessage, snapshot bool) *errs.Error {
	if snapshot || len(raw) == 0 {
		return nil
	}
	var d tradeEventData
	if err := utils.UnmarshalTo(raw, &d); err != nil {
		return err
	}
	orders := map[string]*Order{}
	for _, r := range d.Order {
		o, _, err := utils.DecodeItem[Order](r)
		if err != nil {
			return err
		}
		orders[o.ID] = o
	}
	for _, r := range d.Fills {
		f, info, err := utils.DecodeItem[Fill](r)
		if err != nil {
			return err
		}
		if o := orders[f.OrderID]; o != nil { // the push lists fills without contract and side
			if f.ContractID == "" {
				f.ContractID = o.ContractID
			}
			if f.OrderSide == "" {
				f.OrderSide = o.Side
			}
		}
		banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), e.parseFill(f, info), true)
	}
	if len(d.Position) > 0 {
		pos := make([]*banexg.Position, 0, len(d.Position))
		for _, r := range d.Position {
			p, info, err := utils.DecodeItem[Position](r)
			if err != nil {
				return err
			}
			pos = append(pos, e.wsPosition(p, info))
		}
		banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), pos, true)
	}
	return nil
}

// wsPosition converts a pushed position; size 0 yields a flat position. Only the size and entry value are
// pushed: the mark price, margin and pnl fields stay 0 (use FetchPositions for them).
func (e *Edgex) wsPosition(p *Position, info *banexg.Info) *banexg.Position {
	pos, _ := e.parsePositions(&AccountAsset{PositionList: []*Position{p}}, &accountRaw{PositionList: []json.RawMessage{mustJSON(info)}})
	if len(pos) > 0 {
		return pos[0]
	}
	return &banexg.Position{ID: p.ContractID, Symbol: e.SymbolByID(p.ContractID, ""), TimeStamp: msOf(p.UpdatedTime),
		ContractSize: 1, MarginMode: banexg.MarginCross, Info: info}
}

func mustJSON(v interface{}) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
