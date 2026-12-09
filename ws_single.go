package banexg

import (
	"slices"
	"sync"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// WsSingle drives streams that allow one connection per key (set Exchange.WsMaxConns=1) and need an auth message
// before subscribing. Set Auth and Msg, subscribe through Subscribe/Unsubscribe and register OnReCon as
// Exchange.OnWsReCon.
type WsSingle struct {
	// Auth builds the auth message of an account.
	Auth func(accName string) (interface{}, *errs.Error)
	// Msg builds the message of keys for action "subscribe" or "unsubscribe".
	Msg func(client *WsClient, action string, keys []string) interface{}

	lock   sync.Mutex
	authed map[*WsClient]bool
}

// Subscribe records the keys, authenticates the connection once and sends the subscribe message.
func (s *WsSingle) Subscribe(client *WsClient, keys []string) *errs.Error {
	conn, err := client.AddSubs(0, keys)
	if err != nil {
		return err
	}
	s.lock.Lock()
	authed := s.authed[client]
	if s.authed == nil {
		s.authed = map[*WsClient]bool{}
	}
	s.authed[client] = true
	s.lock.Unlock()
	if !authed {
		msg, err := s.Auth(client.AccName)
		if err == nil {
			err = client.Write(conn, msg, nil)
		}
		if err != nil {
			s.lock.Lock()
			delete(s.authed, client)
			s.lock.Unlock()
			return err
		}
	}
	return client.Write(conn, s.Msg(client, "subscribe", keys), nil)
}

// Unsubscribe drops the keys and sends the unsubscribe message.
func (s *WsSingle) Unsubscribe(client *WsClient, keys []string) *errs.Error {
	if len(keys) == 0 {
		return nil
	}
	client.DropSubs(keys)
	conns, lock := client.LockConns()
	defer lock.Unlock()
	if len(conns) == 0 {
		return nil
	}
	return client.Write(conns[slices.Min(utils.KeysOfMap(conns))], s.Msg(client, "unsubscribe", keys), nil)
}

// OnReCon authenticates the new connection again and restores its subscriptions.
func (s *WsSingle) OnReCon(client *WsClient, connID int) *errs.Error {
	keys := client.GetSubKeys(connID)
	if len(keys) == 0 {
		return nil
	}
	conns, lock := client.LockConns()
	conn := conns[connID]
	lock.Unlock()
	msg, err := s.Auth(client.AccName)
	if err == nil {
		err = client.WriteRecoveryFor(conn, 0, msg, nil)
	}
	if err == nil {
		err = client.WriteRecoveryFor(conn, 0, s.Msg(client, "subscribe", keys), nil)
	}
	return err
}
