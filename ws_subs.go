package banexg

import (
	"maps"
	"slices"
	"strings"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	wsKeySep     = "|"
	wsPayloadSep = ","
)

// WsKey identifies one subscription: "<channel>|<payload,...>".
func WsKey(channel string, payload ...string) string {
	return channel + wsKeySep + strings.Join(payload, wsPayloadSep)
}

// ParseWsKey splits a key built by WsKey into its channel and payload.
func ParseWsKey(key string) (string, []string) {
	channel, rest, _ := strings.Cut(key, wsKeySep)
	if rest == "" {
		return channel, []string{}
	}
	return channel, strings.Split(rest, wsPayloadSep)
}

// MatchSubKeys returns the subscribed keys of a channel whose payload satisfies pred, by connection.
func MatchSubKeys(client *WsClient, channel string, pred func(payload []string) bool) map[int][]string {
	conns, lock := client.LockConns()
	conns = maps.Clone(conns)
	lock.Unlock()
	res := map[int][]string{}
	for connID := range conns {
		for _, key := range client.GetSubKeys(connID) {
			if ch, payload := ParseWsKey(key); ch == channel && pred(payload) {
				res[connID] = append(res[connID], key)
			}
		}
	}
	return res
}

// MatchSubIds returns the subscribed keys of a channel whose first payload item (the id) is one of ids, by connection.
func MatchSubIds(client *WsClient, channel string, ids []string) map[int][]string {
	set := BuildSymbolSet(ids)
	return MatchSubKeys(client, channel, func(p []string) bool {
		if len(p) == 0 {
			return false
		}
		_, ok := set[p[0]]
		return ok
	})
}

// WriteUnsubs drops the keys from the subscriptions of each connection and writes the unsubscribe
// messages built by build.
func WriteUnsubs[T any](client *WsClient, byConn map[int][]string, build func(keys []string) ([]T, *errs.Error)) *errs.Error {
	conns, lock := client.LockConns()
	conns = maps.Clone(conns)
	lock.Unlock()
	for connID, keys := range byConn {
		client.DropSubs(keys)
		reqs, err := build(keys)
		if err != nil {
			return err
		}
		for _, req := range reqs {
			if err = client.Write(conns[connID], req, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// WsSubscribe and WsUnsubscribe are the method names WsWriteKeys passes to its request builder.
const (
	WsSubscribe   = "subscribe"
	WsUnsubscribe = "unsubscribe"
)

// FuncWsSubMsgs is the subscription protocol of an exchange (Exchange.WsSubMsgs): it builds the messages that
// subscribe (WsSubscribe) or unsubscribe (WsUnsubscribe) keys on one connection of client, batching as the protocol
// requires. Private channels add their auth to the messages here.
type FuncWsSubMsgs = func(client *WsClient, method string, keys []string) ([]interface{}, *errs.Error)

// WsEach adapts a builder of one request per key to FuncWsSubMsgs.
func WsEach(build func(client *WsClient, method, key string) (interface{}, *errs.Error)) FuncWsSubMsgs {
	return func(client *WsClient, method string, keys []string) ([]interface{}, *errs.Error) {
		reqs := make([]interface{}, len(keys))
		for i, key := range keys {
			var err *errs.Error
			if reqs[i], err = build(client, method, key); err != nil {
				return nil, err
			}
		}
		return reqs, nil
	}
}

// FlatKeys flattens the keys of MatchSubKeys/MatchSubIds.
func FlatKeys(byConn map[int][]string) []string {
	return slices.Concat(slices.Collect(maps.Values(byConn))...)
}

// Subscribe records the keys on connection connID (0: one is picked or opened, see AddSubs) and writes the
// messages of Exchange.WsSubMsgs. Keys that are already subscribed are skipped unless recovery is set: a reconnect
// restores the keys of one connection with recovery=true, which also writes while the connection is not ready yet.
func (c *WsClient) Subscribe(connID int, keys []string, recovery bool) *errs.Error {
	return c.subscribeWith(c.Exg.WsSubMsgs, connID, keys, recovery)
}

func (c *WsClient) subscribeWith(msgs FuncWsSubMsgs, connID int, keys []string, recovery bool) *errs.Error {
	if !recovery {
		keys = slices.DeleteFunc(slices.Clone(keys), c.HasSubKeyPrefix)
	}
	if len(keys) == 0 {
		return nil
	}
	auth := c.needAuth()
	var reqs []interface{}
	var err *errs.Error
	if !auth { // before AddSubs: a failure must not leave keys recorded that were never sent
		if reqs, err = msgs(c, WsSubscribe, keys); err != nil {
			return err
		}
	}
	conn, err := c.AddSubs(connID, keys)
	if err != nil {
		return err
	}
	if auth {
		// until the login is acknowledged only the login is written; its ack writes the recorded keys
		done, err := c.authSubscribe(conn)
		if err == nil && done {
			reqs, err = msgs(c, WsSubscribe, keys)
		}
		if err != nil || !done {
			if err != nil && !recovery {
				c.DropSubs(keys)
			}
			return err
		}
	}
	for _, req := range reqs {
		if recovery {
			err = c.WriteRecovery(conn, req, nil)
		} else {
			err = c.Write(conn, req, nil)
		}
		if err != nil {
			if !recovery {
				c.DropSubs(keys) // a retry must not be skipped as already subscribed
			}
			return err
		}
	}
	return nil
}

// Unsubscribe drops the keys and writes their unsubscribe messages through the connections that held them.
func (c *WsClient) Unsubscribe(keys []string) *errs.Error {
	return c.unsubscribeWith(c.Exg.WsSubMsgs, keys)
}

func (c *WsClient) unsubscribeWith(msgs FuncWsSubMsgs, keys []string) *errs.Error {
	return WriteUnsubs(c, c.DropSubs(keys), func(held []string) ([]interface{}, *errs.Error) {
		return msgs(c, WsUnsubscribe, held)
	})
}

// Watch subscribes keys on client and returns the shared output channel outName (see WatchChan for refs, dumpName
// and params).
func Watch[T any](e *Exchange, client *WsClient, outName, dumpName string, keys, refs []string, params map[string]interface{}) (chan T, *errs.Error) {
	if err := client.Subscribe(0, keys, false); err != nil {
		return nil, err
	}
	return WatchChan[T](e, client, outName, dumpName, refs, params), nil
}

// Unwatch unsubscribes keys and drops the refs of the output channel outName.
func (e *Exchange) Unwatch(client *WsClient, outName string, keys, refs []string) *errs.Error {
	if err := client.Unsubscribe(keys); err != nil {
		return err
	}
	e.DelWsChanRefs(client.Prefix(outName), refs...)
	return nil
}

// WsWriteKeys (un)subscribes keys of a protocol that sends one request per key, for adapters whose request depends
// on more than Exchange.WsSubMsgs; build returns the request of a key for the method WsSubscribe or WsUnsubscribe.
// Semantics of WsClient.Subscribe/Unsubscribe.
func WsWriteKeys(client *WsClient, isSub bool, keys []string, connID int, recovery bool, build func(method, key string) (interface{}, *errs.Error)) *errs.Error {
	msgs := WsEach(func(_ *WsClient, method, key string) (interface{}, *errs.Error) { return build(method, key) })
	if !isSub {
		return client.unsubscribeWith(msgs, keys)
	}
	return client.subscribeWith(msgs, connID, keys, recovery)
}

// WatchChan returns the shared output channel outName of the client (created on first use, capacity from
// params OptChanCap), registers refs on it and records them to the ws dump when dumpName is not empty.
func WatchChan[T any](e *Exchange, client *WsClient, outName, dumpName string, refs []string, params map[string]interface{}) chan T {
	chanKey := client.Prefix(outName)
	out := GetWsOutChan(e, chanKey, func(n int) chan T { return make(chan T, n) }, utils.SafeParams(params))
	e.AddWsChanRefs(chanKey, refs...)
	if dumpName != "" {
		e.DumpWS(dumpName, refs)
	}
	return out
}

// SymbolMarkets loads the markets and resolves the symbols of a call that needs at least one.
func (e *Exchange) SymbolMarkets(symbols []string) ([]*Market, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "symbols required")
	}
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	markets := make([]*Market, len(symbols))
	for i, symbol := range symbols {
		m, err := e.GetMarket(symbol)
		if err != nil {
			return nil, err
		}
		markets[i] = m
	}
	return markets, nil
}

// SameGroup reports whether all markets have the same group, e.g. when one call must use one connection.
func SameGroup[K comparable](markets []*Market, group func(*Market) K) bool {
	for _, m := range markets {
		if group(m) != group(markets[0]) {
			return false
		}
	}
	return true
}

// PrivateArgs resolves the market type and account name of a private watch call. The returned copy of params keeps
// ParamMarket, so that the initial REST snapshot uses the same market type.
func (e *Exchange) PrivateArgs(params map[string]interface{}, symbols ...string) (map[string]interface{}, string, string, *errs.Error) {
	args := utils.SafeParams(params)
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, "", "", err
	}
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, "", "", err
	}
	args[ParamMarket] = marketType
	return args, marketType, acc.Name, nil
}
