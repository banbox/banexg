package bybit

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

const (
	wsPrivate = "private"
)

func makeHandleWsMsg(e *Bybit) banexg.FuncOnWsMsg {
	return func(client *banexg.WsClient, item *banexg.WsMsg) {
		if item == nil || client == nil {
			return
		}
		var base wsBaseMsg
		if err := utils.UnmarshalString(item.Text, &base, utils.JsonNumDefault); err != nil {
			log.Error("bybit ws msg unmarshal fail", zap.Error(err))
			return
		}
		if base.Op != "" {
			e.handleWsOp(client, &base)
			return
		}
		if base.Topic == "" {
			return
		}
		switch {
		case strings.HasPrefix(base.Topic, "orderbook."):
			e.handleWsOrderBook(client, &base)
		case strings.HasPrefix(base.Topic, "publicTrade."):
			e.handleWsTrades(client, &base)
		case strings.HasPrefix(base.Topic, "kline."):
			e.handleWsOHLCV(client, &base)
		case strings.HasPrefix(base.Topic, "tickers."):
			e.handleWsTickers(client, &base)
		case base.Topic == "wallet":
			e.handleWsWallet(client, &base)
		case strings.HasPrefix(base.Topic, "position"):
			e.handleWsPositions(client, &base)
		case strings.HasPrefix(base.Topic, "execution"):
			e.handleWsExecutions(client, &base)
		default:
			log.Debug("bybit ws unhandled topic", zap.String("topic", base.Topic))
		}
	}
}

func (e *Bybit) handleWsOp(client *banexg.WsClient, base *wsBaseMsg) {
	success, err := bybitWsOpSuccess(base)
	switch base.Op {
	case "pong", "ping", "auth": // the login answer is consumed by WsAuth.Ack
		return
	case "subscribe", "unsubscribe":
		if !success && err != nil {
			log.Warn("bybit ws subscribe error", zap.String("op", base.Op), zap.Error(err))
		}
		return
	default:
		if !success && err != nil {
			log.Warn("bybit ws op error", zap.String("op", base.Op), zap.Error(err))
		}
	}
}

func (e *Bybit) getWsPublicCategoryClient(args map[string]interface{}, symbols ...string) (string, *banexg.WsClient, *errs.Error) {
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return "", nil, err
	}
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return "", nil, err
	}
	// Bybit uses distinct public WS endpoints per category (spot/linear/inverse/option).
	// Mixed market types would result in ambiguous symbol IDs (e.g. spot BTCUSDT vs linear BTCUSDT)
	// and wrong subscriptions. Reject early to avoid silently returning data for a different market.
	for _, sym := range symbols {
		if sym == "" {
			continue
		}
		market, err := e.GetMarket(sym)
		if err != nil {
			return "", nil, err
		}
		if market != nil && market.Type != "" && marketType != "" && market.Type != marketType {
			return "", nil, errs.NewMsg(errs.CodeParamInvalid, "mixed market types for ws subscribe: %s type=%s want=%s", sym, market.Type, marketType)
		}
	}
	category, err := bybitCategoryFromType(marketType)
	if err != nil {
		return "", nil, err
	}
	client, err := e.getWsPublicClient(category, "")
	if err != nil {
		return "", nil, err
	}
	return category, client, nil
}

func (e *Bybit) getWsPublicClient(marketType, accName string) (*banexg.WsClient, *errs.Error) {
	var hostKey string
	switch marketType {
	case banexg.MarketSpot:
		hostKey = HostWsPublicSpot
	case banexg.MarketLinear:
		hostKey = HostWsPublicLinear
	case banexg.MarketInverse:
		hostKey = HostWsPublicInverse
	case banexg.MarketOption:
		hostKey = HostWsPublicOption
	default:
		return nil, errs.NewMsg(errs.CodeParamInvalid, "unsupported ws market: %s", marketType)
	}
	wsUrl := e.GetHost(hostKey)
	if wsUrl == "" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "ws host missing for %s", marketType)
	}
	return e.GetClient(wsUrl, marketType, accName)
}

func (e *Bybit) getWsPrivateClient(accName string) (*banexg.WsClient, *errs.Error) {
	wsUrl := e.GetHost(HostWsPrivate)
	if wsUrl == "" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "ws host missing for private")
	}
	return e.GetClient(wsUrl, wsPrivate, accName)
}

// getPrivateClient returns the private client of the account of params; its login starts with the first subscription.
func (e *Bybit) getPrivateClient(params map[string]interface{}) (*banexg.WsClient, *errs.Error) {
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	return e.getWsPrivateClient(acc.Name)
}

// wsLogin is WsAuth.Login.
func (e *Bybit) wsLogin(client *banexg.WsClient) (interface{}, *errs.Error) {
	_, creds, err := e.GetAccountCreds(client.AccName)
	if err != nil {
		return nil, err
	}
	expires := e.VenueMilliSeconds() + 10000
	sign, err2 := utils.Signature("GET/realtime"+strconv.FormatInt(expires, 10), creds.Secret, "hmac", "sha256", "hex")
	if err2 != nil {
		return nil, errs.New(errs.CodeSignFail, err2)
	}
	return map[string]interface{}{"op": "auth", "args": []interface{}{creds.ApiKey, expires, sign}}, nil
}

// wsLoginAck is WsAuth.Ack.
func wsLoginAck(_ *banexg.WsClient, m *banexg.WsMsg) (bool, bool, *errs.Error) {
	var base wsBaseMsg
	if utils.UnmarshalString(m.Text, &base, utils.JsonNumDefault) != nil || base.Op != "auth" {
		return false, false, nil
	}
	ok, err := bybitWsOpSuccess(&base)
	return true, ok, err
}

// wsSubMsgs is Exchange.WsSubMsgs: topics go out in batches the market type accepts.
func wsSubMsgs(client *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
	var reqs []interface{}
	for batch := range slices.Chunk(keys, bybitWsBatchSize(client.MarketType)) {
		reqs = append(reqs, map[string]interface{}{"op": method, "args": batch})
	}
	return reqs, nil
}

func (e *Bybit) writeWsTopics(client *banexg.WsClient, connID int, isSub bool, keys []string) *errs.Error {
	if isSub {
		return client.Subscribe(connID, keys, false)
	}
	return client.Unsubscribe(keys)
}

func bybitWsSymbolsFromJobs(jobs [][2]string) []string {
	symbols := make([]string, 0, len(jobs))
	for _, job := range jobs {
		symbols = append(symbols, job[0])
	}
	return symbols
}

func watchBybitWsPublicSymbols[T any](
	e *Bybit,
	args map[string]interface{},
	symbols []string,
	topicFn func(*Bybit, []string) ([]string, *errs.Error),
	chanPrefix string,
	dumpName string,
	refKeys []string,
	create func(int) chan T,
) (chan T, *errs.Error) {
	_, client, err := e.getWsPublicCategoryClient(args, symbols...)
	if err != nil {
		return nil, err
	}
	keys, err := topicFn(e, symbols)
	if err != nil {
		return nil, err
	}
	if err := e.writeWsTopics(client, 0, true, keys); err != nil {
		return nil, err
	}
	chanKey := client.Prefix(chanPrefix)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, refKeys...)
	e.DumpWS(dumpName, symbols)
	return out, nil
}

func (e *Bybit) unwatchWsPublicSymbols(
	args map[string]interface{},
	symbols []string,
	topicFn func(*Bybit, []string) ([]string, *errs.Error),
	chanPrefix string,
	refKeys []string,
) *errs.Error {
	_, client, err := e.getWsPublicCategoryClient(args, symbols...)
	if err != nil {
		return err
	}
	keys, err := topicFn(e, symbols)
	if err != nil {
		return err
	}
	// one topic may serve several symbols (option trades come per base coin): keep it while another symbol of the
	// channel still needs it
	chanKey := client.Prefix(chanPrefix)
	others := slices.DeleteFunc(e.WsChanRefKeys(chanKey), func(ref string) bool { return slices.Contains(refKeys, ref) })
	held, err := topicFn(e, others)
	if err != nil {
		return err
	}
	keys = slices.DeleteFunc(keys, func(key string) bool { return slices.Contains(held, key) })
	if err := e.writeWsTopics(client, 0, false, keys); err != nil {
		return err
	}
	e.DelWsChanRefs(chanKey, refKeys...)
	return nil
}

func watchBybitWsPublicJobs[T any](
	e *Bybit,
	args map[string]interface{},
	jobs [][2]string,
	topicFn func(*Bybit, [][2]string) ([]string, []string, *errs.Error),
	chanPrefix string,
	dumpName string,
	create func(int) chan T,
) (chan T, *errs.Error) {
	symbols := bybitWsSymbolsFromJobs(jobs)
	_, client, err := e.getWsPublicCategoryClient(args, symbols...)
	if err != nil {
		return nil, err
	}
	keys, refKeys, err := topicFn(e, jobs)
	if err != nil {
		return nil, err
	}
	if err := e.writeWsTopics(client, 0, true, keys); err != nil {
		return nil, err
	}
	chanKey := client.Prefix(chanPrefix)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, refKeys...)
	e.DumpWS(dumpName, jobs)
	return out, nil
}

func (e *Bybit) unwatchWsPublicJobs(
	args map[string]interface{},
	jobs [][2]string,
	topicFn func(*Bybit, [][2]string) ([]string, []string, *errs.Error),
	chanPrefix string,
) *errs.Error {
	symbols := bybitWsSymbolsFromJobs(jobs)
	_, client, err := e.getWsPublicCategoryClient(args, symbols...)
	if err != nil {
		return err
	}
	keys, refKeys, err := topicFn(e, jobs)
	if err != nil {
		return err
	}
	if err := e.writeWsTopics(client, 0, false, keys); err != nil {
		return err
	}
	chanKey := client.Prefix(chanPrefix)
	e.DelWsChanRefs(chanKey, refKeys...)
	return nil
}

func bybitWsPrivatePositionTopic(args map[string]interface{}, opName string) (string, *errs.Error) {
	topic := "position"
	if marketType := utils.GetMapVal(args, banexg.ParamMarket, ""); marketType != "" {
		// docs/bybit_v5/websocket/private/position.md:
		// Categorised topics: position.linear / position.inverse / position.option
		// Spot/margin positions are not supported.
		if cat, err := bybitCategoryFromType(marketType); err == nil {
			if cat == banexg.MarketSpot {
				return "", errs.NewMsg(errs.CodeUnsupportMarket, "%s supports linear/inverse/option only", opName)
			}
			topic = "position." + cat
		}
	}
	return topic, nil
}

func watchBybitWsPrivateTopic[T any](
	e *Bybit,
	args map[string]interface{},
	topic string,
	chanPrefix string,
	dumpName string,
	refKeys []string,
	dumpData interface{},
	create func(int) chan T,
) (*banexg.WsClient, chan T, *errs.Error) {
	client, err := e.getPrivateClient(args)
	if err != nil {
		return nil, nil, err
	}
	if err = e.writeWsTopics(client, 0, true, []string{topic}); err != nil {
		return nil, nil, err
	}
	if err = client.AuthWait(context.Background()); err != nil {
		return nil, nil, err
	}
	chanKey := client.Prefix(chanPrefix)
	out := banexg.GetWsOutChan(e.Exchange, chanKey, create, args)
	e.AddWsChanRefs(chanKey, refKeys...)
	e.DumpWS(dumpName, dumpData)
	return client, out, nil
}
