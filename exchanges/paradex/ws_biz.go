package paradex

import (
	"encoding/json"
	"strings"
	"sync/atomic"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// Subscription keys are banexg.WsKey(channel, name): public channels carry the market id, the private ones
// the account name placeholder "ALL" (fills, orders) or nothing (positions). The server channel is
//
//	order_book.<market>.snapshot@15@100ms   trades.<market>   fills.ALL   positions
//
// Public market data is only served as SBE, so the connection url asks for the schema (see sbe.go).

var wsReqID atomic.Int64

type wsMsg struct {
	Params struct {
		Channel string          `json:"channel"`
		Data    json.RawMessage `json:"data"`
	} `json:"params"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (e *Paradex) wsClient(accName string) (*banexg.WsClient, *errs.Error) {
	url := e.GetHost(HostWs) + "?sbeSchemaId=1&sbeSchemaVersion=3"
	return e.GetClient(url, banexg.MarketLinear, accName)
}

// serverChannel maps a subscription key to the channel name of the API.
func serverChannel(key string) string {
	ch, payload := banexg.ParseWsKey(key)
	switch ch {
	case ChanBook:
		return ch + "." + payload[0] + ".snapshot@" + utils.FmtFloat(bookDepth) + "@" + bookRate
	case ChanTrades:
		return ch + "." + payload[0]
	case ChanFills, ChanOrders:
		return ch + "." + wsAll
	}
	return ch
}

func rpc(method string, params map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"jsonrpc": "2.0", "method": method, "id": wsReqID.Add(1), "params": params}
}

// subMsgs builds the (un)subscribe calls; a private connection signs in before it subscribes.
func (e *Paradex) subMsgs(client *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
	var reqs []interface{}
	if method == banexg.WsSubscribe && client.AccName != "" {
		token, err := e.jwt(client.AccName)
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, rpc("auth", map[string]interface{}{"bearer": token}))
	}
	for _, key := range keys {
		reqs = append(reqs, rpc(method, map[string]interface{}{"channel": serverChannel(key)}))
	}
	return reqs, nil
}

func watch[T any](e *Paradex, accName, outName string, keys, refs []string, params map[string]interface{}) (chan T, *errs.Error) {
	client, err := e.wsClient(accName)
	if err != nil {
		return nil, err
	}
	return banexg.Watch[T](e.Exchange, client, outName, "", keys, refs, params)
}

func (e *Paradex) unwatch(keys, refs []string, outName string) *errs.Error {
	client, err := e.wsClient("")
	if err != nil {
		return err
	}
	return e.Unwatch(client, outName, keys, refs)
}

func (e *Paradex) wsKeys(channel string, symbols []string) ([]string, *errs.Error) {
	markets, err := e.SymbolMarkets(symbols)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(markets))
	for i, m := range markets {
		keys[i] = banexg.WsKey(channel, m.ID)
	}
	return keys, nil
}

// WatchOrderBooks streams full snapshots of the best 15 levels every 100ms.
func (e *Paradex) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	keys, err := e.wsKeys(ChanBook, symbols)
	if err != nil {
		return nil, err
	}
	client, err := e.wsClient("")
	if err != nil {
		return nil, err
	}
	limits, lock := client.LockOdBookLimits()
	for _, k := range keys {
		_, p := banexg.ParseWsKey(k)
		limits[p[0]] = limit
	}
	lock.Unlock()
	return watch[*banexg.OrderBook](e, "", "book", keys, symbols, params)
}

func (e *Paradex) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.wsKeys(ChanBook, symbols)
	if err != nil {
		return err
	}
	return e.unwatch(keys, symbols, "book")
}

func (e *Paradex) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	keys, err := e.wsKeys(ChanTrades, symbols)
	if err != nil {
		return nil, err
	}
	return watch[*banexg.Trade](e, "", "trades", keys, symbols, params)
}

func (e *Paradex) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	keys, err := e.wsKeys(ChanTrades, symbols)
	if err != nil {
		return err
	}
	return e.unwatch(keys, symbols, "trades")
}

func watchPrivate[T any](e *Paradex, params map[string]interface{}, channel, outName string) (chan T, *errs.Error) {
	args := utils.SafeParams(params)
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	return watch[T](e, acc.Name, outName, []string{banexg.WsKey(channel)}, []string{"account"}, args)
}

// WatchMyTrades streams the fills of the account.
func (e *Paradex) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	return watchPrivate[*banexg.MyTrade](e, params, ChanFills, "mytrades")
}

// WatchPositions streams position changes: each push carries the changed market (size 0 means closed).
func (e *Paradex) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	return watchPrivate[[]*banexg.Position](e, params, ChanPositions, "positions")
}

func makeHandleWsMsg(e *Paradex) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil || !strings.HasPrefix(item.Text, "{") {
			return
		}
		var msg wsMsg
		if err := json.Unmarshal([]byte(item.Text), &msg); err != nil {
			log.Error("paradex ws msg unmarshal fail", zap.Error(err))
			return
		}
		if msg.Error != nil {
			log.Error("paradex ws error", zap.Int("code", msg.Error.Code), zap.String("msg", msg.Error.Message))
			return
		}
		if len(msg.Params.Data) == 0 {
			return // auth / subscribe acknowledgements
		}
		name, _, _ := strings.Cut(msg.Params.Channel, ".")
		var err *errs.Error
		switch name {
		case ChanBook:
			err = e.handleWsBook(client, msg.Params.Data)
		case ChanTrades:
			err = e.handleWsTrade(client, msg.Params.Data)
		case ChanFills:
			err = e.handleWsFill(client, msg.Params.Data)
		case ChanPositions:
			err = e.handleWsPosition(client, msg.Params.Data)
		}
		if err != nil {
			log.Error("handle paradex ws msg fail", zap.String("channel", name), zap.String("err", err.Short()))
		}
	}
}

func (e *Paradex) handleWsBook(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	var b bookResp
	if err := utils.UnmarshalTo(raw, &b); err != nil {
		return err
	}
	limits, lock := client.LockOdBookLimits()
	limit := limits[b.Market]
	lock.Unlock()
	ob := parseBook(e.SymbolByID(b.Market, ""), b.LastUpdatedAt, b.Bids, b.Asks, limit)
	ob.Nonce = b.SeqNo
	banexg.WriteOutChan(e.Exchange, client.Prefix("book"), ob, true)
	return nil
}

func (e *Paradex) handleWsTrade(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	t, info, err := utils.DecodeItem[Trade](raw)
	if err != nil {
		return err
	}
	price, size := float64(t.Price), float64(t.Size)
	banexg.WriteOutChan(e.Exchange, client.Prefix("trades"), &banexg.Trade{ID: t.ID, Symbol: e.SymbolByID(t.Market, ""),
		Side: sideOf(t.Side), Type: banexg.OdTypeLimit, Amount: size, Price: price, Cost: price * size,
		Timestamp: t.CreatedAt, Info: info}, true)
	return nil
}

func (e *Paradex) handleWsFill(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	f, info, err := utils.DecodeItem[Fill](raw)
	if err != nil {
		return err
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), e.parseFill(f, info), true)
	return nil
}

func (e *Paradex) handleWsPosition(client *banexg.WsClient, raw json.RawMessage) *errs.Error {
	p, info, err := utils.DecodeItem[Position](raw)
	if err != nil {
		return err
	}
	pos := e.parsePosition(p, info)
	if pos == nil {
		pos = &banexg.Position{ID: p.Market, Symbol: e.SymbolByID(p.Market, ""), TimeStamp: p.LastUpdatedAt,
			ContractSize: 1, MarginMode: banexg.MarginCross, Info: info}
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), []*banexg.Position{pos}, true)
	return nil
}
