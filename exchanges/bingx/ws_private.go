package bingx

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

const listenKeyRenew = 25 * time.Minute // a listenKey lives 1 hour

type listenKey struct {
	key   string
	timer *time.Timer
}

// ensureListenKey returns the cached listenKey of an account or requests one, and keeps it alive
// while a private websocket client of the account exists.
func (e *BingX) ensureListenKey(accName string) (string, error) {
	e.lockAcc.Lock()
	lk := e.lkeys[accName]
	e.lockAcc.Unlock()
	if lk != nil {
		return lk.key, nil
	}
	content, err := e.CallApi("ListenKey", MethodPostListenKey, map[string]interface{}{banexg.ParamAccount: accName})
	if err != nil {
		return "", err
	}
	var rsp struct {
		ListenKey string `json:"listenKey"`
		Data      struct {
			ListenKey string `json:"listenKey"`
		} `json:"data"`
	}
	if err_ := json.Unmarshal([]byte(content), &rsp); err_ != nil {
		return "", errs.New(errs.CodeUnmarshalFail, err_)
	}
	key := rsp.Data.ListenKey
	if key == "" {
		key = rsp.ListenKey
	}
	if key == "" {
		return "", errs.NewMsg(errs.CodeInvalidResponse, "listenKey missing in response")
	}
	lk = &listenKey{key: key}
	e.lockAcc.Lock()
	e.lkeys[accName] = lk
	lk.timer = time.AfterFunc(listenKeyRenew, func() { e.renewListenKey(accName, lk) })
	e.lockAcc.Unlock()
	return key, nil
}

func (e *BingX) hasPrivateClient(accName string) bool {
	for _, c := range e.WSClientSnapshot() {
		if c.AccName == accName {
			return true
		}
	}
	return false
}

// renewListenKey extends the key; on failure or when no private client is left the key is dropped so the
// next (re)connect requests a new one.
func (e *BingX) renewListenKey(accName string, lk *listenKey) {
	drop := !e.hasPrivateClient(accName)
	if !drop {
		args := map[string]interface{}{banexg.ParamAccount: accName, "listenKey": lk.key}
		if _, err := e.CallApi("RenewListenKey", MethodPutListenKey, args); err != nil {
			log.Warn("renew bingx listenKey fail", zap.String("acc", accName), zap.Error(err))
			drop = true
		}
	}
	e.lockAcc.Lock()
	defer e.lockAcc.Unlock()
	if e.lkeys[accName] != lk {
		return
	}
	if drop {
		delete(e.lkeys, accName)
		return
	}
	lk.timer = time.AfterFunc(listenKeyRenew, func() { e.renewListenKey(accName, lk) })
}

// Close stops the listenKey renewals, then closes the exchange.
func (e *BingX) Close() *errs.Error {
	e.lockAcc.Lock()
	for name, lk := range e.lkeys {
		if lk.timer != nil {
			lk.timer.Stop()
		}
		delete(e.lkeys, name)
	}
	e.lockAcc.Unlock()
	return e.Exchange.Close()
}

// privateClient returns the listenKey websocket client of the market type of params; spot additionally
// needs the dataType subscriptions given in keys.
func (e *BingX) privateClient(params map[string]interface{}, keys ...string) (map[string]interface{}, *banexg.WsClient, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args)
	if err != nil {
		return nil, nil, err
	}
	_, _, err = e.GetAccountCreds(e.GetAccName(args))
	if err != nil {
		return nil, nil, err
	}
	client, err := e.getWsClient(marketType, e.GetAccName(args))
	if err != nil {
		return nil, nil, err
	}
	if marketType == banexg.MarketSpot {
		if err = client.Subscribe(0, keys, false); err != nil {
			return nil, nil, err
		}
	}
	return args, client, nil
}

// WatchMyTrades streams order fills (and terminal order states) derived from the order pushes.
func (e *BingX) WatchMyTrades(params map[string]interface{}) (chan *banexg.MyTrade, *errs.Error) {
	args, client, err := e.privateClient(params, banexg.WsKey(wsChanSpotOrders))
	if err != nil {
		return nil, err
	}
	return banexg.GetWsOutChan(e.Exchange, client.Prefix("mytrades"), func(n int) chan *banexg.MyTrade { return make(chan *banexg.MyTrade, n) }, args), nil
}

// WatchBalance streams balances. Swap pushes carry the wallet balance and the wallet excluding isolated margin
// (used as Free); callers needing the exact available margin should call FetchBalance.
func (e *BingX) WatchBalance(params map[string]interface{}) (chan *banexg.Balances, *errs.Error) {
	args, client, err := e.privateClient(params, banexg.WsKey(wsChanSpotBalance))
	if err != nil {
		return nil, err
	}
	return banexg.GetWsOutChan(e.Exchange, client.Prefix("balance"), func(n int) chan *banexg.Balances { return make(chan *banexg.Balances, n) }, args), nil
}

func (e *BingX) WatchPositions(params map[string]interface{}) (chan []*banexg.Position, *errs.Error) {
	args, client, err := e.swapPrivateClient(params)
	if err != nil {
		return nil, err
	}
	return banexg.GetWsOutChan(e.Exchange, client.Prefix("positions"), func(n int) chan []*banexg.Position { return make(chan []*banexg.Position, n) }, args), nil
}

func (e *BingX) WatchAccountConfig(params map[string]interface{}) (chan *banexg.AccountConfig, *errs.Error) {
	args, client, err := e.swapPrivateClient(params)
	if err != nil {
		return nil, err
	}
	return banexg.GetWsOutChan(e.Exchange, client.Prefix("accConfig"), func(n int) chan *banexg.AccountConfig { return make(chan *banexg.AccountConfig, n) }, args), nil
}

func (e *BingX) swapPrivateClient(params map[string]interface{}) (map[string]interface{}, *banexg.WsClient, *errs.Error) {
	args := utils.SafeParams(params)
	args[banexg.ParamMarket] = banexg.MarketLinear
	return e.privateClient(args)
}

// handleSpotOrder turns a spot.executionReport push into a MyTrade.
func (e *BingX) handleSpotOrder(client *banexg.WsClient, raw json.RawMessage) {
	m, _ := utils.DecodeFields(raw)
	if m == nil {
		return
	}
	filled, quote := m.Num("z"), m.Num("Z")
	od := &banexg.Order{
		ID: m.Str("i"), ClientOrderID: m.Str("C"), Symbol: e.SymbolByID(m.Str("s"), banexg.MarketSpot),
		Side: strings.ToLower(m.Str("S")), Type: orderTypes[strings.ToUpper(m.Str("o"))], Status: orderStatus(m.Str("X")),
		Amount: m.Num("q"), Price: m.Num("p"), Filled: filled, Cost: quote, Timestamp: m.Int("O"),
		LastUpdateTimestamp: m.Int("T"), Info: banexg.InfoOf(map[string]interface{}{"data": json.RawMessage(raw)}),
	}
	if filled > 0 {
		od.Average = quote / filled
	}
	od.Remaining = math.Max(0, od.Amount-filled)
	e.emitMyTrade(client, od, m, m.Bool("m"), m.Str("t"))
}

// handleSwapOrder turns an ORDER_TRADE_UPDATE push into a MyTrade.
func (e *BingX) handleSwapOrder(client *banexg.WsClient, raw json.RawMessage) {
	m, _ := utils.DecodeFields(raw)
	if m == nil {
		return
	}
	filled, avg := m.Num("z"), m.Num("ap")
	od := &banexg.Order{
		ID: m.Str("i"), ClientOrderID: m.Str("c"), Symbol: e.SymbolByID(m.Str("s"), banexg.MarketLinear),
		Side: strings.ToLower(m.Str("S")), Type: orderTypes[strings.ToUpper(m.Str("o"))], Status: orderStatus(m.Str("X")),
		PositionSide: strings.ToLower(m.Str("ps")), Amount: m.Num("q"), Price: m.Num("p"), Filled: filled, Average: avg,
		Cost: filled * avg, ReduceOnly: m.Bool("ro"), LastUpdateTimestamp: m.Int("T"),
		Info: banexg.InfoOf(map[string]interface{}{"o": json.RawMessage(raw)}),
	}
	od.Remaining = math.Max(0, od.Amount-filled)
	e.emitMyTrade(client, od, m, false, m.Str("td"))
}

// emitMyTrade derives the per-fill MyTrade from the cumulative order state; the fee `n`/`N` of a TRADE event
// belongs to that fill.
func (e *BingX) emitMyTrade(client *banexg.WsClient, od *banexg.Order, m utils.Fields, maker bool, tradeId string) {
	trade := e.fills.MyTrade(e, od, false)
	if trade == nil {
		return
	}
	if m.Str("x") == "TRADE" {
		trade.Maker = maker
		if tradeId != "" && tradeId != "0" {
			trade.ID = tradeId
		}
		fee := math.Abs(m.Num("n")) // spot: unsigned
		if od.PositionSide != "" {
			fee = -m.Num("n") // swap: negative when paid
		}
		if fee != 0 {
			trade.Fee = &banexg.Fee{IsMaker: maker, Currency: m.Str("N"), Cost: fee}
		}
	}
	trade.ClientID = od.ClientOrderID
	trade.PosSide = od.PositionSide
	banexg.WriteOutChan(e.Exchange, client.Prefix("mytrades"), trade, true)
}

// handleAccountUpdate handles ACCOUNT_UPDATE: balances B (spot and swap) and positions P (swap).
func (e *BingX) handleAccountUpdate(client *banexg.WsClient, raw json.RawMessage) {
	var a struct {
		B []utils.Fields `json:"B"`
		P []utils.Fields `json:"P"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &a) != nil {
		return
	}
	if len(a.B) > 0 {
		bal := &banexg.Balances{Assets: map[string]*banexg.Asset{}, TimeStamp: e.MilliSeconds()}
		for _, b := range a.B {
			code := e.SafeCurrencyCode(b.Str("a"))
			total, lock := b.Num("wb"), b.Num("lk")
			free := total - lock
			if client.MarketType != banexg.MarketSpot {
				free = b.Num("cw")
				lock = math.Max(0, total-free)
			}
			bal.Assets[code] = &banexg.Asset{Code: code, Free: free, Used: lock, Total: total}
		}
		banexg.WriteOutChan(e.Exchange, client.Prefix("balance"), bal.Init(), true)
	}
	if len(a.P) > 0 && client.MarketType != banexg.MarketSpot {
		list := make([]*banexg.Position, 0, len(a.P))
		for _, p := range a.P {
			list = append(list, e.wsPosition(p))
		}
		banexg.WriteOutChan(e.Exchange, client.Prefix("positions"), list, true)
	}
}

// wsPosition builds a Position from a push item; a zero amount reports a closed position. The push has no
// mark price, so Notional uses the entry price.
func (e *BingX) wsPosition(p utils.Fields) *banexg.Position {
	amt := p.Num("pa")
	ps := strings.ToUpper(p.Str("ps"))
	hedged := ps == "LONG" || ps == "SHORT"
	side := banexg.PosSideLong
	if ps == "SHORT" || !hedged && amt < 0 {
		side = banexg.PosSideShort
	}
	mode := banexg.MarginCross
	if strings.HasPrefix(strings.ToLower(p.Str("mt")), "isolated") {
		mode = banexg.MarginIsolated
	}
	return &banexg.Position{
		Symbol: e.SymbolByID(p.Str("s"), banexg.MarketLinear), TimeStamp: e.MilliSeconds(), Isolated: mode == banexg.MarginIsolated,
		Hedged: hedged, Side: side, Contracts: math.Abs(amt), ContractSize: 1, EntryPrice: p.Num("ep"),
		Notional: math.Abs(amt) * p.Num("ep"), InitialMargin: p.Num("iw"), UnrealizedPnl: p.Num("up"), MarginMode: mode,
		Info: banexg.InfoOf(map[string]interface{}{"P": p}),
	}
}

func (e *BingX) handleAccountConfig(client *banexg.WsClient, raw json.RawMessage) {
	m, _ := utils.DecodeFields(raw)
	if m == nil {
		return
	}
	cfg := &banexg.AccountConfig{Symbol: e.SymbolByID(m.Str("s"), banexg.MarketLinear), Leverage: int(m.Num("l"))}
	banexg.WriteOutChan(e.Exchange, client.Prefix("accConfig"), cfg, true)
}
