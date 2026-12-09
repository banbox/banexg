package ig

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// chanKey is the output channel key; it equals WsClient.Prefix(kind) so closing a client closes its channels.
func chanKey(acc, kind string) string { return acc + "@" + streamURL + "#" + kind }

func newChan[T any](n int) chan T { return make(chan T, n) }

// streamAcc resolves the credential account name of params.
func (e *IG) streamAcc(params map[string]interface{}) (string, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return "", err
	}
	return acc.Name, nil
}

// restartStream (re)connects the stream of an account so it subscribes to the current items, or closes it when
// nothing is watched any more. A Lightstreamer session here is re-created on every change of the item set.
func (e *IG) restartStream(acc string) *errs.Error {
	e.streamLock.Lock()
	idle := len(e.epics[acc]) == 0 && !e.tradeWatch[acc]
	e.streamLock.Unlock()
	client, ok := e.FindWSClient(acc + "@" + streamURL)
	switch {
	case idle:
		if ok {
			client.Close()
		}
	case !ok:
		_, err := e.GetClient(streamURL, banexg.MarketSpot, acc)
		return err
	default:
		conns, lock := client.LockConns()
		defer lock.Unlock()
		for _, conn := range conns {
			_ = conn.ReConnect()
		}
	}
	return nil
}

func marketSymbols(markets []*banexg.Market) []string {
	res := make([]string, len(markets))
	for i, m := range markets {
		res[i] = m.Symbol
	}
	return res
}

// WatchOrderBooks streams the dealing bid and offer of MARKET:<epic> items as one level books of unknown size
// (IG publishes no depth, see OrderBook.SetQuote), limit is ignored. Prices are divided by the market scaling factor.
func (e *IG) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	args := utils.SafeParams(params)
	acc, err := e.streamAcc(args)
	if err != nil {
		return nil, err
	}
	_, running := e.FindWSClient(acc + "@" + streamURL)
	changed := !running
	e.streamLock.Lock()
	if e.epics[acc] == nil {
		e.epics[acc] = make(map[string]int)
	}
	for _, m := range markets {
		if _, ok := e.epics[acc][m.ID]; !ok {
			changed = true
		}
		e.epics[acc][m.ID] = max(limit, 0)
	}
	e.streamLock.Unlock()
	key := chanKey(acc, "book")
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[*banexg.OrderBook], args)
	e.AddWsChanRefs(key, marketSymbols(markets)...)
	if changed && !e.IsReplay() {
		if err = e.restartStream(acc); err != nil {
			return nil, err
		}
	}
	e.DumpWS("WatchOrderBooks", symbols)
	return out, nil
}

func (e *IG) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	markets, err := e.symbolMarkets(symbols)
	if err != nil {
		return err
	}
	acc, err := e.streamAcc(params)
	if err != nil {
		return err
	}
	e.streamLock.Lock()
	for _, m := range markets {
		delete(e.epics[acc], m.ID)
	}
	e.streamLock.Unlock()
	e.DelWsChanRefs(chanKey(acc, "book"), marketSymbols(markets)...)
	return e.restartStream(acc)
}

// WatchMyTrades streams position fills from the TRADE:<accountId> item (OPU open position updates): a position
// opened is a fill on the deal side, a position closed a fill on the opposite side. Partial closes and amended
// positions (OPU status UPDATED) are not reported.
func (e *IG) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	acc, err := e.streamAcc(args)
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	e.streamLock.Lock()
	changed := !e.tradeWatch[acc]
	e.tradeWatch[acc] = true
	e.streamLock.Unlock()
	key := chanKey(acc, "mytrades")
	out := banexg.GetWsOutChan(e.Exchange, key, newChan[*banexg.MyTrade], args)
	e.AddWsChanRefs(key, acc)
	if _, running := e.FindWSClient(acc + "@" + streamURL); (changed || !running) && !e.IsReplay() {
		if err = e.restartStream(acc); err != nil {
			return nil, err
		}
	}
	e.DumpWS("WatchMyTrades", []string{acc})
	return out, nil
}

// handleWsMsg handles a decoded stream frame.
func (e *IG) handleWsMsg(client *banexg.WsClient, msg *banexg.WsMsg) {
	if msg != nil {
		e.handleFrame(client.AccName, []byte(msg.Text))
	}
}

// handleFrame routes one update frame (also used when replaying a recorded session).
func (e *IG) handleFrame(acc string, raw []byte) {
	var f frame
	if err := json.Unmarshal(raw, &f); err != nil {
		log.Warn("ig invalid stream frame", zap.Error(err))
		return
	}
	switch f.Kind {
	case kindMarket:
		e.handleMarket(acc, &f)
	case kindTrade:
		if opu := f.Changed["OPU"]; opu != "" {
			e.handleOPU(acc, opu)
		}
	}
}

func (e *IG) handleMarket(acc string, f *frame) {
	epic := strings.TrimPrefix(f.Item, "MARKET:")
	m := e.MarketByID(epic, banexg.MarketSpot)
	bid, _ := strconv.ParseFloat(f.Fields["BID"], 64)
	ask, _ := strconv.ParseFloat(f.Fields["OFFER"], 64)
	if m == nil || bid <= 0 || ask <= 0 {
		return // unknown epic, or a closed market without prices
	}
	div := marketScale(m)
	dec := m.Precision.Price
	book := e.QuoteBook(m.Symbol, unscale(bid, div, dec), 0, unscale(ask, div, dec), 0, e.MilliSeconds())
	banexg.WriteOutChan(e.Exchange, chanKey(acc, "book"), book, true)
}

// opu is the JSON of an open position update (the OPU field of the TRADE item).
type opu struct {
	DealID        string    `json:"dealId"`
	DealReference string    `json:"dealReference"`
	Direction     string    `json:"direction"`
	Epic          string    `json:"epic"`
	Status        string    `json:"status"`
	DealStatus    string    `json:"dealStatus"`
	Level         utils.Num `json:"level"`
	Size          utils.Num `json:"size"`
	Timestamp     string    `json:"timestamp"`
}

func (e *IG) handleOPU(acc, raw string) {
	var u opu
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		log.Warn("ig invalid OPU", zap.Error(err))
		return
	}
	if t := e.opuTrade(&u, raw); t != nil {
		banexg.WriteOutChan(e.Exchange, chanKey(acc, "mytrades"), t, false)
	}
}

// opuTrade converts an accepted OPEN / DELETED position update into a fill.
func (e *IG) opuTrade(u *opu, raw string) *banexg.MyTrade {
	if u.DealStatus != dealAccepted || u.Status != "OPEN" && u.Status != "DELETED" {
		return nil
	}
	side := strings.ToLower(u.Direction)
	closing := u.Status == "DELETED"
	if closing {
		side = banexg.OdSideSell
		if strings.EqualFold(u.Direction, "SELL") {
			side = banexg.OdSideBuy
		}
	}
	ts := parseTime(u.Timestamp)
	if ts == 0 {
		ts = e.MilliSeconds()
	}
	inf := banexg.NewInfo([]byte(raw))
	amount, price := float64(u.Size), float64(u.Level)
	return &banexg.MyTrade{
		Trade: banexg.Trade{ID: u.DealID + ":" + u.Status, Symbol: e.SymbolByID(u.Epic, ""), Side: side, Type: banexg.OdTypeMarket,
			Amount: amount, Price: price, Cost: amount * price, Order: u.DealID, Timestamp: ts, Info: inf},
		Filled: amount, ClientID: u.DealReference, Average: price, State: banexg.OdStatusFilled, ReduceOnly: closing, Info: inf,
	}
}

// replayHandles re-creates watches and feeds recorded frames when replaying a dump.
func (e *IG) replayHandles() map[string]func(item *banexg.WsLog) *errs.Error {
	decode := func(item *banexg.WsLog) ([]string, *errs.Error) {
		var arr []string
		if err := json.Unmarshal([]byte(item.Content), &arr); err != nil {
			return nil, errs.New(errs.CodeUnmarshalFail, err)
		}
		return arr, nil
	}
	return map[string]func(item *banexg.WsLog) *errs.Error{
		"WatchOrderBooks": func(item *banexg.WsLog) *errs.Error {
			symbols, err := decode(item)
			if err != nil || len(symbols) == 0 {
				return err
			}
			_, err = e.WatchOrderBooks(symbols, 0, nil)
			return err
		},
		"WatchMyTrades": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item)
			if err != nil || len(arr) == 0 {
				return err
			}
			_, err = e.WatchMyTrades(map[string]interface{}{banexg.ParamAccount: arr[0]})
			return err
		},
		"wsMsg": func(item *banexg.WsLog) *errs.Error {
			arr, err := decode(item) // [url, marketType, account, frame] as dumped by WsClient
			if err != nil || len(arr) < 4 {
				return err
			}
			e.handleFrame(arr[2], []byte(arr[3]))
			return nil
		},
	}
}
