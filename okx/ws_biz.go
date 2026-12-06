package okx

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

const (
	wsPublic   = "public"
	wsPrivate  = "private"
	wsBusiness = "business"
)

func makeHandleWsMsg(e *OKX) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil {
			return
		}
		var msg map[string]interface{}
		if err := utils.UnmarshalString(item.Text, &msg, utils.JsonNumAuto); err != nil {
			log.Error("ws msg unmarshal fail", zap.Error(err))
			return
		}
		if event, ok := msg["event"].(string); ok && event != "" {
			// Handle login success/error events
			if event == "login" {
				code := getMapString(msg, "code")
				e.WsAuthLock.Lock()
				loginSuccess := code == "0" || code == ""
				if loginSuccess {
					e.WsAuthed[client.Key] = true
				}
				// Check for pending reconnection subscriptions
				pendingRecon := e.WsPendingRecons[client.Key]
				if pendingRecon != nil {
					delete(e.WsPendingRecons, client.Key)
				}
				// Notify waiting goroutines if any
				if ch, ok := e.WsAuthDone[client.Key]; ok {
					if loginSuccess {
						ch <- nil
					} else {
						errMsg := getMapString(msg, "msg")
						ch <- errs.NewMsg(errs.CodeUnauthorized, "ws login failed: %s", errMsg)
					}
					delete(e.WsAuthDone, client.Key)
				}
				e.WsAuthLock.Unlock()
				if pendingRecon != nil {
					if !loginSuccess {
						pendingRecon.Client.FailConn(pendingRecon.ConnID, pendingRecon.Generation, true)
					} else if restoreErr := e.restorePendingSubscriptions(pendingRecon); restoreErr != nil {
						log.Error("restore subscriptions failed", zap.Error(restoreErr))
						pendingRecon.Client.FailConn(pendingRecon.ConnID, pendingRecon.Generation, false)
					} else {
						pendingRecon.Client.MarkConnReady(pendingRecon.ConnID, pendingRecon.Generation)
					}
				}
				return
			}
			if event == "notice" {
				// 64008: the server closes this connection soon for a service upgrade.
				// WsClient exposes no public way to reconnect by conn, so only warn; the normal
				// disconnect/reconnect path restores subscriptions when the server closes it.
				if code := getMapString(msg, "code"); code == "64008" {
					log.Warn("ws service upgrade notice, connection will close soon", zap.String("client", client.Key), zap.String("msg", getMapString(msg, "msg")))
				} else {
					log.Info("ws notice", zap.String("client", client.Key), zap.String("code", code), zap.String("msg", getMapString(msg, "msg")))
				}
				return
			}
			if event == "error" {
				log.Error("ws event error", zap.String("msg", banexg.RedactLogText(item.Text)))
				// Check if this is a login-related error
				code := getMapString(msg, "code")
				if code == "60011" || code == "60009" || code == "60012" {
					// Login required or login failed errors
					e.WsAuthLock.Lock()
					pendingRecon := e.WsPendingRecons[client.Key]
					delete(e.WsPendingRecons, client.Key)
					if ch, ok := e.WsAuthDone[client.Key]; ok {
						errMsg := getMapString(msg, "msg")
						ch <- errs.NewMsg(errs.CodeUnauthorized, "ws auth error: %s", errMsg)
						delete(e.WsAuthDone, client.Key)
					}
					e.WsAuthLock.Unlock()
					if pendingRecon != nil {
						pendingRecon.Client.FailConn(pendingRecon.ConnID, pendingRecon.Generation, true)
					}
				}
			}
			return
		}
		arg, _ := msg["arg"].(map[string]interface{})
		channel := getMapString(arg, "channel")
		switch {
		case channel == WsChanTrades:
			e.handleWsTrades(client, msg, arg)
		case channel == WsChanBooks || channel == WsChanBooks5 || channel == "bbo-tbt" || channel == "books-l2-tbt" || channel == "books50-l2-tbt":
			e.handleWsOrderBooks(client, msg, arg, channel)
		case channel == WsChanBalancePosition:
			e.handleWsBalanceAndPosition(client, msg)
		case channel == WsChanPositions:
			e.handleWsPositions(client, msg, arg)
		case channel == WsChanOrders:
			e.handleWsOrders(client, msg, arg)
		case channel == WsChanOrdersAlgo:
			e.handleWsAlgoOrders(client, msg, arg)
		case channel == WsChanMarkPrice:
			e.handleWsMarkPrices(client, msg, arg)
		case strings.HasPrefix(channel, WsChanCandlePrefix):
			e.handleWsOHLCV(client, msg, arg)
		default:
			if channel != "" {
				log.Debug("unhandled ws channel", zap.String("channel", channel))
			}
		}
	}
}

func makeHandleWsReCon(e *OKX) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		if client == nil {
			return nil
		}
		keys := client.GetSubKeys(connID)
		if client.MarketType == wsPrivate || client.MarketType == wsBusiness && client.AccName != "" {
			generation := client.DeferConnReady(connID)
			// Clear auth state on reconnect to force re-login
			e.WsAuthLock.Lock()
			delete(e.WsAuthed, client.Key)
			// Store pending recon info for subscription restoration after login
			e.WsPendingRecons[client.Key] = &WsPendingRecon{
				Client:     client,
				ConnID:     connID,
				Generation: generation,
				Keys:       keys,
			}
			e.WsAuthLock.Unlock()

			acc, err := e.GetAccount(client.AccName)
			if err != nil {
				return err
			}
			// Send login request without waiting (non-blocking)
			// Subscriptions will be restored in message handler after login succeeds
			return e.writeWsLogin(client, acc, connID, true, generation)
		}
		// For public WebSocket, restore subscriptions immediately
		if len(keys) == 0 {
			return nil
		}
		args := make([]map[string]interface{}, 0, len(keys))
		for _, key := range keys {
			ch, instType, instId := parseWsKey(key)
			arg := map[string]interface{}{FldChannel: ch}
			if instType != "" {
				arg[FldInstType] = instType
			}
			if instId != "" {
				arg[FldInstId] = instId
			}
			args = append(args, arg)
		}
		return e.writeWsArgsMode(client, connID, true, keys, args, true, 0)
	}
}

func (e *OKX) WatchOrderBooks(symbols []string, limit int, params map[string]interface{}) (chan *banexg.OrderBook, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required for WatchOrderBooks")
	}
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(wsPublic, "")
	if err != nil {
		return nil, err
	}
	channel := WsChanBooks
	if limit > 0 && limit <= 5 {
		channel = WsChanBooks5
	}
	argsList := make([]map[string]interface{}, 0, len(symbols))
	keys := make([]string, 0, len(symbols))
	limits, lock := client.LockOdBookLimits()
	for _, sym := range symbols {
		id, err := e.GetMarketID(sym)
		if err != nil {
			lock.Unlock()
			return nil, err
		}
		argsList = append(argsList, map[string]interface{}{FldChannel: channel, FldInstId: id})
		keys = append(keys, buildWsKey(channel, id))
		if limit > 0 {
			limits[sym] = limit
		} else if limits[sym] == 0 {
			limits[sym] = 400
		}
	}
	lock.Unlock()
	if err := e.writeWsArgs(client, 0, true, keys, argsList); err != nil {
		return nil, err
	}
	chanKey := client.Prefix(channel)
	create := func(cap int) chan *banexg.OrderBook { return make(chan *banexg.OrderBook, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, params)
	e.AddWsChanRefs(chanKey, symbols...)
	e.DumpWS("WatchOrderBooks", symbols)
	return out, nil
}

func (e *OKX) UnWatchOrderBooks(symbols []string, params map[string]interface{}) *errs.Error {
	if len(symbols) == 0 {
		return errs.NewMsg(errs.CodeParamRequired, "symbols required for UnWatchOrderBooks")
	}
	client, err := e.getWsClient(wsPublic, "")
	if err != nil {
		return err
	}
	// WatchOrderBooks subscribes books5 for limit<=5 and books otherwise; unsubscribe the one in use
	argsByChan := make(map[string][]map[string]interface{})
	keysByChan := make(map[string][]string)
	symsByChan := make(map[string][]string)
	for _, sym := range symbols {
		id, err := e.GetMarketID(sym)
		if err != nil {
			return err
		}
		channel := WsChanBooks
		if client.HasSubKeyPrefix(buildWsKey(WsChanBooks5, id)) {
			channel = WsChanBooks5
		}
		argsByChan[channel] = append(argsByChan[channel], map[string]interface{}{FldChannel: channel, FldInstId: id})
		keysByChan[channel] = append(keysByChan[channel], buildWsKey(channel, id))
		symsByChan[channel] = append(symsByChan[channel], sym)
	}
	for channel, argsList := range argsByChan {
		if err := e.writeWsArgs(client, 0, false, keysByChan[channel], argsList); err != nil {
			return err
		}
		e.DelWsChanRefs(client.Prefix(channel), symsByChan[channel]...)
	}
	return nil
}

func (e *OKX) WatchTrades(symbols []string, params map[string]interface{}) (chan *banexg.Trade, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required for WatchTrades")
	}
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(wsPublic, "")
	if err != nil {
		return nil, err
	}
	channel := WsChanTrades
	argsList := make([]map[string]interface{}, 0, len(symbols))
	keys := make([]string, 0, len(symbols))
	for _, sym := range symbols {
		id, err := e.GetMarketID(sym)
		if err != nil {
			return nil, err
		}
		argsList = append(argsList, map[string]interface{}{FldChannel: channel, FldInstId: id})
		keys = append(keys, buildWsKey(channel, id))
	}
	if err := e.writeWsArgs(client, 0, true, keys, argsList); err != nil {
		return nil, err
	}
	chanKey := client.Prefix(channel)
	create := func(cap int) chan *banexg.Trade { return make(chan *banexg.Trade, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, params)
	e.AddWsChanRefs(chanKey, symbols...)
	e.DumpWS("WatchTrades", symbols)
	return out, nil
}

func (e *OKX) UnWatchTrades(symbols []string, params map[string]interface{}) *errs.Error {
	if len(symbols) == 0 {
		return errs.NewMsg(errs.CodeParamRequired, "symbols required for UnWatchTrades")
	}
	client, err := e.getWsClient(wsPublic, "")
	if err != nil {
		return err
	}
	channel := WsChanTrades
	argsList := make([]map[string]interface{}, 0, len(symbols))
	keys := make([]string, 0, len(symbols))
	for _, sym := range symbols {
		id, err := e.GetMarketID(sym)
		if err != nil {
			return err
		}
		argsList = append(argsList, map[string]interface{}{FldChannel: channel, FldInstId: id})
		keys = append(keys, buildWsKey(channel, id))
	}
	if err := e.writeWsArgs(client, 0, false, keys, argsList); err != nil {
		return err
	}
	chanKey := client.Prefix(channel)
	e.DelWsChanRefs(chanKey, symbols...)
	return nil
}

func (e *OKX) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	if len(jobs) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "jobs required for WatchOHLCVs")
	}
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(wsBusiness, "")
	if err != nil {
		return nil, err
	}
	argsList := make([]map[string]interface{}, 0, len(jobs))
	keys := make([]string, 0, len(jobs))
	refKeys := make([]string, 0, len(jobs))
	for _, job := range jobs {
		symbol := job[0]
		timeframe := job[1]
		if symbol == "" || timeframe == "" {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid job for WatchOHLCVs")
		}
		id, err := e.GetMarketID(symbol)
		if err != nil {
			return nil, err
		}
		tf := e.GetTimeFrame(timeframe)
		if tf == "" {
			return nil, errs.NewMsg(errs.CodeInvalidTimeFrame, "invalid timeframe: %s", timeframe)
		}
		channel := okxCandleChannel(tf)
		argsList = append(argsList, map[string]interface{}{FldChannel: channel, FldInstId: id})
		keys = append(keys, buildWsKey(channel, id))
		refKeys = append(refKeys, symbol+"@"+timeframe)
	}
	if err := e.writeWsArgs(client, 0, true, keys, argsList); err != nil {
		return nil, err
	}
	chanKey := client.Prefix("candle")
	create := func(cap int) chan *banexg.PairTFKline { return make(chan *banexg.PairTFKline, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, params)
	e.AddWsChanRefs(chanKey, refKeys...)
	e.DumpWS("WatchOHLCVs", jobs)
	return out, nil
}

func (e *OKX) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	if len(jobs) == 0 {
		return errs.NewMsg(errs.CodeParamRequired, "jobs required for UnWatchOHLCVs")
	}
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return err
	}
	client, err := e.getWsClient(wsBusiness, "")
	if err != nil {
		return err
	}
	argsList := make([]map[string]interface{}, 0, len(jobs))
	keys := make([]string, 0, len(jobs))
	refKeys := make([]string, 0, len(jobs))
	for _, job := range jobs {
		symbol := job[0]
		timeframe := job[1]
		if symbol == "" || timeframe == "" {
			return errs.NewMsg(errs.CodeParamInvalid, "invalid job for UnWatchOHLCVs")
		}
		id, err := e.GetMarketID(symbol)
		if err != nil {
			return err
		}
		tf := e.GetTimeFrame(timeframe)
		if tf == "" {
			return errs.NewMsg(errs.CodeInvalidTimeFrame, "invalid timeframe: %s", timeframe)
		}
		channel := okxCandleChannel(tf)
		argsList = append(argsList, map[string]interface{}{FldChannel: channel, FldInstId: id})
		keys = append(keys, buildWsKey(channel, id))
		refKeys = append(refKeys, symbol+"@"+timeframe)
	}
	if err := e.writeWsArgs(client, 0, false, keys, argsList); err != nil {
		return err
	}
	chanKey := client.Prefix("candle")
	e.DelWsChanRefs(chanKey, refKeys...)
	return nil
}

func (e *OKX) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required for WatchMarkPrices")
	}
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(wsPublic, "")
	if err != nil {
		return nil, err
	}
	channel := WsChanMarkPrice
	argsList := make([]map[string]interface{}, 0, len(symbols))
	keys := make([]string, 0, len(symbols))
	for _, sym := range symbols {
		id, err := e.GetMarketID(sym)
		if err != nil {
			return nil, err
		}
		argsList = append(argsList, map[string]interface{}{FldChannel: channel, FldInstId: id})
		keys = append(keys, buildWsKey(channel, id))
	}
	if err := e.writeWsArgs(client, 0, true, keys, argsList); err != nil {
		return nil, err
	}
	chanKey := client.Prefix("markPrice")
	create := func(cap int) chan map[string]float64 { return make(chan map[string]float64, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, params)
	e.AddWsChanRefs(chanKey, "markPrice")
	e.DumpWS("WatchMarkPrices", symbols)
	return out, nil
}

func (e *OKX) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	if len(symbols) == 0 {
		return errs.NewMsg(errs.CodeParamRequired, "symbols required for UnWatchMarkPrices")
	}
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return err
	}
	client, err := e.getWsClient(wsPublic, "")
	if err != nil {
		return err
	}
	channel := WsChanMarkPrice
	argsList := make([]map[string]interface{}, 0, len(symbols))
	keys := make([]string, 0, len(symbols))
	for _, sym := range symbols {
		id, err := e.GetMarketID(sym)
		if err != nil {
			return err
		}
		argsList = append(argsList, map[string]interface{}{FldChannel: channel, FldInstId: id})
		keys = append(keys, buildWsKey(channel, id))
	}
	if err := e.writeWsArgs(client, 0, false, keys, argsList); err != nil {
		return err
	}
	chanKey := client.Prefix("markPrice")
	e.DelWsChanRefs(chanKey, "markPrice")
	return nil
}

func (e *OKX) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	client, err := e.subscribePrivateChannel(params, WsChanBalancePosition, "", "")
	if err != nil {
		return nil, err
	}
	chanKey := client.Prefix("balance")
	create := func(cap int) chan *banexg.Balances { return make(chan *banexg.Balances, cap) }
	args := utils.SafeParams(params)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, "account")
	if balances, err := e.FetchBalance(args); err == nil && balances != nil {
		if acc, err := e.GetAccount(client.AccName); err == nil {
			acc.LockBalance.Lock()
			acc.MarBalances[client.MarketType] = balances
			acc.LockBalance.Unlock()
		}
		out <- balances
	}
	e.DumpWS("WatchBalance", nil)
	return out, nil
}

func (e *OKX) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	// positions channel requires instType, default to ANY for all position types
	instType := utils.PopMapVal(args, FldInstType, "ANY")
	client, err := e.subscribePrivateChannel(args, WsChanPositions, instType, "")
	if err != nil {
		return nil, err
	}
	chanKey := client.Prefix("positions")
	create := func(cap int) chan []*banexg.Position { return make(chan []*banexg.Position, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, "account")
	if positions, err := e.FetchPositions(nil, args); err == nil && len(positions) > 0 {
		if acc, err := e.GetAccount(client.AccName); err == nil {
			acc.LockPos.Lock()
			acc.MarPositions[client.MarketType] = positions
			acc.LockPos.Unlock()
		}
		out <- positions
	}
	e.DumpWS("WatchPositions", nil)
	return out, nil
}

func (e *OKX) WatchAccountConfig(params map[string]interface{}) (chan *banexg.AccountConfig, *errs.Error) {
	client, err := e.subscribePrivateChannel(params, WsChanBalancePosition, "", "")
	if err != nil {
		return nil, err
	}
	chanKey := client.Prefix("accConfig")
	create := func(cap int) chan *banexg.AccountConfig { return make(chan *banexg.AccountConfig, cap) }
	args := utils.SafeParams(params)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, "account")
	e.DumpWS("WatchAccountConfig", nil)
	return out, nil
}

func (e *OKX) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	symbol := utils.PopMapVal(args, banexg.ParamSymbol, "")
	instType := ""
	instId := ""
	if symbol != "" {
		_, market, err := e.LoadArgsMarket(symbol, args)
		if err != nil {
			return nil, err
		}
		instId = market.ID
		instType = instTypeFromMarket(market)
	} else {
		marketType, contractType, err := e.LoadArgsMarketType(args, "")
		if err != nil {
			return nil, err
		}
		instType = instTypeByMarket(marketType, contractType)
	}
	// Subscribe to regular orders channel (on private endpoint)
	client, err := e.subscribePrivateChannel(args, WsChanOrders, instType, instId)
	if err != nil {
		return nil, err
	}
	chanKey := client.Prefix("mytrades")
	// Store the channel key so algo orders (business endpoint) can write to the same channel
	e.WsMyTradesChanKey = chanKey
	// Subscribe to algo orders channel (on business endpoint) for trigger/conditional/oco orders
	if err := e.subscribeAlgoOrdersChannel(args, instType, instId); err != nil {
		log.Warn("subscribe algo orders channel fail", zap.Error(err))
	}
	create := func(cap int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, "account")
	e.DumpWS("WatchMyTrades", nil)
	return out, nil
}

// subscribeAlgoOrdersChannel subscribes to the orders-algo channel on business endpoint.
// This channel provides updates for algo orders (trigger/conditional/oco/twap/move_order_stop).
func (e *OKX) subscribeAlgoOrdersChannel(params map[string]interface{}, instType, instId string) *errs.Error {
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return err
	}
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return err
	}
	// Get business WebSocket client
	client, err := e.getWsClient(wsBusiness, acc.Name)
	if err != nil {
		return err
	}
	// Login to business WebSocket
	if err := e.wsLogin(client, acc, 0); err != nil {
		return err
	}
	// Build subscription args
	arg := map[string]interface{}{FldChannel: WsChanOrdersAlgo}
	if instType != "" {
		arg[FldInstType] = instType
	}
	if instId != "" {
		arg[FldInstId] = instId
	}
	key := buildWsKeyWithType(WsChanOrdersAlgo, instType, instId)
	return e.writeWsArgs(client, 0, true, []string{key}, []map[string]interface{}{arg})
}

func (e *OKX) getWsClient(kind, accName string) (*banexg.WsClient, *errs.Error) {
	var hostKey string
	switch kind {
	case wsPublic:
		hostKey = HostWsPublic
	case wsPrivate:
		hostKey = HostWsPrivate
	case wsBusiness:
		hostKey = HostWsBusiness
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "invalid ws type: %s", kind)
	}
	wsUrl := e.GetHost(hostKey)
	if wsUrl == "" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "ws host missing for %s", kind)
	}
	return e.GetClient(wsUrl, kind, accName)
}

func (e *OKX) subscribePrivateChannel(params map[string]interface{}, channel, instType, instId string) (*banexg.WsClient, *errs.Error) {
	client, err := e.getAuthClient(params)
	if err != nil {
		return nil, err
	}
	arg := map[string]interface{}{FldChannel: channel}
	if instType != "" {
		arg[FldInstType] = instType
	}
	if instId != "" {
		arg[FldInstId] = instId
	}
	key := buildWsKeyWithType(channel, instType, instId)
	if err := e.writeWsArgs(client, 0, true, []string{key}, []map[string]interface{}{arg}); err != nil {
		return nil, err
	}
	return client, nil
}

func (e *OKX) getAuthClient(params map[string]interface{}) (*banexg.WsClient, *errs.Error) {
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	client, err := e.getWsClient(wsPrivate, acc.Name)
	if err != nil {
		return nil, err
	}
	if err := e.wsLogin(client, acc, 0); err != nil {
		return nil, err
	}
	return client, nil
}

// wsLoginAsync sends login request without waiting for response (for reconnection).
func (e *OKX) wsLoginAsync(client *banexg.WsClient, acc *banexg.Account, connID int) *errs.Error {
	return e.writeWsLogin(client, acc, connID, false, 0)
}

func (e *OKX) writeWsLogin(client *banexg.WsClient, acc *banexg.Account, connID int, recovery bool,
	generation uint64) *errs.Error {
	if client == nil || acc == nil {
		return errs.NewMsg(errs.CodeParamInvalid, "invalid ws login args")
	}
	_, creds, err := e.GetAccountCreds(acc.Name)
	if err != nil {
		return err
	}
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	payload := timestamp + "GET" + "/users/self/verify"
	sign, err2 := utils.Signature(payload, creds.Secret, "hmac", "sha256", "base64")
	if err2 != nil {
		return errs.New(errs.CodeSignFail, err2)
	}
	args := []map[string]interface{}{
		{
			"apiKey":     creds.ApiKey,
			"passphrase": creds.Password,
			"timestamp":  timestamp,
			"sign":       sign,
		},
	}
	req := map[string]interface{}{
		"op":   "login",
		"args": args,
	}
	_, conn := client.UpdateSubs(connID, true, []string{})
	if conn == nil {
		return errs.NewMsg(errs.CodeRunTime, "get ws conn fail")
	}
	if recovery {
		return client.WriteRecoveryFor(conn, generation, req, nil)
	}
	return client.Write(conn, req, nil)
}

func (e *OKX) wsLogin(client *banexg.WsClient, acc *banexg.Account, connID int) *errs.Error {
	if client == nil || acc == nil {
		return errs.NewMsg(errs.CodeParamInvalid, "invalid ws login args")
	}

	e.WsAuthLock.Lock()
	// Check if already authenticated
	if e.WsAuthed[client.Key] {
		e.WsAuthLock.Unlock()
		return nil
	}
	// Check if another goroutine is already logging in
	if doneCh, waiting := e.WsAuthDone[client.Key]; waiting {
		e.WsAuthLock.Unlock()
		// Wait for the existing login to complete
		select {
		case authErr := <-doneCh:
			// Put the result back for other waiters
			select {
			case doneCh <- authErr:
			default:
			}
			return authErr
		case <-time.After(10 * time.Second):
			return errs.NewMsg(errs.CodeTimeout, "ws login timeout (waiting)")
		}
	}

	// Create completion channel for this client (buffered to allow multiple reads)
	doneCh := make(chan *errs.Error, 10)
	e.WsAuthDone[client.Key] = doneCh
	e.WsAuthLock.Unlock()

	_, creds, err := e.GetAccountCreds(acc.Name)
	if err != nil {
		e.WsAuthLock.Lock()
		delete(e.WsAuthDone, client.Key)
		e.WsAuthLock.Unlock()
		return err
	}
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	payload := timestamp + "GET" + "/users/self/verify"
	sign, err2 := utils.Signature(payload, creds.Secret, "hmac", "sha256", "base64")
	if err2 != nil {
		e.WsAuthLock.Lock()
		delete(e.WsAuthDone, client.Key)
		e.WsAuthLock.Unlock()
		return errs.New(errs.CodeSignFail, err2)
	}
	args := []map[string]interface{}{
		{
			"apiKey":     creds.ApiKey,
			"passphrase": creds.Password,
			"timestamp":  timestamp,
			"sign":       sign,
		},
	}
	req := map[string]interface{}{
		"op":   "login",
		"args": args,
	}
	_, conn := client.UpdateSubs(connID, true, []string{})
	if conn == nil {
		e.WsAuthLock.Lock()
		delete(e.WsAuthDone, client.Key)
		e.WsAuthLock.Unlock()
		return errs.NewMsg(errs.CodeRunTime, "get ws conn fail")
	}
	if writeErr := client.Write(conn, req, nil); writeErr != nil {
		e.WsAuthLock.Lock()
		delete(e.WsAuthDone, client.Key)
		e.WsAuthLock.Unlock()
		return writeErr
	}

	// Wait for login response with timeout
	select {
	case authErr := <-doneCh:
		e.WsAuthLock.Lock()
		if authErr == nil {
			e.WsAuthed[client.Key] = true
		}
		// Keep channel for other waiters, clean up after brief delay
		e.WsAuthLock.Unlock()
		go func() {
			time.Sleep(500 * time.Millisecond)
			e.WsAuthLock.Lock()
			delete(e.WsAuthDone, client.Key)
			e.WsAuthLock.Unlock()
		}()
		return authErr
	case <-time.After(10 * time.Second):
		e.WsAuthLock.Lock()
		delete(e.WsAuthDone, client.Key)
		e.WsAuthLock.Unlock()
		return errs.NewMsg(errs.CodeTimeout, "ws login timeout")
	}
}

// restorePendingSubscriptions restores subscriptions after successful reconnection login.
func (e *OKX) restorePendingSubscriptions(recon *WsPendingRecon) *errs.Error {
	if recon == nil || recon.Client == nil || len(recon.Keys) == 0 {
		return nil
	}
	args := make([]map[string]interface{}, 0, len(recon.Keys))
	for _, key := range recon.Keys {
		ch, instType, instId := parseWsKey(key)
		arg := map[string]interface{}{FldChannel: ch}
		if instType != "" {
			arg[FldInstType] = instType
		}
		if instId != "" {
			arg[FldInstId] = instId
		}
		args = append(args, arg)
	}
	return e.writeWsArgsMode(recon.Client, recon.ConnID, true, recon.Keys, args, true, recon.Generation)
}

func (e *OKX) writeWsArgs(client *banexg.WsClient, connID int, isSub bool, keys []string, args []map[string]interface{}) *errs.Error {
	return e.writeWsArgsMode(client, connID, isSub, keys, args, false, 0)
}

func (e *OKX) writeWsArgsMode(client *banexg.WsClient, connID int, isSub bool, keys []string,
	args []map[string]interface{}, recovery bool, generation uint64) *errs.Error {
	if client == nil {
		return errs.NewMsg(errs.CodeParamInvalid, "ws client required")
	}
	if !isSub {
		return e.writeWsUnsub(client, keys, args)
	}
	_, conn := client.UpdateSubs(connID, isSub, keys)
	if conn == nil {
		return errs.NewMsg(errs.CodeRunTime, "get ws conn fail")
	}
	req := map[string]interface{}{
		"op":   "subscribe",
		"args": args,
	}
	if recovery {
		return client.WriteRecoveryFor(conn, generation, req, nil)
	}
	return client.Write(conn, req, nil)
}

// writeWsUnsub unsubscribes keys on the connections that own them. UpdateSubs returns no
// connection for an unsubscribe, so the owner is looked up from the client's subscription keys.
func (e *OKX) writeWsUnsub(client *banexg.WsClient, keys []string, args []map[string]interface{}) *errs.Error {
	argByKey := make(map[string]map[string]interface{}, len(keys))
	for i, key := range keys {
		if i < len(args) {
			argByKey[key] = args[i]
		}
	}
	connMap, lock := client.LockConns()
	conns := make(map[int]*banexg.AsyncConn, len(connMap))
	for id, conn := range connMap {
		conns[id] = conn
	}
	lock.Unlock()
	for connID, conn := range conns {
		var useKeys []string
		var useArgs []map[string]interface{}
		for _, key := range client.GetSubKeys(connID) {
			if arg, ok := argByKey[key]; ok {
				useKeys = append(useKeys, key)
				useArgs = append(useArgs, arg)
			}
		}
		if len(useKeys) == 0 {
			continue
		}
		client.UpdateSubs(connID, false, useKeys)
		req := map[string]interface{}{"op": "unsubscribe", "args": useArgs}
		if err := client.Write(conn, req, nil); err != nil {
			return err
		}
	}
	return nil
}

func (e *OKX) handleWsTrades(client *banexg.WsClient, msg map[string]interface{}, arg map[string]interface{}) {
	items := getMapSlice(msg, "data")
	instId := getMapString(arg, "instId")
	if instId == "" {
		for _, item := range items {
			instId = getMapString(item, "instId")
			break
		}
	}
	if instId != "" {
		client.SetSubsKeyStamp(buildWsKey("trades", instId), bntp.UTCStamp())
	}
	chanKey := client.Prefix("trades")
	for _, item := range items {
		trade := parseWsTradeItem(e, item)
		if trade == nil {
			continue
		}
		banexg.WriteOutChan(e.Exchange, chanKey, trade, true)
	}
}

func (e *OKX) handleWsOrderBooks(client *banexg.WsClient, msg map[string]interface{}, arg map[string]interface{}, channel string) {
	items := getMapSlice(msg, "data")
	instId := getMapString(arg, "instId")
	if instId == "" {
		for _, item := range items {
			instId = getMapString(item, "instId")
			break
		}
	}
	if instId != "" {
		client.SetSubsKeyStamp(buildWsKey(channel, instId), bntp.UTCStamp())
	}
	action := getMapString(msg, "action")
	chanKey := client.Prefix(channel)
	for _, item := range items {
		book, resync := e.applyWsOrderBookUpdate(client, item, channel, action)
		if resync {
			log.Warn("ws order book sequence gap, resubscribing", zap.String("channel", channel), zap.String("instId", getMapString(item, "instId")))
			e.resubscribeWsChannel(client, channel, getMapString(item, "instId"))
		}
		if book == nil {
			continue
		}
		banexg.WriteOutChan(e.Exchange, chanKey, book, true)
	}
}

// resubscribeWsChannel unsubscribes and subscribes a public channel/instId so that a fresh snapshot is pushed.
func (e *OKX) resubscribeWsChannel(client *banexg.WsClient, channel, instId string) {
	keys := []string{buildWsKey(channel, instId)}
	args := []map[string]interface{}{{FldChannel: channel, FldInstId: instId}}
	for _, isSub := range []bool{false, true} {
		if err := e.writeWsArgs(client, 0, isSub, keys, args); err != nil {
			log.Error("resubscribe ws channel fail", zap.String("key", keys[0]), zap.Bool("sub", isSub), zap.Error(err))
			return
		}
	}
}

// applyWsOrderBookUpdate applies one book push. The book's Nonce holds the last seqId.
// resync is true when an incremental push does not continue the local book (prevSeqId != last seqId);
// the local book is then dropped and the caller must resubscribe to get a new snapshot.
// Channels without prevSeqId (books5, bbo-tbt) are never sequence checked.
func (e *OKX) applyWsOrderBookUpdate(client *banexg.WsClient, item map[string]interface{}, channel, action string) (*banexg.OrderBook, bool) {
	instId := getMapString(item, "instId")
	if instId == "" {
		return nil, false
	}
	market := getMarketByIDAny(e, instId, "")
	symbol := instId
	if market != nil {
		symbol = market.Symbol
	}
	asksRaw := getMapSlice(item, "asks")
	bidsRaw := getMapSlice(item, "bids")
	asks := parseWsBookSide(asksRaw)
	bids := parseWsBookSide(bidsRaw)
	ts := parseInt(getMapString(item, "ts"))
	_, hasSeq := item["prevSeqId"]
	seqId := parseInt(getMapString(item, "seqId"))
	e.OdBookLock.Lock()
	book, ok := e.OrderBooks[symbol]
	if hasSeq && action != "snapshot" {
		if !ok {
			// incremental push without a local snapshot: wait for the snapshot of the pending subscription
			e.OdBookLock.Unlock()
			return nil, false
		}
		if parseInt(getMapString(item, "prevSeqId")) != book.Nonce {
			delete(e.OrderBooks, symbol)
			e.OdBookLock.Unlock()
			return nil, true
		}
	}
	if !ok || action == "snapshot" {
		limit := len(asks)
		if len(bids) > limit {
			limit = len(bids)
		}
		if limit == 0 {
			limit = 400
		}
		book = &banexg.OrderBook{
			Symbol:    symbol,
			TimeStamp: ts,
			Asks:      banexg.NewOdBookSide(false, limit, asks),
			Bids:      banexg.NewOdBookSide(true, limit, bids),
			Nonce:     seqId,
			Limit:     limit,
			Cache:     make([]map[string]string, 0),
		}
		e.OrderBooks[symbol] = book
		e.OdBookLock.Unlock()
		return book, false
	}
	e.OdBookLock.Unlock()
	if len(asks) > 0 {
		book.Asks.Update(asks)
	}
	if len(bids) > 0 {
		book.Bids.Update(bids)
	}
	book.TimeStamp = ts
	if hasSeq {
		book.Nonce = seqId
	}
	return book, false
}

func (e *OKX) handleWsOHLCV(client *banexg.WsClient, msg map[string]interface{}, arg map[string]interface{}) {
	items := getMapSlice(msg, "data")
	if len(items) == 0 {
		return
	}
	channel := getMapString(arg, "channel")
	instId := getMapString(arg, "instId")
	if instId == "" {
		instId = getMapString(items[0], "instId")
	}
	if channel == "" || instId == "" {
		return
	}
	symbol := instId
	contract := false
	if market := getMarketByIDAny(e, instId, ""); market != nil {
		symbol = market.Symbol
		contract = market.Contract
	}
	tf := e.timeFrameFromBar(strings.TrimPrefix(channel, WsChanCandlePrefix))
	client.SetSubsKeyStamp(buildWsKey(channel, instId), bntp.UTCStamp())
	chanKey := client.Prefix("candle")
	for _, item := range items {
		kline := parseWsCandleItem(item, contract)
		if kline == nil {
			continue
		}
		out := &banexg.PairTFKline{
			Symbol:    symbol,
			TimeFrame: tf,
			Kline:     *kline,
		}
		banexg.WriteOutChan(e.Exchange, chanKey, out, true)
	}
}

func (e *OKX) handleWsMarkPrices(client *banexg.WsClient, msg map[string]interface{}, _ map[string]interface{}) {
	items := getMapSlice(msg, "data")
	if len(items) == 0 {
		return
	}
	result := map[string]float64{}
	e.MarkPriceLock.Lock()
	for _, item := range items {
		symbol, price, marketType, instId := parseWsMarkPriceItem(e, item)
		if symbol == "" {
			continue
		}
		if marketType == "" {
			marketType = banexg.MarketSpot
		}
		data, ok := e.MarkPrices[marketType]
		if !ok {
			data = map[string]float64{}
			e.MarkPrices[marketType] = data
		}
		data[symbol] = price
		result[symbol] = price
		if instId != "" {
			client.SetSubsKeyStamp(buildWsKey("mark-price", instId), bntp.UTCStamp())
		}
	}
	e.MarkPriceLock.Unlock()
	if len(result) > 0 {
		banexg.WriteOutChan(e.Exchange, client.Prefix("markPrice"), result, true)
	}
}

func (e *OKX) handleWsBalanceAndPosition(client *banexg.WsClient, msg map[string]interface{}) {
	items := getMapSlice(msg, "data")
	if len(items) == 0 {
		return
	}
	chanKey := client.Prefix("balance")
	posChanKey := client.Prefix("positions")
	accChanKey := client.Prefix("accConfig")
	termKey := buildWsKey("balance_and_position", "")
	// Check if dedicated positions channel is subscribed to avoid duplicate position updates.
	// The positions channel provides complete data while balance_and_position provides incomplete position data.
	posChannelSubscribed := e.hasPositionsSubscription(client)
	for _, item := range items {
		pTime := parseInt(getMapString(item, "pTime"))
		balData := getMapSlice(item, "balData")
		if len(balData) > 0 {
			balances := parseWsBalanceData(e, balData)
			if balances != nil {
				if pTime > 0 {
					balances.TimeStamp = pTime
				}
				if acc, err := e.GetAccount(client.AccName); err == nil {
					acc.LockBalance.Lock()
					acc.MarBalances[client.MarketType] = balances
					acc.LockBalance.Unlock()
				}
				banexg.WriteOutChan(e.Exchange, chanKey, balances, true)
			}
		}
		posData := getMapSlice(item, "posData")
		if len(posData) > 0 {
			positions := parseWsPositions(e, posData)
			if len(positions) > 0 {
				var accConfigs []*banexg.AccountConfig
				if acc, err := e.GetAccount(client.AccName); err == nil {
					acc.LockPos.Lock()
					acc.MarPositions[client.MarketType] = positions
					acc.LockPos.Unlock()
					accConfigs = updateAccLeverages(acc, positions)
				}
				// Only send positions if dedicated positions channel is not subscribed
				if !posChannelSubscribed {
					banexg.WriteOutChan(e.Exchange, posChanKey, positions, true)
				}
				for _, cfg := range accConfigs {
					banexg.WriteOutChan(e.Exchange, accChanKey, cfg, true)
				}
			}
		}
		if pTime > 0 {
			client.SetSubsKeyStamp(termKey, pTime)
		} else {
			client.SetSubsKeyStamp(termKey, bntp.UTCStamp())
		}
	}
}

// hasPositionsSubscription checks if the dedicated 'positions' channel is subscribed for this client.
func (e *OKX) hasPositionsSubscription(client *banexg.WsClient) bool {
	if client == nil {
		return false
	}
	// Check all WebSocket clients for positions channel subscription
	for _, c := range e.WSClientSnapshot() {
		if c.AccName != client.AccName {
			continue
		}
		if c.HasSubKeyPrefix(WsChanPositions) {
			return true
		}
	}
	return false
}

func (e *OKX) handleWsPositions(client *banexg.WsClient, msg map[string]interface{}, arg map[string]interface{}) {
	items := getMapSlice(msg, "data")
	if len(items) == 0 {
		return
	}
	instType := getMapString(arg, "instType")
	positions := parseWsFullPositions(e, items)
	if len(positions) == 0 {
		return
	}
	posChanKey := client.Prefix("positions")
	accChanKey := client.Prefix("accConfig")
	termKey := buildWsKeyWithType("positions", instType, "")
	var accConfigs []*banexg.AccountConfig
	if acc, err := e.GetAccount(client.AccName); err == nil {
		acc.LockPos.Lock()
		acc.MarPositions[client.MarketType] = positions
		acc.LockPos.Unlock()
		accConfigs = updateAccLeverages(acc, positions)
	}
	banexg.WriteOutChan(e.Exchange, posChanKey, positions, true)
	for _, cfg := range accConfigs {
		banexg.WriteOutChan(e.Exchange, accChanKey, cfg, true)
	}
	client.SetSubsKeyStamp(termKey, bntp.UTCStamp())
}

func parseWsTradeItem(e *OKX, item map[string]interface{}) *banexg.Trade {
	instId := getMapString(item, "instId")
	if instId == "" {
		return nil
	}
	symbol := instId
	market := getMarketByIDAny(e, instId, "")
	if market != nil {
		symbol = market.Symbol
	}
	price := parseFloat(getMapString(item, "px"))
	amount := parseFloat(getMapString(item, "sz"))
	trade := &banexg.Trade{
		ID:        getMapString(item, "tradeId"),
		Symbol:    symbol,
		Price:     price,
		Amount:    amount,
		Cost:      contractCost(market, price, amount),
		Timestamp: parseInt(getMapString(item, "ts")),
		Side:      strings.ToLower(getMapString(item, "side")),
		Info:      item,
	}
	return trade
}

func parseWsBookSide(levels []map[string]interface{}) [][2]float64 {
	if len(levels) == 0 {
		return nil
	}
	res := make([][2]float64, 0, len(levels))
	for _, lvl := range levels {
		price := parseFloat(getMapString(lvl, "0"))
		size := parseFloat(getMapString(lvl, "1"))
		if price == 0 && size == 0 {
			continue
		}
		res = append(res, [2]float64{price, size})
	}
	return res
}

func parseWsBalanceData(e *OKX, items []map[string]interface{}) *banexg.Balances {
	if len(items) == 0 {
		return nil
	}
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}}
	for _, item := range items {
		ccy := getMapString(item, "ccy")
		if ccy == "" {
			continue
		}
		code := e.SafeCurrencyCode(ccy)
		free := parseFloat(getMapString(item, "availBal"))
		if free == 0 {
			free = parseFloat(getMapString(item, "cashBal"))
		}
		used := parseFloat(getMapString(item, "frozenBal"))
		total := parseFloat(getMapString(item, "eq"))
		if total == 0 {
			total = free + used
		}
		res.Assets[code] = &banexg.Asset{Code: code, Free: free, Used: used, Total: total}
	}
	return res.Init()
}

// parseWsFullPositions parses positions from the dedicated 'positions' channel
// which provides complete position data including lever, liqPx, markPx, margin, mgnRatio, upl.
func parseWsFullPositions(e *OKX, items []map[string]interface{}) []*banexg.Position {
	if len(items) == 0 {
		return nil
	}
	res := make([]*banexg.Position, 0, len(items))
	for _, item := range items {
		pos := parseWsFullPosition(e, item)
		if pos != nil {
			res = append(res, pos)
		}
	}
	return res
}

func parseWsFullPosition(e *OKX, item map[string]interface{}) *banexg.Position {
	if item == nil {
		return nil
	}
	posVal := parseFloat(getMapString(item, "pos"))
	entry := parseFloat(getMapString(item, "avgPx"))
	if posVal == 0 && entry == 0 {
		return nil
	}
	side := strings.ToLower(getMapString(item, "posSide"))
	if side != banexg.PosSideLong && side != banexg.PosSideShort {
		if posVal > 0 {
			side = banexg.PosSideLong
		} else if posVal < 0 {
			side = banexg.PosSideShort
		}
	}
	leverage, _ := strconv.Atoi(getMapString(item, "lever"))
	liqPx := parseFloat(getMapString(item, "liqPx"))
	markPx := parseFloat(getMapString(item, "markPx"))
	margin := parseFloat(getMapString(item, "margin"))
	mgnRatio := parseFloat(getMapString(item, "mgnRatio"))
	upl := parseFloat(getMapString(item, "upl"))
	ts := parseInt(getMapString(item, "uTime"))
	if ts == 0 {
		ts = parseInt(getMapString(item, "cTime"))
	}
	instId := getMapString(item, "instId")
	instType := getMapString(item, "instType")
	marketType := parseMarketType(instType, "")
	market := getMarketByIDAny(e, instId, marketType)
	symbol := instId
	contractSize := 0.0
	if market != nil {
		symbol = market.Symbol
		contractSize = market.ContractSize
	}
	notional := 0.0
	if entry > 0 && contractSize > 0 {
		notional = contractCost(market, entry, contractsToCoins(market, math.Abs(posVal)))
	}
	return &banexg.Position{
		ID:               getMapString(item, "posId"),
		Symbol:           symbol,
		TimeStamp:        ts,
		Isolated:         strings.ToLower(getMapString(item, "mgnMode")) == banexg.MarginIsolated,
		Side:             side,
		Contracts:        math.Abs(posVal),
		ContractSize:     contractSize,
		EntryPrice:       entry,
		MarkPrice:        markPx,
		Notional:         notional,
		Leverage:         leverage,
		Collateral:       margin,
		UnrealizedPnl:    upl,
		LiquidationPrice: liqPx,
		MarginMode:       strings.ToLower(getMapString(item, "mgnMode")),
		MarginRatio:      mgnRatio,
		Info:             item,
	}
}

// parseWsPositions parses positions from the 'balance_and_position' channel
// which provides limited position data (missing lever, liqPx, markPx, margin, mgnRatio, upl).
func parseWsPositions(e *OKX, items []map[string]interface{}) []*banexg.Position {
	if len(items) == 0 {
		return nil
	}
	var arr []Position
	if err := utils.DecodeStructMap(items, &arr, "json"); err != nil {
		log.Error("ws positions decode fail", zap.Error(err))
		return nil
	}
	res := make([]*banexg.Position, 0, len(arr))
	for i := range arr {
		pos := parsePosition(e, &arr[i], items[i])
		if pos != nil {
			res = append(res, pos)
		}
	}
	return res
}

// dedupWsFill drops repeated pushes of the same fill (keyed by instId+tradeId only, so a later cancel
// push repeating the last fillSz/tradeId is never counted twice). The first done-state push of an
// already seen fill is still forwarded, with the fill amount zeroed, so order completion is not lost.
func (e *OKX) dedupWsFill(item map[string]interface{}, trade *banexg.MyTrade) bool {
	instId := getMapString(item, "instId")
	isNew := trade.ID == "" || e.wsFillSeen.add(instId+"|"+trade.ID)
	if !banexg.IsOrderDone(trade.State) {
		return isNew
	}
	newState := e.wsFillSeen.add(instId + "|" + trade.Order + "|state|" + trade.State)
	if isNew {
		return true
	}
	if !newState {
		return false
	}
	trade.Amount, trade.Cost, trade.Fee = 0, 0, nil
	return true
}

func (e *OKX) handleWsOrders(client *banexg.WsClient, msg map[string]interface{}, arg map[string]interface{}) {
	items := getMapSlice(msg, "data")
	if len(items) == 0 {
		return
	}
	instType := getMapString(arg, "instType")
	chanKey := client.Prefix("mytrades")
	for _, item := range items {
		trade := parseWsMyTrade(e, item, instType)
		if trade == nil {
			continue
		}
		if !e.dedupWsFill(item, trade) {
			continue
		}
		subKey := buildWsKeyWithType("orders", instType, "")
		if trade.Info != nil {
			if ordInstType := getMapString(trade.Info, "instType"); ordInstType != "" {
				instType = ordInstType
				subKey = buildWsKeyWithType("orders", instType, "")
			}
			if instId := getMapString(trade.Info, "instId"); instId != "" {
				subKey = buildWsKeyWithType("orders", instType, instId)
			}
		}
		client.SetSubsKeyStamp(subKey, bntp.UTCStamp())
		banexg.WriteOutChan(e.Exchange, chanKey, trade, true)
	}
}

func (e *OKX) handleWsAlgoOrders(client *banexg.WsClient, msg map[string]interface{}, arg map[string]interface{}) {
	items := getMapSlice(msg, "data")
	if len(items) == 0 {
		return
	}
	instType := getMapString(arg, "instType")
	// Use the stored channel key from WatchMyTrades to ensure algo orders
	// (business endpoint) write to the same channel as regular orders (private endpoint)
	chanKey := e.WsMyTradesChanKey
	if chanKey == "" {
		// Fallback to client prefix if WatchMyTrades hasn't been called
		chanKey = client.Prefix("mytrades")
	}
	for _, item := range items {
		trade := parseWsAlgoOrder(e, item, instType)
		if trade == nil {
			continue
		}
		subKey := buildWsKeyWithType(WsChanOrdersAlgo, instType, "")
		if trade.Info != nil {
			if ordInstType := getMapString(trade.Info, "instType"); ordInstType != "" {
				instType = ordInstType
				subKey = buildWsKeyWithType(WsChanOrdersAlgo, instType, "")
			}
			if instId := getMapString(trade.Info, "instId"); instId != "" {
				subKey = buildWsKeyWithType(WsChanOrdersAlgo, instType, instId)
			}
		}
		client.SetSubsKeyStamp(subKey, bntp.UTCStamp())
		banexg.WriteOutChan(e.Exchange, chanKey, trade, true)
	}
}

func parseWsMyTrade(e *OKX, item map[string]interface{}, instType string) *banexg.MyTrade {
	if item == nil {
		return nil
	}
	var ord WsOrder
	if err := utils.DecodeStructMap(item, &ord, "json"); err != nil {
		log.Error("ws order decode fail", zap.Error(err))
		return nil
	}
	if ord.InstType == "" {
		ord.InstType = instType
	}
	fillSz := parseFloat(ord.FillSz)
	state := mapOrderStatus(ord.State)
	// Report orders with fills OR orders that are done (cancelled/rejected) with no fills
	// to ensure banbot can track order cancellations
	if fillSz == 0 && !banexg.IsOrderDone(state) {
		return nil
	}
	price := parseFloat(ord.FillPx)
	if price == 0 {
		price = parseFloat(ord.AvgPx)
	}
	// For cancelled orders with no fill, use order price
	if price == 0 {
		price = parseFloat(ord.Px)
	}
	marketType := parseMarketType(ord.InstType, "")
	symbol := ord.InstId
	market := getMarketByIDAny(e, ord.InstId, marketType)
	// For cancelled orders with no fill, use order size (Sz) as amount
	if fillSz == 0 && banexg.IsOrderDone(state) {
		fillSz = parseFloat(ord.Sz)
	}
	if market != nil {
		symbol = market.Symbol
		// For contract markets, convert contracts to coins
		if scaledByCtVal(market) {
			fillSz = fillSz * market.ContractSize
		}
	} else if marketType != "" {
		symbol = e.SafeSymbol(ord.InstId, "", marketType)
		if symbol == "" {
			symbol = ord.InstId
		}
	}
	feeCost := parseFloat(ord.FillFee)
	feeCcy := ord.FillFeeCcy
	if feeCost == 0 {
		feeCost = parseFloat(ord.Fee)
		feeCcy = ord.FeeCcy
	}
	var fee *banexg.Fee
	if feeCost != 0 || feeCcy != "" {
		fee = &banexg.Fee{Currency: feeCcy, Cost: feeCost}
	}
	orderType, _, _ := mapOrderType(ord.OrdType)
	ts := parseInt(ord.FillTime)
	if ts == 0 {
		ts = parseInt(ord.UTime)
	}
	accFillSz := parseFloat(ord.AccFillSz)
	// For contract markets, convert contracts to coins
	if scaledByCtVal(market) {
		accFillSz = accFillSz * market.ContractSize
	}
	// For triggered algo orders, prefer AlgoClOrdId over ClOrdId
	clientID := ord.ClOrdId
	if ord.AlgoClOrdId != "" {
		clientID = ord.AlgoClOrdId
	}
	trade := &banexg.MyTrade{
		Trade: banexg.Trade{
			ID:        ord.TradeId,
			Symbol:    symbol,
			Side:      strings.ToLower(ord.Side),
			Type:      orderType,
			Amount:    fillSz,
			Price:     price,
			Cost:      contractCost(market, price, fillSz),
			Order:     ord.OrdId,
			Timestamp: ts,
			Fee:       fee,
			Info:      item,
		},
		Filled:     accFillSz,
		ClientID:   clientID,
		AlgoId:     ord.AlgoId,
		Average:    parseFloat(ord.AvgPx),
		State:      state,
		PosSide:    strings.ToLower(ord.PosSide),
		ReduceOnly: parseBoolString(ord.ReduceOnly),
		Info:       item,
	}
	return trade
}

func parseWsAlgoOrder(e *OKX, item map[string]interface{}, instType string) *banexg.MyTrade {
	if item == nil {
		return nil
	}
	var ord WsAlgoOrder
	if err := utils.DecodeStructMap(item, &ord, "json"); err != nil {
		log.Error("ws algo order decode fail", zap.Error(err))
		return nil
	}
	if ord.InstType == "" {
		ord.InstType = instType
	}
	// Map algo order status
	state := mapAlgoOrderStatus(ord.State)
	marketType := parseMarketType(ord.InstType, "")
	symbol := ord.InstId
	market := getMarketByIDAny(e, ord.InstId, marketType)
	if market != nil {
		symbol = market.Symbol
	} else if marketType != "" {
		symbol = e.SafeSymbol(ord.InstId, "", marketType)
		if symbol == "" {
			symbol = ord.InstId
		}
	}
	// Parse amounts - actualSz is executed size, sz is order size
	actualSz := parseFloat(ord.ActualSz)
	sz := parseFloat(ord.Sz)
	// For contract markets, convert contracts to coins
	if scaledByCtVal(market) {
		actualSz = actualSz * market.ContractSize
		sz = sz * market.ContractSize
	}
	// Use sz for Amount when actualSz is 0 (order not yet triggered)
	amount := actualSz
	if amount == 0 {
		amount = sz
	}
	// Parse price - actualPx is the executed price
	price := parseFloat(ord.ActualPx)
	if price == 0 {
		price = parseFloat(ord.TriggerPx)
	}
	if price == 0 {
		price = parseFloat(ord.OrdPx)
	}
	// For trigger price, also try tp/sl prices
	if price == 0 {
		price = parseFloat(ord.TpTriggerPx)
	}
	if price == 0 {
		price = parseFloat(ord.SlTriggerPx)
	}
	ts := parseInt(ord.TriggerTime)
	if ts == 0 {
		ts = parseInt(ord.UTime)
	}
	if ts == 0 {
		ts = parseInt(ord.CTime)
	}
	// Prefer AlgoClOrdId for client ID
	clientID := ord.AlgoClOrdId
	if clientID == "" {
		clientID = ord.ClOrdId
	}
	// Determine order type from ordType (conditional/trigger/oco/move_order_stop/twap)
	orderType := ord.OrdType
	trade := &banexg.MyTrade{
		Trade: banexg.Trade{
			ID:        ord.AlgoId, // Use algoId as trade ID for algo orders
			Symbol:    symbol,
			Side:      strings.ToLower(ord.Side),
			Type:      orderType,
			Amount:    amount,
			Price:     price,
			Cost:      price * amount,
			Order:     ord.AlgoId,
			Timestamp: ts,
			Info:      item,
		},
		Filled:     actualSz,
		ClientID:   clientID,
		Average:    price,
		State:      state,
		PosSide:    strings.ToLower(ord.PosSide),
		ReduceOnly: parseBoolString(ord.ReduceOnly),
		Info:       item,
	}
	return trade
}

// timeFrameFromBar maps an OKX bar (1H, 1Dutc) back to the banexg timeframe (1h, 1d).
func (e *OKX) timeFrameFromBar(bar string) string {
	for tf, b := range e.TimeFrames {
		if b == bar {
			return tf
		}
	}
	return bar
}

func okxCandleChannel(timeframe string) string {
	return "candle" + timeframe
}

func parseWsCandleItem(item map[string]interface{}, contract bool) *banexg.Kline {
	if item == nil {
		return nil
	}
	stamp := parseInt(getMapString(item, "0"))
	open := parseFloat(getMapString(item, "1"))
	high := parseFloat(getMapString(item, "2"))
	low := parseFloat(getMapString(item, "3"))
	closeP := parseFloat(getMapString(item, "4"))
	vol := parseFloat(getMapString(item, "5"))
	if v6 := getMapString(item, "6"); contract && v6 != "" {
		vol = parseFloat(v6) // contracts count -> base volume
	}
	info := 0.0
	if val := getMapString(item, "7"); val != "" {
		info = parseFloat(val)
	} else if val := getMapString(item, "6"); val != "" {
		info = parseFloat(val)
	}
	return &banexg.Kline{
		Time:   stamp,
		Open:   open,
		High:   high,
		Low:    low,
		Close:  closeP,
		Volume: vol,
		Quote:  info,
	}
}

func parseWsMarkPriceItem(e *OKX, item map[string]interface{}) (string, float64, string, string) {
	if item == nil {
		return "", 0, "", ""
	}
	instId := getMapString(item, "instId")
	if instId == "" {
		return "", 0, "", ""
	}
	symbol := instId
	marketType := ""
	if e != nil {
		if market := getMarketByIDAny(e, instId, ""); market != nil {
			symbol = market.Symbol
			marketType = market.Type
		}
	}
	if marketType == "" {
		instType := getMapString(item, "instType")
		marketType = parseMarketType(instType, "")
	}
	price := parseFloat(getMapString(item, "markPx"))
	return symbol, price, marketType, instId
}

func updateAccLeverages(acc *banexg.Account, positions []*banexg.Position) []*banexg.AccountConfig {
	if acc == nil || len(positions) == 0 {
		return nil
	}
	acc.LockLeverage.Lock()
	defer acc.LockLeverage.Unlock()
	updates := make([]*banexg.AccountConfig, 0)
	for _, pos := range positions {
		if pos == nil || pos.Symbol == "" || pos.Leverage <= 0 {
			continue
		}
		cur, ok := acc.Leverages[pos.Symbol]
		if !ok || cur != pos.Leverage {
			acc.Leverages[pos.Symbol] = pos.Leverage
			updates = append(updates, &banexg.AccountConfig{Symbol: pos.Symbol, Leverage: pos.Leverage})
		}
	}
	return updates
}

func buildWsKey(channel, instId string) string {
	if instId == "" {
		return channel
	}
	return channel + ":" + instId
}

func buildWsKeyWithType(channel, instType, instId string) string {
	if instType != "" && instId != "" {
		return channel + ":" + instType + ":" + instId
	}
	if instType != "" {
		return channel + ":" + instType
	}
	return buildWsKey(channel, instId)
}

func parseWsKey(key string) (string, string, string) {
	parts := strings.Split(key, ":")
	if len(parts) == 1 {
		return parts[0], "", ""
	}
	if len(parts) == 2 {
		if isWsInstType(parts[1]) {
			return parts[0], parts[1], ""
		}
		return parts[0], "", parts[1]
	}
	return parts[0], parts[1], strings.Join(parts[2:], ":")
}

func isWsInstType(val string) bool {
	switch strings.ToUpper(val) {
	case "SPOT", "MARGIN", "SWAP", "FUTURES", "OPTION":
		return true
	default:
		return false
	}
}

func parseBoolString(val string) bool {
	switch strings.ToLower(val) {
	case "true", "1", "yes":
		return true
	default:
		return false
	}
}

func getMapString(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	val, ok := m[key]
	if !ok {
		return ""
	}
	switch v := val.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(v, 10)
	case int:
		return strconv.Itoa(v)
	default:
		return fmt.Sprint(v)
	}
}

func getMapSlice(m map[string]interface{}, key string) []map[string]interface{} {
	val, ok := m[key]
	if !ok {
		return nil
	}
	raw, ok := val.([]interface{})
	if !ok {
		return nil
	}
	res := make([]map[string]interface{}, 0, len(raw))
	for _, it := range raw {
		if mp, ok := it.(map[string]interface{}); ok {
			res = append(res, mp)
		} else if arr, ok := it.([]interface{}); ok {
			m := make(map[string]interface{}, len(arr))
			for i, v := range arr {
				m[strconv.Itoa(i)] = v
			}
			res = append(res, m)
		}
	}
	return res
}

/*
makeCheckWsTimeout creates a goroutine that:
1. Periodically sends "ping" to all OKX WebSocket connections to keep them alive (OKX requires ping every <30s)
2. Checks for subscription timeout and resubscribes if needed
*/
func makeCheckWsTimeout(e *OKX) func() {
	pingData := []byte("ping")
	return func() {
		// OKX requires ping every <30s, we use 20s interval
		pingInterval := time.Second * 20
		for e.WaitWsCheck(pingInterval) {
			for _, client := range e.WSClientSnapshot() {
				conns, lock := client.LockConns()
				for _, conn := range conns {
					// Send raw "ping" string to keep connection alive
					if err := client.WriteRaw(conn, pingData); err != nil {
						log.Warn("send ping fail", zap.String("url", client.LogURL),
							zap.Int("conn", conn.GetID()), zap.Error(err))
					}
				}
				lock.Unlock()
			}
		}
	}
}
