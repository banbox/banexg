package binance

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	neturl "net/url"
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

func makeHandleWsMsg(e *Binance) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item.Event == "" && wsApiUserDataSubKey(client.MarketType) != "" {
			nested, err := unwrapUserDataEvent(item.Text)
			if err != nil {
				log.Warn("decode user data event fail", zap.Error(err))
				return
			}
			if nested != nil {
				item = nested
			}
		}
		if item.Event == "" {
			if item.ID != "" {
				// 任务结果返回
				err := banexg.CheckWsErrorWith(item.Object, func(status int, content string) *errs.Error {
					return mapBinanceError(nil, status, content)
				})
				if err != nil {
					log.Error("ws job fail", zap.String("job", item.ID), zap.Error(err))
				} else {
					log.Debug("ws job ok", zap.String("job", item.ID))
				}
			} else {
				log.Warn("no event ws msg", zap.String("msg", banexg.RedactLogText(item.Text)))
			}
			return
		}
		var msgList = item.List
		if !item.IsArray {
			msgList = []map[string]string{item.Object}
		}
		var msg = item.Object
		switch item.Event {
		case "depthUpdate":
			e.handleOrderBook(client, msg)
		case "trade":
			e.handleTrade(client, msg)
		case "aggTrade":
			e.handleTrade(client, msg)
		case "kline":
			e.handleOHLCV(client, msg)
		case "markPrice_kline":
			e.handleOHLCV(client, msg)
		case "indexPrice_kline":
			e.handleOHLCV(client, msg)
		case "markPriceUpdate":
			// linear/inverse
			e.handleMarkPrices(client, msgList, item.IsArray)
		case "markPrice":
			// option
			e.handleMarkPrices(client, msgList, item.IsArray)
		case "24hrTicker":
			//spot/linear/inverse/option
			e.handleTickers(client, msgList)
		case "24hrMiniTicker":
			//spot/linear/inverse
			e.handleTickers(client, msgList)
		case "bookTicker":
			e.handleTickers(client, msgList)
		case "openInterest":
			// option 合约持仓量
			break
		case "outboundAccountPosition":
			e.handleBalance(client, msg)
		case "balanceUpdate":
			e.handleBalance(client, msg)
		case "ACCOUNT_UPDATE":
			e.handleAccountUpdate(client, msg)
		case "executionReport":
			e.handleOrderUpdate(client, msg)
		case "ORDER_TRADE_UPDATE":
			e.handleOrderUpdate(client, msg)
		case "ALGO_UPDATE":
			e.handleAlgoOrderUpdate(client, msg)
		case "ACCOUNT_CONFIG_UPDATE":
			e.handleAccountConfigUpdate(client, msg)
		case "TRADE_LITE":
		case "serverShutdown":
			// the server closes the connection right after; the client reconnects and re-subscribes on its own
			log.Info("ws server shutdown notice", zap.String("url", client.LogURL))
		case "eventStreamTerminated":
			// spot: the WebSocket API ended the subscription, sign a new one
			if wsApiUserDataSubKey(client.MarketType) != "" {
				if err := e.writeUserDataSub(client, 0, false); err != nil {
					log.Error("renew user data stream fail", zap.String("url", client.LogURL), zap.Error(err))
				}
			}
		case "marginLevelChange", "liabilityChange":
			// margin risk events, not mapped to a unified type
		default:
			log.Warn("unhandle ws msg", zap.String("msg", banexg.RedactLogText(item.Text)))
		}
	}
}

func makeHandleWsReCon(e *Binance) banexg.FuncOnWsReCon {
	return func(client *banexg.WsClient, connID int) *errs.Error {
		if subKey := wsApiUserDataSubKey(client.MarketType); subKey != "" && client.HasSubKeyPrefix(subKey) {
			return e.writeUserDataSub(client, connID, true)
		}
		subParams := client.GetSubKeys(connID)
		if len(subParams) == 0 {
			return nil
		}
		zapFields := []zap.Field{zap.String("url", client.LogURL), zap.Int("id", connID),
			zap.Int("job", len(subParams))}
		log.Info("re-subscribe ws", zapFields...)
		err := e.writeWSMsg(client, connID, true, subParams, nil, nil, true)
		if err != nil {
			return err
		}
		log.Info("re-subscribe ok", zapFields...)
		return nil
	}
}

type AuthRes struct {
	ListenKey string `json:"listenKey"`
}

// spot listenKey REST endpoints were retired on 2026-02-20; spot subscribes with a signed WebSocket API request
const spotUserDataSubKey = "userDataStream.subscribe.signature"

// wsApiUserDataSubKey returns the WebSocket API subscribe method for markets whose
// user data stream lives on the WebSocket API, or "" for listenKey based markets.
func wsApiUserDataSubKey(marketType string) string {
	if marketType == banexg.MarketSpot {
		return spotUserDataSubKey
	}
	return ""
}

// listenKeyMethods returns the create and keep-alive routes of listenKey based markets
func listenKeyMethods(marketType string) (string, string) {
	switch marketType {
	case banexg.MarketLinear:
		return MethodFapiPrivatePostListenKey, MethodFapiPrivatePutListenKey
	case banexg.MarketInverse:
		return MethodDapiPrivatePostListenKey, MethodDapiPrivatePutListenKey
	case banexg.MarketMargin:
		// cross and isolated margin share this stream; the v1 listenKey/listenToken routes fail with -3086 for migrated accounts
		return MethodSapiV2PostMarginListenKey, MethodSapiV2PutMarginListenKey
	}
	return MethodEapiPrivatePostListenKey, MethodEapiPrivatePutListenKey
}

type userDataEventEnvelope struct {
	Event json.RawMessage `json:"event"`
}

func unwrapUserDataEvent(content string) (*banexg.WsMsg, error) {
	var envelope userDataEventEnvelope
	if err := utils.UnmarshalString(content, &envelope, utils.JsonNumDefault); err != nil {
		return nil, err
	}
	if len(envelope.Event) == 0 || string(envelope.Event) == "null" {
		return nil, nil
	}
	msg, wsErr := banexg.NewWsMsg(string(envelope.Event))
	if wsErr != nil {
		return nil, wsErr
	}
	return msg, nil
}

func spotUserDataRequest(id int, creds *banexg.Credential, timestamp, recvWindow int64) (map[string]interface{}, *errs.Error) {
	params := map[string]interface{}{"apiKey": creds.ApiKey, "timestamp": timestamp}
	// the signed payload is the params sorted by name
	payload := "apiKey=" + neturl.QueryEscape(creds.ApiKey)
	if recvWindow > 0 {
		params["recvWindow"] = recvWindow
		payload += "&recvWindow=" + strconv.FormatInt(recvWindow, 10)
	}
	payload += "&timestamp=" + strconv.FormatInt(timestamp, 10)
	sign, err := signBinance(creds.Secret, payload)
	if err != nil {
		return nil, err
	}
	// RSA/Ed25519 signatures come url-encoded for REST; JSON needs the raw base64
	if raw, err_ := neturl.QueryUnescape(sign); err_ == nil {
		sign = raw
	}
	params["signature"] = sign
	return map[string]interface{}{"id": id, "method": spotUserDataSubKey, "params": params}, nil
}

func (e *Binance) postListenKey(acc *banexg.Account, params map[string]interface{}) *errs.Error {
	zeroVal := int64(0)
	args := utils.SafeParams(params)
	marketType, _ := e.GetArgsMarketType(args, "")
	lastTimeKey := marketType + "lastAuthTime"
	authField := marketType + MidListenKey
	lastAuthTime := utils.GetMapVal(acc.Data, lastTimeKey, zeroVal)
	listenKey := utils.GetMapVal(acc.Data, authField, "")
	authRefreshSecs := utils.GetMapVal(e.Options, OptAuthRefreshSecs, 1200)
	refreshDuration := int64(authRefreshSecs * 1000)
	curTime := e.MilliSeconds()
	if marketType == banexg.MarketSpot || listenKey != "" && curTime-lastAuthTime <= refreshDuration {
		// spot needs no listenKey: it signs the subscribe request itself
		return nil
	}
	method, _ := listenKeyMethods(marketType)
	rsp := e.RequestApiRetry(context.Background(), method, args, 1)
	if rsp.Error != nil {
		return rsp.Error
	}
	var res = AuthRes{}
	err2 := utils.UnmarshalString(rsp.Content, &res, utils.JsonNumDefault)
	if err2 != nil {
		return errs.New(errs.CodeUnmarshalFail, err2)
	}
	listenKey = res.ListenKey
	if listenKey == "" {
		return errs.NewMsg(errs.CodeUnmarshalFail, "listenKey missing in response")
	}
	acc.LockData.Lock()
	acc.Data[lastTimeKey] = curTime
	acc.Data[authField] = listenKey
	acc.LockData.Unlock()
	refreshParams := utils.SafeParams(params)
	delete(refreshParams, banexg.ParamContext)
	refreshAfter := time.Duration(authRefreshSecs) * time.Second
	time.AfterFunc(refreshAfter, func() {
		e.keepAliveListenKey(acc, refreshParams)
	})
	return nil
}

func (e *Binance) keepAliveListenKey(acc *banexg.Account, params map[string]interface{}) {
	e.keepAliveListenKeyRetry(acc, params, 0)
}

func (e *Binance) keepAliveListenKeyRetry(acc *banexg.Account, params map[string]interface{}, attempt int) {
	params = utils.SafeParams(params)
	delete(params, banexg.ParamContext)
	args := utils.SafeParams(params)
	marketType, _ := e.GetArgsMarketType(args, "")
	if wsApiUserDataSubKey(marketType) != "" {
		return
	}
	lastTimeKey := marketType + "lastAuthTime"
	authField := marketType + MidListenKey
	acc.LockData.Lock()
	listenKey := utils.GetMapVal(acc.Data, authField, "")
	acc.LockData.Unlock()
	if listenKey == "" {
		if err := e.postListenKey(acc, params); err != nil {
			log.Error("post new listenKey fail", zap.Error(err))
			e.scheduleListenKeyRetry(acc, params, attempt)
		}
		return
	}
	_, method := listenKeyMethods(marketType)
	if marketType == banexg.MarketMargin {
		args[MidListenKey] = listenKey
	}
	rsp := e.RequestApiRetry(context.Background(), method, args, 1)
	if rsp.Error != nil {
		if rsp.Error.Code == errs.CodeStreamExpired || rsp.Error.Code == errs.CodeExchangeError {
			acc.LockData.Lock()
			if utils.GetMapVal(acc.Data, authField, "") == listenKey {
				delete(acc.Data, authField)
				delete(acc.Data, lastTimeKey)
			}
			acc.LockData.Unlock()
			e.closeUserDataClient(acc, marketType, listenKey)
			err := e.postListenKey(acc, params)
			if err != nil {
				log.Error("post new listenKey fail", zap.Error(err))
				e.scheduleListenKeyRetry(acc, params, attempt)
			}
			return
		}
		log.Error("refresh listenKey fail", zap.Error(rsp.Error))
		e.scheduleListenKeyRetry(acc, params, attempt)
		return
	}
	acc.LockData.Lock()
	acc.Data[lastTimeKey] = e.MilliSeconds()
	acc.LockData.Unlock()
	authRefreshSecs := utils.GetMapVal(e.Options, OptAuthRefreshSecs, 1200)
	refreshDuration := time.Duration(authRefreshSecs) * time.Second
	time.AfterFunc(refreshDuration, func() {
		e.keepAliveListenKey(acc, params)
	})
}

func (e *Binance) scheduleListenKeyRetry(acc *banexg.Account, params map[string]interface{}, attempt int) {
	time.AfterFunc(listenKeyRetryDelay(attempt), func() {
		e.keepAliveListenKeyRetry(acc, params, attempt+1)
	})
}

func listenKeyRetryDelay(attempt int) time.Duration {
	delays := [...]time.Duration{3 * time.Second, 6 * time.Second, 12 * time.Second, 30 * time.Second}
	return delays[min(attempt, len(delays)-1)]
}

func (e *Binance) closeUserDataClient(acc *banexg.Account, marketType, listenKey string) {
	clientKey := acc.Name + "@" + e.userDataWsURL(marketType, listenKey)
	client, ok := e.FindWSClient(clientKey)
	if !ok {
		return
	}
	conns, lock := client.LockConns()
	connList := utils.ValsOfMap(conns)
	lock.Unlock()
	for _, conn := range connList {
		_ = conn.Close()
	}
	log.Warn("renew listenKey fail, close ws client", zap.String("account", acc.Name),
		zap.String("url", client.LogURL))
}

func (e *Binance) getAuthClient(params map[string]interface{}) (string, *banexg.WsClient, *errs.Error) {
	ctxParams := utils.SafeParams(params)
	ctx := banexg.ContextFromParams(ctxParams)
	_, err := e.LoadMarkets(false, params)
	if err != nil {
		return "", nil, err
	}
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return "", nil, err
	}
	err = e.postListenKey(acc, params)
	if err != nil {
		return "", nil, err
	}
	args := utils.SafeParams(params)
	marketType, _ := e.GetArgsMarketType(args, "")
	acc.LockData.Lock()
	listenKey := utils.GetMapVal(acc.Data, marketType+MidListenKey, "")
	acc.LockData.Unlock()
	wsUrl := e.userDataWsURL(marketType, listenKey)
	subKey := wsApiUserDataSubKey(marketType)
	client, err := e.GetClientContext(ctx, wsUrl, marketType, acc.Name)
	if err == nil && subKey != "" && !client.HasSubKeyPrefix(subKey) {
		err = e.writeUserDataSub(client, 0, false)
	}
	return listenKey, client, err
}

func (e *Binance) userDataWsURL(marketType, listenKey string) string {
	switch marketType {
	case banexg.MarketLinear:
		return linearUserDataWsURL(e.GetHost(marketType), listenKey)
	case banexg.MarketSpot:
		return e.GetHost(WssApi)
	case banexg.MarketMargin, banexg.MarketOption:
		// margin and option streams are served on the private route of the USD-M stream host
		return linearPrivateWsHost(e.GetHost(banexg.MarketOption)) + "/" + listenKey
	}
	return e.GetHost(marketType) + "/" + listenKey
}

// writeUserDataSub subscribes the spot user data stream on its WebSocket API client
func (e *Binance) writeUserDataSub(client *banexg.WsClient, connID int, recovery bool) *errs.Error {
	acc, err := e.GetAccount(client.AccName)
	if err != nil {
		return err
	}
	conn, err := client.AddSubs(connID, []string{wsApiUserDataSubKey(client.MarketType)})
	if err != nil {
		return err
	}
	if acc.Creds == nil {
		return errs.NewMsg(errs.CodeCredsRequired, "credentials are required for spot user data stream")
	}
	req, err := spotUserDataRequest(e.nextId(client), acc.Creds, e.Nonce(), int64(e.RecvWindow))
	if err != nil {
		return err
	}
	if recovery {
		return client.WriteRecovery(conn, req, nil)
	}
	return client.Write(conn, req, nil)
}

func (e *Binance) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	_, client, err := e.getAuthClient(params)
	if err != nil {
		return nil, err
	}
	balances, err := e.FetchBalance(params)
	if err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(client.AccName)
	if err != nil {
		return nil, err
	}
	acc.LockBalance.Lock()
	acc.MarBalances[client.MarketType] = balances
	acc.LockBalance.Unlock()
	args := utils.SafeParams(params)
	chanKey := client.Prefix("balance")
	create := func(cap int) chan *banexg.Balances { return make(chan *banexg.Balances, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, "account")
	out <- balances
	return out, nil
}

func (e *Binance) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	_, client, err := e.getAuthClient(params)
	if err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(client.AccName)
	if err != nil {
		return nil, err
	}
	positions, err := e.FetchPositions(nil, params)
	if err != nil {
		return nil, err
	}
	acc.LockPos.Lock()
	acc.MarPositions[client.MarketType] = positions
	acc.LockPos.Unlock()
	args := utils.SafeParams(params)
	chanKey := client.Prefix("positions")
	create := func(cap int) chan []*banexg.Position { return make(chan []*banexg.Position, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, "account")
	out <- positions
	return out, nil
}

/*
WatchOHLCVs
watches historical candlestick data containing the open, high, low, and close price, and the volume of a market
:param map[string]string jobs: array of arrays containing unified symbols and timeframes to fetch OHLCV data for, example {{'BTC/USDT': '1m'}, {'LTC/USDT': '5m'}}
:param dict [params]: extra parameters specific to the exchange API endpoint
:returns int[][]: A list of candles ordered, open, high, low, close, volume
*/
func (e *Binance) WatchOHLCVs(jobs [][2]string, params map[string]interface{}) (chan *banexg.PairTFKline, *errs.Error) {
	chanKey, symbols, args, err := e.prepareOHLCVSub(true, jobs, params)
	if err != nil {
		return nil, err
	}

	create := func(cap int) chan *banexg.PairTFKline { return make(chan *banexg.PairTFKline, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, symbols...)
	e.DumpWS("WatchOHLCVs", jobs)
	return out, nil
}

func (e *Binance) UnWatchOHLCVs(jobs [][2]string, params map[string]interface{}) *errs.Error {
	chanKey, symbols, _, err := e.prepareOHLCVSub(false, jobs, params)
	if err != nil {
		return err
	}
	e.DelWsChanRefs(chanKey, symbols...)
	return nil
}

func (e *Binance) WatchMarkPrices(symbols []string, params map[string]interface{}) (chan map[string]float64, *errs.Error) {
	chanKey, args, err := e.prepareMarkPrices(true, symbols, params)
	if err != nil {
		return nil, err
	}
	create := func(cap int) chan map[string]float64 { return make(chan map[string]float64, cap) }
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, "markPrice")
	e.DumpWS("WatchMarkPrices", symbols)
	return out, nil
}

func (e *Binance) UnWatchMarkPrices(symbols []string, params map[string]interface{}) *errs.Error {
	chanKey, _, err := e.prepareMarkPrices(false, symbols, params)
	if err != nil {
		return err
	}
	e.DelWsChanRefs(chanKey, "markPrice")
	return nil
}

func (e *Binance) prepareMarkPrices(isSub bool, symbols []string, params map[string]interface{}) (string, map[string]interface{}, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return "", nil, err
	}
	if !e.IsContract(marketType) && marketType != banexg.MarketOption {
		return "", nil, errs.NewMsg(errs.CodeUnsupportMarket, "WatchMarkPrices support linear/inverse/option, current: %s", marketType)
	}
	msgHash := marketType + "@markPrice"
	client, err := e.GetWsClient(marketType, msgHash)
	if err != nil {
		return "", nil, err
	}
	intv, err := markPriceSuffix(args)
	if err != nil {
		return "", nil, err
	}
	option := marketType == banexg.MarketOption
	if len(symbols) == 0 {
		if option {
			return "", nil, errs.NewMsg(errs.CodeParamRequired, "WatchMarkPrices requires symbols for options")
		}
		symbols = []string{"!markPrice@arr" + intv}
	}
	if option && intv != "" {
		return "", nil, errs.NewMsg(errs.CodeNotSupport, "option mark prices have a fixed push speed")
	}
	err = e.WriteWSMsg(client, 0, isSub, symbols, func(m *banexg.Market, _ int) string {
		if m.Option { // options push the whole chain of an underlying
			under, _ := m.Info.Get("underlying").(string)
			return strings.ToLower(under) + "@optionMarkPrice"
		}
		return m.LowercaseID + "@markPrice" + intv
	}, nil)
	if err != nil {
		return "", nil, err
	}
	chanKey := client.Prefix(msgHash)
	return chanKey, args, nil
}

func (e *Binance) handleMarkPrices(client *banexg.WsClient, msgList []map[string]string, isArray bool) {
	e.MarkPriceLock.Lock()
	data, ok := e.MarkPrices[client.MarketType]
	if !ok {
		data = map[string]float64{}
		e.MarkPrices[client.MarketType] = data
	}
	var res = map[string]float64{}
	var marketId string
	for _, msg := range msgList {
		marketId, _ = utils.SafeMapVal(msg, "s", "")
		priceKey := "p"
		if client.MarketType == banexg.MarketOption {
			priceKey = "mp"
		}
		markPrice, _ := utils.SafeMapVal(msg, priceKey, float64(0))
		market := e.MarketByID(marketId, client.MarketType)
		if market.SymbolOrEmpty() == "" {
			continue
		}
		res[market.Symbol] = optDiv(markPrice, optUnit(market))
	}
	maps.Copy(data, res)
	e.MarkPriceLock.Unlock()
	marketId = strings.ToLower(marketId)
	var subsKey string
	if client.MarketType == banexg.MarketLinear {
		if isArray {
			// 仅U本位合约有全市场标记价格推送
			subsKey = "!markPrice@arr"
		} else {
			subsKey = marketId + "@markPrice"
		}
	} else if client.MarketType == banexg.MarketInverse {
		// 币本位合约，只取_隔开的第一个
		marketId = strings.Split(marketId, "_")[0]
		subsKey = marketId + "@markPrice"
	} else {
		// options are subscribed per underlying, e.g. BTC-... -> btcusdt@optionMarkPrice
		if market := e.MarketByID(strings.ToUpper(marketId), client.MarketType); market != nil {
			under, _ := market.Info.Get("underlying").(string)
			subsKey = strings.ToLower(under) + "@optionMarkPrice"
		}
	}
	client.SetSubsKeyStamp(subsKey, bntp.UTCStamp())
	chanKey := client.Prefix(client.MarketType + "@markPrice")
	banexg.WriteOutChan(e.Exchange, chanKey, res, true)
}

func (e *Binance) handleTrade(client *banexg.WsClient, msg map[string]string) {
	// event: aggTrade/trade
	event, _ := utils.SafeMapVal(msg, "e", "trade")
	var isAggTrade = event == "aggTrade"
	stream := event
	if client.MarketType == banexg.MarketOption && event == "trade" {
		stream = "optionTrade" // the option trade stream is subscribed by this name but pushes "trade" events
	}
	var chanKey = client.Prefix(client.MarketType + "@" + stream)
	marketId, _ := utils.SafeMapVal(msg, "s", "")
	var symbol = e.MarketByID(marketId, client.MarketType).SymbolOrEmpty()
	client.SetSubsKeyStamp(strings.ToLower(marketId)+"@"+stream, bntp.UTCStamp())
	var tradeId string
	if isAggTrade {
		tradeId, _ = utils.SafeMapVal(msg, "a", "")
	} else {
		tradeId, _ = utils.SafeMapVal(msg, "t", "")
	}
	maker, _ := utils.SafeMapVal(msg, "m", false)
	quality, _ := utils.SafeMapVal(msg, "q", float64(0))
	price, _ := utils.SafeMapVal(msg, "p", float64(0))
	tradeTime, _ := utils.SafeMapVal(msg, "T", int64(0))
	market := e.MarketByID(marketId, client.MarketType)
	unit := optUnit(market)
	quality, price = optQty(quality, unit), optDiv(price, unit)
	var trade = &banexg.Trade{
		ID:        tradeId,
		Symbol:    symbol,
		Amount:    quality,
		Price:     price,
		Cost:      banexg.FillCost(market, quality, price),
		Timestamp: tradeTime,
		Maker:     maker,
		Info:      banexg.InfoOf(utils.ToStdMap(msg)),
	}
	if maker {
		trade.Side = banexg.OdSideSell
	} else {
		trade.Side = banexg.OdSideBuy
	}
	banexg.WriteOutChan(e.Exchange, chanKey, trade, true)
}

type WsKline struct {
	OpenTime   int64  `json:"t"`
	CloseTime  int64  `json:"T"`
	Symbol     string `json:"s"`
	PairSymbol string `json:"ps"`
	TimeFrame  string `json:"i"`
	Open       string `json:"o"`
	Close      string `json:"c"`
	High       string `json:"h"`
	Low        string `json:"l"`
	Volume     string `json:"v"`
	Quote      string `json:"q"`
	BuyVolume  string `json:"V"`
	BuyQuote   string `json:"Q"` // declared so that "Q" never matches "q" (JSON keys match case-insensitively)
	TradeNum   int64  `json:"n"`
	LastId     int64  `json:"L"`
}

func (e *Binance) handleOHLCV(client *banexg.WsClient, msg map[string]string) {
	/*
		https://binance-docs.github.io/apidocs/futures/cn/#k-7
	*/
	event, _ := utils.SafeMapVal(msg, "e", "kline")
	switch event {
	case "indexPrice_kline":
		event = "indexPriceKline"
	case "markPrice_kline":
		event = "markPriceKline"
	}
	kText, err := utils.SafeMapVal(msg, "k", "")
	if err != nil {
		log.Error("invalid kline ws", zap.Error(err))
		return
	}
	var k = WsKline{}
	err = utils.UnmarshalString(kText, &k, utils.JsonNumDefault)
	if err != nil {
		log.Error("unmarshal ws kline fail", zap.String("k", kText), zap.Error(err))
		return
	}
	var chanKey = client.Prefix(client.MarketType + "@" + event)
	var marketId string
	if event == "indexPriceKline" {
		marketId, _ = utils.SafeMapVal(msg, "ps", "")
	} else if k.Symbol != "" {
		marketId = k.Symbol
	} else if k.PairSymbol != "" {
		marketId = k.PairSymbol
	}
	client.SetSubsKeyStamp(strings.ToLower(marketId)+"@"+event, bntp.UTCStamp())
	market := e.MarketByID(marketId, client.MarketType)
	o, _ := strconv.ParseFloat(k.Open, 64)
	c, _ := strconv.ParseFloat(k.Close, 64)
	h, _ := strconv.ParseFloat(k.High, 64)
	l, _ := strconv.ParseFloat(k.Low, 64)
	v, _ := strconv.ParseFloat(k.Volume, 64)
	quote, _ := strconv.ParseFloat(k.Quote, 64)
	buyVol, _ := strconv.ParseFloat(k.BuyVolume, 64)
	if market != nil && market.Inverse {
		// dstream: v/V count contracts, q/Q are base coin amounts
		buyQuote, _ := strconv.ParseFloat(k.BuyQuote, 64)
		v, quote, buyVol = quote, banexg.FillCost(market, v, 0), buyQuote
	}
	var kline = &banexg.PairTFKline{
		Symbol:    market.SymbolOrEmpty(),
		TimeFrame: k.TimeFrame,
		Kline: banexg.Kline{
			Time:   k.OpenTime,
			Open:   o,
			Close:  c,
			High:   h,
			Low:    l,
			Volume: v,
			// the same extra fields the REST klines carry
			Quote:     quote,
			BuyVolume: buyVol,
			TradeNum:  k.TradeNum,
		},
	}
	scaleOptionKlines(market, &kline.Kline)
	banexg.WriteOutChan(e.Exchange, chanKey, kline, true)
}

func (e *Binance) prepareOHLCVSub(isSub bool, jobs [][2]string, params map[string]interface{}) (string, []string, map[string]interface{}, *errs.Error) {
	if len(jobs) == 0 {
		return "", nil, nil, errs.NewMsg(errs.CodeParamRequired, "symbols is required")
	}
	var first string
	for _, it := range jobs {
		first = it[0]
		break
	}
	args, market, err := e.LoadArgsMarket(first, params)
	if err != nil {
		return "", nil, nil, err
	}
	name := utils.PopMapVal(args, ParamName, "kline")
	msgHash := market.Type + "@" + name
	client, err := e.GetWsClient(market.Type, msgHash)
	if err != nil {
		return "", nil, nil, err
	}

	symbols := make([]string, 0, len(jobs))
	for _, k := range jobs {
		symbols = append(symbols, k[0])
	}
	err = e.WriteWSMsg(client, 0, isSub, symbols, func(m *banexg.Market, i int) string {
		marketId := m.LowercaseID
		if name == "indexPriceKline" {
			marketId = strings.Replace(marketId, "_perp", "", -1)
		}
		tf := jobs[i][1]
		return fmt.Sprintf("%s@%s_%s", marketId, name, tf)
	}, nil)
	if err != nil {
		return "", nil, nil, err
	}
	chanKey := client.Prefix(msgHash)
	return chanKey, symbols, args, nil
}

func (e *Binance) handleTickers(client *banexg.WsClient, msgList []map[string]string) {

}

/*
handleBalance
处理现货余额变动更新消息
*/
func (e *Binance) handleBalance(client *banexg.WsClient, msg map[string]string) {
	event, _ := utils.SafeMapVal(msg, "e", "")
	acc, err := e.GetAccount(client.AccName)
	if err != nil {
		log.Error("account for ws not found", zap.String("name", client.AccName))
		return
	}
	acc.LockBalance.Lock()
	balances, ok := acc.MarBalances[client.MarketType]
	if !ok {
		balances = &banexg.Balances{
			Assets: map[string]*banexg.Asset{},
		}
		acc.MarBalances[client.MarketType] = balances
	}
	acc.LockBalance.Unlock()
	evtTime, _ := utils.SafeMapVal(msg, "E", int64(0))
	balances.TimeStamp = evtTime
	if event == "balanceUpdate" {
		// 现货：余额更新，提现充值划转触发
		currencyId, _ := utils.SafeMapVal(msg, "a", "")
		code := e.SafeCurrencyCode(currencyId)
		delta, _ := utils.SafeMapVal(msg, "d", float64(0))
		if asset, ok := balances.Assets[code]; ok {
			asset.Free += delta
		}
	} else if event == "outboundAccountPosition" {
		// 现货：余额变动
		text, _ := utils.SafeMapVal(msg, "B", "")
		items := make([]struct {
			Asset string `json:"a"`
			Free  string `json:"f"`
			Lock  string `json:"l"`
		}, 0)
		err := utils.UnmarshalString(text, &items, utils.JsonNumDefault)
		if err != nil {
			log.Error("unmarshal balance fail", zap.String("text", text), zap.Error(err))
			return
		}
		for _, item := range items {
			code := e.SafeCurrencyCode(item.Asset)
			asset, ok := balances.Assets[code]
			free, _ := strconv.ParseFloat(item.Free, 64)
			lock, _ := strconv.ParseFloat(item.Lock, 64)
			total := free + lock
			if ok {
				asset.Free = free
				asset.Used = lock
				asset.Total = total
			} else {
				asset = &banexg.Asset{Code: code, Free: free, Used: lock, Total: total}
				balances.Assets[code] = asset
			}
		}
	} else {
		log.Error("invalid balance update", zap.String("event", event))
	}
	chanKey := client.Prefix("balance")
	banexg.WriteOutChan(e.Exchange, chanKey, balances, true)
}

type ContractAsset struct {
	Asset         string `json:"a"`
	WalletBalance string `json:"wb"`
	CrossWallet   string `json:"cw"`
	BalanceChange string `json:"bc"`
}

type WSContractPosition struct {
	Symbol         string `json:"s"`
	PosAmount      string `json:"pa"`
	EntryPrice     string `json:"ep"`
	BreakEvenPrice string `json:"bep"`
	AccuRealized   string `json:"cr"`
	UnrealizedPnl  string `json:"up"`
	MarginType     string `json:"mt"`
	IsolatedWallet string `json:"iw"`
	PositionSide   string `json:"ps"`
}

/*
处理U本位合约，币本位合约，期权账户更新消息
*/
// wsPosKey keys one-way (net) positions by symbol only so a long/short flip replaces the entry.
func wsPosKey(symbol string, hedged bool, side string) string {
	if !hedged {
		side = banexg.PosSideBoth
	}
	return symbol + "#" + side
}

func (e *Binance) handleAccountUpdate(client *banexg.WsClient, msg map[string]string) {
	updBalance := false
	updPosition := false
	acc, err := e.GetAccount(client.AccName)
	if err != nil {
		log.Error("account for ws client not found", zap.String("name", client.AccName))
		return
	}
	acc.LockBalance.Lock()
	balances, ok := acc.MarBalances[client.MarketType]
	if !ok {
		balances = &banexg.Balances{
			Assets: map[string]*banexg.Asset{},
		}
		acc.MarBalances[client.MarketType] = balances
	}
	acc.LockBalance.Unlock()
	acc.LockPos.Lock()
	positions, ok := acc.MarPositions[client.MarketType]
	if !ok {
		positions = make([]*banexg.Position, 0)
		acc.MarPositions[client.MarketType] = positions
	}
	acc.LockPos.Unlock()
	posMap := make(map[string]*banexg.Position)
	for _, p := range positions {
		posMap[wsPosKey(p.Symbol, p.Hedged, p.Side)] = p
	}
	evtTime, _ := utils.SafeMapVal(msg, "E", int64(0))
	balances.TimeStamp = evtTime
	if client.MarketType != banexg.MarketOption {
		// linear/inverse
		text, _ := msg["a"]
		var Data = struct {
			Reason    string               `json:"m"`
			Balances  []ContractAsset      `json:"B"`
			Positions []WSContractPosition `json:"P"`
		}{}
		raw, err_ := utils.UnmarshalStringMap(text, &Data)
		if err_ != nil {
			log.Error("unmarshal account update fail", zap.Error(err_), zap.String("text", text))
			return
		}
		for _, item := range Data.Balances {
			code := e.SafeCurrencyCode(item.Asset)
			asset, ok := balances.Assets[code]
			// 收到币安wb/cw值完全相同，bc始终是0，只能检测到总资产数量，无法获知可用余额变化
			walletBalance, _ := strconv.ParseFloat(item.WalletBalance, 64)
			if ok {
				asset.Free = walletBalance
			} else {
				asset = &banexg.Asset{Code: code, Free: walletBalance}
				balances.Assets[code] = asset
			}
		}
		var posList struct {
			P []json.RawMessage `json:"P"`
		}
		_ = raw.Decode(&posList)
		for i, pos := range Data.Positions {
			symbol := e.MarketByID(pos.Symbol, client.MarketType).SymbolOrEmpty()
			if symbol == "" {
				continue
			}
			rawSide := strings.ToLower(pos.PositionSide)
			hedged := rawSide != banexg.PosSideBoth
			key := wsPosKey(symbol, hedged, rawSide)
			p, ok := posMap[key]
			if !ok {
				p = &banexg.Position{
					Info:       banexg.NewInfo(posList.P[i]),
					Symbol:     symbol,
					Hedged:     hedged,
					MarginMode: pos.MarginType,
				}
				posMap[key] = p
			}
			// same convention as REST: Side is long/short and Contracts is unsigned
			amt, _ := strconv.ParseFloat(pos.PosAmount, 64)
			p.Side = rawSide
			if !hedged {
				if amt > 0 {
					p.Side = banexg.PosSideLong
				} else if amt < 0 {
					p.Side = banexg.PosSideShort
				}
			}
			p.Contracts = math.Abs(amt)
			p.TimeStamp = evtTime
			p.EntryPrice, _ = strconv.ParseFloat(pos.EntryPrice, 64)
			p.UnrealizedPnl, _ = strconv.ParseFloat(pos.UnrealizedPnl, 64)
		}
		positions = make([]*banexg.Position, 0, len(posMap))
		for _, p := range posMap {
			if p.Contracts == 0 {
				continue
			}
			positions = append(positions, p)
		}
		acc.LockPos.Lock()
		acc.MarPositions[client.MarketType] = positions
		acc.LockPos.Unlock()
		updBalance = len(Data.Balances) > 0
		updPosition = len(Data.Positions) > 0
	} else {
		// TODO: support account update for option market
		return
	}
	if updBalance {
		banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), balances, true)
	}
	if updPosition {
		acc.LockPos.Lock()
		positions = acc.MarPositions[client.MarketType]
		acc.LockPos.Unlock()
		banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), positions, true)
	}
}
func (e *Binance) handleOrderUpdate(client *banexg.WsClient, msg map[string]string) {
	event, _ := utils.SafeMapVal(msg, "e", "")
	if event == "ORDER_TRADE_UPDATE" {
		objText, _ := utils.SafeMapVal(msg, "o", "")
		var obj = map[string]interface{}{}
		err := utils.UnmarshalString(objText, &obj, utils.JsonNumStr)
		if err != nil {
			log.Error("unmarshal ORDER_TRADE_UPDATE fail", zap.String("o", objText), zap.Error(err))
			return
		}
		msg = utils.MapValStr(obj)
	}
	trade := parseMyTrade(msg)
	e.linkAlgoOrder(client, &trade)
	market := e.MarketByID(trade.Symbol, client.MarketType)
	if market == nil {
		log.Error("no market found for my trade", zap.String("symbol", trade.Symbol))
		return
	}
	trade.Symbol = market.Symbol
	if unit := optUnit(market); unit != 1 { // contracts and premiums per contract, like the REST orders
		trade.Amount, trade.Filled = optQty(trade.Amount, unit), optQty(trade.Filled, unit)
		trade.Price, trade.Average = optDiv(trade.Price, unit), optDiv(trade.Average, unit)
	}
	if market.Inverse {
		trade.Cost = banexg.FillCost(market, trade.Amount, trade.Price) // the push has no quote amount for contracts
	}
	if trade.Fee != nil {
		trade.Fee.Currency = e.SafeCurrencyCode(trade.Fee.Currency)
	}

	banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), &trade, false)
}

func (e *Binance) handleAlgoOrderUpdate(client *banexg.WsClient, msg map[string]string) {
	objText, _ := utils.SafeMapVal(msg, "o", "")
	if objText == "" {
		objText, _ = utils.SafeMapVal(msg, "ao", "")
	}
	if objText == "" {
		return
	}
	var obj map[string]interface{}
	if err := utils.UnmarshalString(objText, &obj, utils.JsonNumStr); err != nil {
		log.Error("unmarshal ALGO_UPDATE fail", zap.String("o", objText), zap.Error(err))
		return
	}
	data := utils.MapValStr(obj)
	actualID, _ := utils.SafeMapVal(data, "ai", "")
	algoID, _ := utils.SafeMapVal(data, "aid", "")
	symbol, _ := utils.SafeMapVal(data, "s", "")
	if actualID == "" || algoID == "" || symbol == "" {
		return
	}
	e.algoOrderLock.Lock()
	if e.algoOrderIDs == nil {
		e.algoOrderIDs = make(map[string]string)
	}
	e.algoOrderIDs[algoOrderKey(client, symbol, actualID)] = algoID
	e.algoOrderLock.Unlock()
}

func (e *Binance) linkAlgoOrder(client *banexg.WsClient, trade *banexg.MyTrade) {
	if trade == nil || trade.Order == "" {
		return
	}
	key := algoOrderKey(client, trade.Symbol, trade.Order)
	e.algoOrderLock.Lock()
	trade.AlgoId = e.algoOrderIDs[key]
	if banexg.IsOrderDone(trade.State) {
		delete(e.algoOrderIDs, key)
	}
	e.algoOrderLock.Unlock()
}

func algoOrderKey(client *banexg.WsClient, symbol, orderID string) string {
	return client.AccName + "#" + client.MarketType + "#" + symbol + "#" + orderID
}

func (e *Binance) handleAccountConfigUpdate(client *banexg.WsClient, msg map[string]string) {
	acText, ok := msg["ac"]
	if !ok || acText == "" {
		return
	}
	var data = make(map[string]interface{})
	err_ := utils.UnmarshalString(acText, &data, utils.JsonNumAuto)
	if err_ != nil {
		log.Error("unmarshal AccountConfigUpdate fail", zap.String("ac", acText), zap.Error(err_))
		return
	}
	marketId := utils.GetMapVal(data, "s", "")
	leverage := int(utils.GetMapVal(data, "l", int64(0)))
	market := e.MarketByID(marketId, client.MarketType)
	if market == nil {
		log.Error("no market found for AccountConfigUpdate", zap.String("symbol", marketId))
		return
	}
	e.SetCurLeverage(client.AccName, market.Symbol, float64(leverage))
	item := &banexg.AccountConfig{Symbol: market.Symbol, Leverage: leverage}
	banexg.WriteOutChan(e.Exchange, client.Prefix("accConfig"), item, false)
}

// markPriceSuffix is the stream suffix of the mark price push rate: "@1s" for ParamInterval "1s" or a neutral
// banexg.ParamUpdateSpeed of at most 1000 ms, "" for the default 3s stream. Both keys are consumed.
func markPriceSuffix(args map[string]interface{}) (string, *errs.Error) {
	intv := utils.PopMapVal(args, ParamInterval, "")
	speed := utils.PopMapVal(args, banexg.ParamUpdateSpeed, 0)
	switch {
	case intv == "1s", intv == "" && speed > 0 && speed <= 1000:
		return "@1s", nil
	case intv == "":
		return "", nil
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "ParamInterval must be 1s or empty")
}
