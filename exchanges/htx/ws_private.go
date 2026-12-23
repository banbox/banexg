package htx

import (
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

/*
HTX private websocket, one connection group per market type and credential account:
  - spot  wss://api.huobi.pro/ws/v2: {"action":"req","ch":"auth","params":{...}} then {"action":"sub","ch":"<channel>#<arg>#..."};
    channels trade.clearing#<symbol|*>#0 (fills with fee), accounts.update#2 (balance changes).
  - contracts wss://api.hbdm.com/ws/v5/notification: {"op":"auth",...} then {"op":"sub","topic":"orders|positions|account",
    "contract_code":"<code|*>"}; pushes {"op":"notify","topic":...,"data":...} carry the same objects as the V5 REST queries.
The login is the first message written to a connection and is sent again after every reconnect. Subscribing
before the server has accepted the login fails (code 2002, seen live), so banexg.WsAuth writes only the login
first and the ack then subscribes every recorded key of the connection.
Subscription keys are banexg.WsKey(channel, args...), turned into the wire form by privateMsgs.
*/

const (
	wsChanClearing = "trade.clearing"
	wsChanAccUpd   = "accounts.update"
	wsChanOrders   = "orders"
	wsChanPos      = "positions"
	wsChanAccount  = "account"
	wsAll          = "*"
	wsTsLayout     = "2006-01-02T15:04:05"
)

// wsAuthMsg builds the login of a private connection to wsURL. The signature covers
// "GET\n<host>\n<path>\n<sorted auth params>" like REST signing; the spot flavour uses signature version 2.1.
func wsAuthMsg(wsURL, apiKey, secret, ts string, spot bool) (map[string]interface{}, *errs.Error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return nil, errs.New(errs.CodeInvalidRequest, err)
	}
	params := authParams(apiKey, ts)
	if spot {
		params = map[string]interface{}{"accessKey": apiKey, "signatureMethod": "HmacSHA256", "signatureVersion": "2.1", "timestamp": ts}
	}
	sig, serr := signQuery(secret, "GET", u.Host, u.Path, sortedQuery(params))
	if serr != nil {
		return nil, serr
	}
	if !spot {
		params["Signature"] = sig
		params["op"], params["type"] = "auth", "api"
		return params, nil
	}
	params["authType"], params["signature"] = "api", sig
	return map[string]interface{}{"action": "req", "ch": "auth", "params": params}, nil
}

// privateReq is the (un)subscribe request of a key: "<channel>#<arg>#.." for spot, topic + contract_code for contracts.
func privateReq(spot bool, op, key string) map[string]interface{} {
	channel, args := banexg.ParseWsKey(key)
	if spot {
		return map[string]interface{}{"action": op, "ch": strings.Join(append([]string{channel}, args...), "#")}
	}
	req := map[string]interface{}{"op": op, "topic": channel, "cid": key}
	if len(args) > 0 {
		req["contract_code"] = args[0]
	}
	return req
}

// privateLogin is WsAuth.Login: the login of the account of a private client.
func (e *HTX) privateLogin(client *banexg.WsClient) (interface{}, *errs.Error) {
	_, creds, err := e.GetAccountCreds(client.AccName)
	if err != nil {
		return nil, err
	}
	return wsAuthMsg(client.URL, creds.ApiKey, creds.Secret, time.UnixMilli(e.VenueMilliSeconds()).UTC().Format(wsTsLayout), client.MarketType == banexg.MarketSpot)
}

// authAck is WsAuth.Ack: spot {"action":"req","ch":"auth","code":200}, contracts {"op":"auth","err-code":0}.
func authAck(_ *banexg.WsClient, m *banexg.WsMsg) (bool, bool, *errs.Error) {
	var msg wsMsg
	if json.Unmarshal([]byte(m.Text), &msg) != nil {
		return false, false, nil
	}
	ok, text := false, ""
	switch {
	case msg.Action == "req" && msg.Ch == "auth":
		ok, text = msg.Code == "200", msg.Message
	case msg.Op == "auth":
		ok, text = msg.ErrCode == "0", msg.ErrMsg
	default:
		return false, false, nil
	}
	if !ok {
		return true, false, errs.NewMsg(errs.CodeUnauthorized, "htx ws login fail: %s", text)
	}
	return true, true, nil
}

// privateMsgs is the WsSubMsgs of a private client; WsAuth holds the keys back until the login is acknowledged.
func privateMsgs(client *banexg.WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
	op := "sub"
	if method == banexg.WsUnsubscribe {
		op = "unsub"
	}
	msgs := make([]interface{}, len(keys))
	for i, key := range keys {
		msgs[i] = privateReq(client.MarketType == banexg.MarketSpot, op, key)
	}
	return msgs, nil
}

// watchPrivate subscribes the keys on the private client and returns the shared output channel outName.
func watchPrivate[T any](e *HTX, marketType, accName, outName, caller string, keys []string, args map[string]interface{}) (chan T, *banexg.WsClient, *errs.Error) {
	client, err := e.getWsClient(marketType, accName)
	if err != nil {
		return nil, nil, err
	}
	out, err := banexg.Watch[T](e.Exchange, client, outName, caller, keys, []string{"account"}, args)
	return out, client, err
}

// WatchMyTrades streams the fills of the account. Spot: trade.clearing (with fees; params symbol narrows it).
// Contracts: each V5 order push yields the quantity filled since the previous push, or the final state of an
// order without new fills. params: market, symbol, account.
func (e *HTX) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args := utils.SafeParams(params)
	symbol := utils.PopMapVal(args, banexg.ParamSymbol, "")
	var symbols []string
	id := wsAll
	if symbol != "" {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		id, symbols = m.ID, []string{symbol}
	}
	args, marketType, accName, err := e.PrivateArgs(args, symbols...)
	if err != nil {
		return nil, err
	}
	key := banexg.WsKey(wsChanClearing, id, "0")
	if marketType != banexg.MarketSpot {
		key = banexg.WsKey(wsChanOrders, id)
	}
	out, _, err := watchPrivate[*banexg.MyTrade](e, marketType, accName, "mytrades", "WatchMyTrades", []string{key}, args)
	return out, err
}

// WatchBalance streams balance changes; the current balance is pushed first.
func (e *HTX) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	args, marketType, accName, err := e.PrivateArgs(params)
	if err != nil {
		return nil, err
	}
	key := banexg.WsKey(wsChanAccUpd, "2")
	if marketType != banexg.MarketSpot {
		key = banexg.WsKey(wsChanAccount)
	}
	out, _, err := watchPrivate[*banexg.Balances](e, marketType, accName, "balance", "WatchBalance", []string{key}, args)
	if err != nil {
		return nil, err
	}
	if bal, err := e.FetchBalance(args); err == nil && bal != nil {
		e.storeBalance(accName, marketType, bal)
		select {
		case out <- bal:
		default:
		}
	}
	return out, nil
}

func (e *HTX) storeBalance(accName, marketType string, bal *banexg.Balances) {
	if acc, err := e.GetAccount(accName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[marketType] = bal
		acc.LockBalance.Unlock()
	}
}

func (e *HTX) watchPositions(params map[string]interface{}, outName, caller string) (map[string]interface{}, string, string, *banexg.WsClient, *errs.Error) {
	args, marketType, accName, err := e.PrivateArgs(params)
	if err != nil {
		return nil, "", "", nil, err
	}
	if marketType == banexg.MarketSpot {
		return nil, "", "", nil, errs.NewMsg(errs.CodeUnsupportMarket, "positions require a contract market type")
	}
	client, err := e.getWsClient(marketType, accName)
	if err != nil {
		return nil, "", "", nil, err
	}
	if err = client.Subscribe(0, []string{banexg.WsKey(wsChanPos, wsAll)}, false); err != nil {
		return nil, "", "", nil, err
	}
	e.AddWsChanRefs(client.Prefix(outName), "account")
	e.DumpWS(caller, nil)
	return args, marketType, accName, client, nil
}

// WatchPositions streams position changes (a closed position arrives with zero contracts); the open positions
// are pushed first.
func (e *HTX) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	args, marketType, accName, client, err := e.watchPositions(params, "positions", "WatchPositions")
	if err != nil {
		return nil, err
	}
	out := banexg.GetWsOutChan(e.Exchange, client.Prefix("positions"), func(n int) chan []*banexg.Position { return make(chan []*banexg.Position, n) }, args)
	if positions, err := e.FetchPositions(nil, args); err == nil && len(positions) > 0 {
		e.mergePositions(accName, marketType, positions)
		select {
		case out <- positions:
		default:
		}
	}
	return out, nil
}

// WatchAccountConfig streams leverage changes seen in position pushes.
func (e *HTX) WatchAccountConfig(params map[string]interface{}) (chan *banexg.AccountConfig, *errs.Error) {
	args, _, _, client, err := e.watchPositions(params, "accConfig", "WatchAccountConfig")
	if err != nil {
		return nil, err
	}
	return banexg.GetWsOutChan(e.Exchange, client.Prefix("accConfig"), func(n int) chan *banexg.AccountConfig { return make(chan *banexg.AccountConfig, n) }, args), nil
}

// mergePositions applies pushed positions to the account cache (closed ones are removed) and returns the leverage changes.
func (e *HTX) mergePositions(accName, marketType string, positions []*banexg.Position) []*banexg.AccountConfig {
	acc, err := e.GetAccount(accName)
	if err != nil {
		return nil
	}
	acc.MergePositions(marketType, func(p *banexg.Position) string { return p.Symbol + "|" + p.Side }, positions)
	var configs []*banexg.AccountConfig
	for _, p := range positions {
		if p.Leverage > 0 && e.CurLeverage(accName, p.Symbol) != p.Leverage {
			e.SetCurLeverage(accName, p.Symbol, float64(p.Leverage))
			configs = append(configs, &banexg.AccountConfig{Symbol: p.Symbol, Leverage: p.Leverage})
		}
	}
	return configs
}

// ---------------------------------- handlers ----------------------------------

// handlePrivate routes a frame of a private connection.
func (e *HTX) handlePrivate(client *banexg.WsClient, msg *wsMsg) {
	var err *errs.Error
	switch {
	case msg.Action == "push":
		name, _, _ := strings.Cut(msg.Ch, "#")
		switch name {
		case wsChanClearing:
			err = e.handleWsClearing(client, msg)
		case wsChanAccUpd:
			err = e.handleWsSpotBalance(client, msg)
		}
	case msg.Op == "notify":
		switch msg.Topic {
		case wsChanOrders:
			err = e.handleWsLinOrder(client, msg)
		case wsChanPos:
			err = e.handleWsPositions(client, msg)
		case wsChanAccount:
			err = e.handleWsLinBalance(client, msg)
		}
	default:
		// acks and failures of auth/sub: {"action":"sub","code":2002,...}, {"op":"auth","err-code":..}
		if code, text := string(msg.Code), msg.Message; code != "" && code != "200" || msg.ErrCode != "" && msg.ErrCode != "0" {
			if code == "" {
				code, text = string(msg.ErrCode), msg.ErrMsg
			}
			log.Error("htx private ws error", zap.String("ch", msg.Ch+msg.Topic), zap.String("code", code), zap.String("msg", text))
		}
	}
	if err != nil {
		log.Error("handle htx private ws fail", zap.String("ch", msg.Ch+msg.Topic), zap.String("err", err.Short()))
	}
}

// wsClearing is a spot trade.clearing push.
type wsClearing struct {
	Symbol      string    `json:"symbol"`
	OrderId     utils.Str `json:"orderId"`
	ClientId    string    `json:"clientOrderId"`
	OrderType   string    `json:"orderType"` // buy-limit, sell-market ...
	OrderSize   utils.Num `json:"orderSize"`
	OrderStatus string    `json:"orderStatus"`
	FeeCurrency string    `json:"feeCurrency"`
	TradePrice  utils.Num `json:"tradePrice"`
	TradeVolume utils.Num `json:"tradeVolume"`
	TradeId     utils.Str `json:"tradeId"`
	TradeTime   int64     `json:"tradeTime"`
	TransactFee utils.Num `json:"transactFee"`
	Aggressor   bool      `json:"aggressor"`
}

func (e *HTX) handleWsClearing(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	c, info, err := utils.DecodeItem[wsClearing](msg.Data)
	if err != nil {
		return err
	}
	market := e.MarketByID(c.Symbol, banexg.MarketSpot)
	if market == nil {
		return nil
	}
	role := "maker"
	if c.Aggressor {
		role = "taker"
	}
	trade := parseSpotMatch(e, market, &spotMatch{Id: c.TradeId, OrderId: c.OrderId, TradeId: c.TradeId, ClientId: c.ClientId,
		Symbol: c.Symbol, Type: c.OrderType, Price: c.TradePrice, FilledAmt: c.TradeVolume, FilledFees: c.TransactFee,
		FeeCurr: c.FeeCurrency, Role: role, Created: c.TradeTime}, info)
	if c.OrderSize > 0 {
		e.progress.SetTotal(string(c.OrderId), float64(c.OrderSize))
	}
	trade.Filled, trade.State = e.progress.AddFill(string(c.OrderId), trade.Amount)
	if st := spotStatus(c.OrderStatus); st == banexg.OdStatusFilled || st == banexg.OdStatusCanceled {
		trade.State = st
		e.progress.Drop(string(c.OrderId))
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), trade, true)
	return nil
}

// wsSpotBalance is an accounts.update push (mode 2: balance and available balance).
type wsSpotBalance struct {
	Currency    string    `json:"currency"`
	AccountType string    `json:"accountType"`
	Balance     utils.Num `json:"balance"`
	Available   utils.Num `json:"available"`
	ChangeTime  int64     `json:"changeTime"`
}

func (e *HTX) handleWsSpotBalance(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	b, _, err := utils.DecodeItem[wsSpotBalance](msg.Data)
	if err != nil {
		return err
	}
	if b.AccountType != "" && b.AccountType != "trade" {
		return nil // frozen / loan sub-accounts: Free/Used come from the trade account push
	}
	code := e.SafeCurrencyCode(strings.ToUpper(b.Currency))
	asset := &banexg.Asset{Code: code, Free: float64(b.Available), Total: float64(b.Balance)}
	asset.Used = max(0, asset.Total-asset.Free)
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}, TimeStamp: b.ChangeTime}
	if acc, err := e.GetAccount(client.AccName); err == nil {
		acc.LockBalance.Lock()
		if old := acc.MarBalances[client.MarketType]; old != nil {
			for k, v := range old.Assets {
				cp := *v
				res.Assets[k] = &cp
			}
		}
		acc.LockBalance.Unlock()
	}
	res.Assets[code] = asset
	res.Init()
	e.storeBalance(client.AccName, client.MarketType, res)
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), res, true)
	return nil
}

func (e *HTX) handleWsLinBalance(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	b, _, err := utils.DecodeItem[linBalance](msg.Data)
	if err != nil {
		return err
	}
	res := parseLinBalance(e, b)
	e.storeBalance(client.AccName, client.MarketType, res)
	banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), res, true)
	return nil
}

func (e *HTX) handleWsLinOrder(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	o, info, err := utils.DecodeItem[linOrder](msg.Data)
	if err != nil {
		return err
	}
	if trade := e.fills.MyTrade(e, parseLinOrder(e, o, info), false); trade != nil {
		banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), trade, true)
	}
	return nil
}

func (e *HTX) handleWsPositions(client *banexg.WsClient, msg *wsMsg) *errs.Error {
	items, infos, err := utils.DecodeList[linPosition](msg.Data)
	if err != nil {
		return err
	}
	positions := make([]*banexg.Position, 0, len(items))
	for i, it := range items {
		positions = append(positions, parsePosition(e, it, infos[i]))
	}
	configs := e.mergePositions(client.AccName, client.MarketType, positions)
	banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), positions, true)
	for _, cfg := range configs {
		banexg.WriteOutChan(e.Exchange, client.Prefix("accConfig"), cfg, true)
	}
	return nil
}
