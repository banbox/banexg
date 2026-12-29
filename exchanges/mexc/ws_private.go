package mexc

import (
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"go.uber.org/zap"
)

const listenKeyRefresh = 20 * time.Minute // keys live 60 minutes; PUT extends them

// listenKey is the spot private stream key of an account.
type listenKey struct {
	key   string
	stamp int64 // last creation or keep alive, ms
}

// getListenKey returns the listen key of the account, creating it on first use.
func (e *MEXC) getListenKey(accName string) (string, *errs.Error) {
	e.keyLock.Lock()
	defer e.keyLock.Unlock()
	if lk := e.listenKeys[accName]; lk != nil {
		return lk.key, nil
	}
	item, _, err := banexg.RequestItem[struct {
		ListenKey string `json:"listenKey"`
	}](e.Exchange, "ListenKey", MethodSpotPostListenKey, map[string]interface{}{banexg.ParamAccount: accName})
	if err != nil {
		return "", err
	}
	e.listenKeys[accName] = &listenKey{key: item.ListenKey, stamp: bntp.UTCStamp()}
	return item.ListenKey, nil
}

// keepListenKey extends the listen key of an account by one keep alive request.
func (e *MEXC) keepListenKey(acc string, lk *listenKey) *errs.Error {
	if _, err := e.RequestData("KeepListenKey", MethodSpotPutListenKey, map[string]interface{}{banexg.ParamAccount: acc, "listenKey": lk.key}); err != nil {
		return err
	}
	e.keyLock.Lock()
	lk.stamp = bntp.UTCStamp()
	e.keyLock.Unlock()
	return nil
}

// keepListenKeys extends the listen keys that were not refreshed for a while.
func (e *MEXC) keepListenKeys() {
	e.keyLock.Lock()
	due := map[string]*listenKey{}
	for acc, lk := range e.listenKeys {
		if bntp.UTCStamp()-lk.stamp >= listenKeyRefresh.Milliseconds() {
			due[acc] = lk
		}
	}
	e.keyLock.Unlock()
	for acc, lk := range due {
		if err := e.keepListenKey(acc, lk); err != nil {
			log.Warn("mexc keep listen key fail", zap.String("acc", acc), zap.String("err", err.Short()))
		}
	}
}

// validListenKey returns the listen key to dial with: the known one when the server still accepts its keep
// alive, else a new one (a key expires when the stream was down for long).
func (e *MEXC) validListenKey(acc string) (string, *errs.Error) {
	e.keyLock.Lock()
	lk := e.listenKeys[acc]
	e.keyLock.Unlock()
	if lk != nil {
		if e.keepListenKey(acc, lk) == nil {
			return lk.key, nil
		}
		e.keyLock.Lock()
		if e.listenKeys[acc] == lk {
			delete(e.listenKeys, acc)
		}
		e.keyLock.Unlock()
	}
	return e.getListenKey(acc)
}

// refreshWsURL is Exchange.WsRefreshURL: the private spot stream dials with the current listen key on every
// (re)connect, so a reconnect after the key expired does not retry the dead url.
func (e *MEXC) refreshWsURL(url, marketType, accName string) (string, error) {
	if accName == "" || marketType != banexg.MarketSpot {
		return url, nil
	}
	key, err := e.validListenKey(accName)
	if err != nil {
		return "", err
	}
	return url + "?listenKey=" + key, nil
}

// makeHandleWsClose releases the listen key when the private spot stream is gone (keys are limited to 60 per uid).
func makeHandleWsClose(e *MEXC) banexg.FuncOnWsClose {
	return func(client *banexg.WsClient, _ *errs.Error) {
		if client.AccName != "" && client.MarketType == banexg.MarketSpot {
			go e.dropListenKey(client.AccName)
		}
	}
}

func (e *MEXC) dropListenKey(accName string) {
	e.keyLock.Lock()
	lk := e.listenKeys[accName]
	delete(e.listenKeys, accName)
	e.keyLock.Unlock()
	if lk == nil {
		return
	}
	_, err := e.RequestData("CloseListenKey", MethodSpotDelListenKey, map[string]interface{}{banexg.ParamAccount: accName, "listenKey": lk.key})
	if err != nil {
		log.Warn("mexc close listen key fail", zap.String("err", err.Short()))
	}
}

// privateArgs is PrivateArgs with the account name kept for the follow-up requests.
func (e *MEXC) privateArgs(params map[string]interface{}) (map[string]interface{}, string, string, *errs.Error) {
	args, marketType, accName, err := e.PrivateArgs(params)
	if err == nil {
		args[banexg.ParamAccount] = accName
	}
	return args, marketType, accName, err
}

// watchPrivate opens the private stream of the market type and subscribes it: the spot channel of spotKind
// (empty when spot has none), or the contract login which starts every private push.
func watchPrivate[T any](e *MEXC, params map[string]interface{}, outName, dump, spotKind string) (chan T, map[string]interface{}, string, string, *errs.Error) {
	args, marketType, accName, err := e.privateArgs(params)
	if err != nil {
		return nil, nil, "", "", err
	}
	key := banexg.WsKey(spotKind)
	if marketType != banexg.MarketSpot {
		key = banexg.WsKey(kindLogin)
	} else if spotKind == "" {
		return nil, nil, "", "", errs.NewMsg(errs.CodeUnsupportMarket, "%s requires a contract market type", dump)
	}
	client, err := e.wsClient(marketType, accName)
	if err != nil {
		return nil, nil, "", "", err
	}
	out, err := watchKeys[T](e, client, outName, []string{key}, []string{"account"}, args, dump)
	return out, args, marketType, accName, err
}

// WatchMyTrades streams the fills of the account: spot deals, or contract order deals. The market type comes
// from params like other private calls; the stream covers all symbols.
func (e *MEXC) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	out, _, _, _, err := watchPrivate[*banexg.MyTrade](e, params, outMyTrades, "WatchMyTrades", kindMyDeals)
	return out, err
}

// WatchBalance streams balance changes merged into the account balance. The balance is fetched first (and
// emitted once) so that pushes arriving after the subscription are applied on top of it.
func (e *MEXC) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	args, marketType, accName, err := e.privateArgs(params)
	if err != nil {
		return nil, err
	}
	bal, err := e.FetchBalance(args)
	if err != nil {
		return nil, err
	}
	if marketType != banexg.MarketSpot {
		marketType = banexg.MarketLinear // the contract wallet is cached once, pushes merge into it
	}
	e.storeBalance(accName, marketType, bal)
	out, _, _, _, err := watchPrivate[*banexg.Balances](e, args, outBalance, "WatchBalance", kindAccount)
	if err != nil {
		return nil, err
	}
	select {
	case out <- bal:
	default:
	}
	return out, nil
}

// WatchPositions streams contract position changes (closed positions have no contracts). The open positions are
// fetched first and emitted once.
func (e *MEXC) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	args := utils.SafeParams(params)
	if _, ok := args[banexg.ParamMarket]; !ok {
		args[banexg.ParamMarket] = banexg.MarketLinear
	}
	args, marketType, _, err := e.privateArgs(args)
	if err != nil {
		return nil, err
	}
	if marketType == banexg.MarketSpot {
		return nil, errs.NewMsg(errs.CodeUnsupportMarket, "WatchPositions requires a contract market type")
	}
	positions, err := e.FetchPositions(nil, args)
	if err != nil {
		return nil, err
	}
	out, _, _, accName, err := watchPrivate[[]*banexg.Position](e, args, outPositions, "WatchPositions", "")
	if err != nil {
		return nil, err
	}
	e.mergePositions(accName, positions)
	if len(positions) > 0 {
		select {
		case out <- positions:
		default:
		}
	}
	return out, nil
}

func (e *MEXC) storeBalance(accName, marketType string, bal *banexg.Balances) {
	if acc, err := e.GetAccount(accName); err == nil {
		acc.LockBalance.Lock()
		acc.MarBalances[marketType] = bal
		acc.LockBalance.Unlock()
	}
}

// mergeAsset applies a pushed asset to the cached balance of the market type and returns the new balance.
func (e *MEXC) mergeAsset(accName, marketType string, ts int64, asset *banexg.Asset) *banexg.Balances {
	res := &banexg.Balances{Assets: map[string]*banexg.Asset{}, TimeStamp: ts}
	acc, err := e.GetAccount(accName)
	if err != nil {
		return nil
	}
	acc.LockBalance.Lock()
	defer acc.LockBalance.Unlock()
	if cur := acc.MarBalances[marketType]; cur != nil {
		res.Info = cur.Info
		for code, a := range cur.Assets {
			c := *a
			res.Assets[code] = &c
		}
	}
	res.Assets[asset.Code] = asset
	acc.MarBalances[marketType] = res.Init()
	return res
}

func (e *MEXC) onSpotAccount(client *banexg.WsClient, f *spotFrame) {
	a := f.Account
	if a == nil {
		return
	}
	e.stamp(client, kindAccount)
	code := e.SafeCurrencyCode(a.Coin)
	bal := e.mergeAsset(client.AccName, banexg.MarketSpot, a.Time, &banexg.Asset{Code: code, Free: utils.StrToFloat(a.Balance), Used: utils.StrToFloat(a.Frozen)})
	if bal != nil {
		banexg.WriteOutChan(e.Exchange, client.Prefix(outBalance), bal, true)
	}
}

func (e *MEXC) onSpotMyDeal(client *banexg.WsClient, f *spotFrame) {
	d, m := f.MyDeal, e.MarketByID(f.Symbol, banexg.MarketSpot)
	if d == nil || m == nil {
		return
	}
	e.stamp(client, kindMyDeals)
	var fee *banexg.Fee
	if fa := utils.StrToFloat(d.FeeAmount); fa != 0 {
		fee = &banexg.Fee{IsMaker: d.Maker, Currency: e.SafeCurrencyCode(d.FeeCoin), Cost: fa}
	}
	price, qty := utils.StrToFloat(d.Price), utils.StrToFloat(d.Qty)
	cost := utils.StrToFloat(d.Amount)
	if cost == 0 {
		cost = price * qty
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix(outMyTrades), &banexg.MyTrade{
		Trade: banexg.Trade{ID: d.TradeID, Symbol: m.Symbol, Side: sideOfType(d.TradeType), Amount: qty, Price: price,
			Cost: cost, Order: d.Order, Timestamp: d.Time, Maker: d.Maker, Fee: fee},
		ClientID: d.ClientID, Average: price,
	}, true)
}

func (e *MEXC) onFutMyDeal(client *banexg.WsClient, msg *wsEnvelope) *errs.Error {
	d, info, err := utils.DecodeItem[FutDeal](msg.Data)
	if err != nil {
		return err
	}
	m := e.futMarket(d.Symbol)
	if m == nil {
		return nil
	}
	banexg.WriteOutChan(e.Exchange, client.Prefix(outMyTrades), parseFutDeal(e, d, info, m), true)
	return nil
}

func (e *MEXC) onFutAsset(client *banexg.WsClient, msg *wsEnvelope) *errs.Error {
	a, _, err := utils.DecodeItem[FutAsset](msg.Data)
	if err != nil {
		return err
	}
	asset := &banexg.Asset{Code: e.SafeCurrencyCode(a.Currency), Free: float64(a.AvailableBalance),
		Used: float64(a.PositionMargin + a.FrozenBalance), Total: float64(a.Equity), UPol: float64(a.Unrealized)}
	if asset.Total == 0 { // pushes may omit equity: available + margin + frozen + unrealized
		asset.Total = asset.Free + asset.Used + asset.UPol
	}
	asset.UsedFromTotal()
	if bal := e.mergeAsset(client.AccName, banexg.MarketLinear, int64(msg.Ts), asset); bal != nil {
		banexg.WriteOutChan(e.Exchange, client.Prefix(outBalance), bal, true)
	}
	return nil
}

func (e *MEXC) onFutPosition(client *banexg.WsClient, msg *wsEnvelope) *errs.Error {
	p, info, err := utils.DecodeItem[FutPosition](msg.Data)
	if err != nil {
		return err
	}
	m := e.futMarket(p.Symbol)
	if m == nil {
		return nil
	}
	pos := parsePosition(p, info, m)
	if p.State == futPosClosed {
		pos.Contracts = 0
	}
	e.mergePositions(client.AccName, []*banexg.Position{pos})
	banexg.WriteOutChan(e.Exchange, client.Prefix(outPositions), []*banexg.Position{pos}, true)
	return nil
}

// mergePositions applies pushed positions to the account cache; closed ones are removed.
func (e *MEXC) mergePositions(accName string, positions []*banexg.Position) {
	acc, err := e.GetAccount(accName)
	if err != nil {
		return
	}
	idKey := func(p *banexg.Position) string { return p.Symbol + "|" + p.Side }
	for _, p := range positions {
		mt := banexg.MarketLinear
		if m, err := e.GetMarket(p.Symbol); err == nil {
			mt = m.Type
		}
		acc.MergePositions(mt, idKey, []*banexg.Position{p})
	}
}
