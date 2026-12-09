package tqsdk

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

/*
DIFF is a pull protocol: after every rtn_data frame the client must send peek_message to get the next one, and
the server keeps the business snapshot that the frames patch. It does not fit the channel subscribe model of the
root WsClient, so the adapter plugs in below it:

  - Exchange.WsDial is Exchange.GorillaDial with the options of connOpts: it dials on the first read with the
    Bearer token header, resolves the endpoint (name service / broker file) on every dial, reconnects by itself and
    replays the recorded requests (login, subscribe_quote, set_chart) after every connect, like tqsdk-python's
    reconnect handler. Bad credentials or a missing permission end the stream (session.failed).
  - Exchange.WsDecode passes frames through unchanged, so the root records them (SetDump) and replays them.
  - OnWsMsg merges the frames into the session snapshot (session.go) and turns changes into standard objects.
*/

const (
	pingEvery   = 20 * time.Second // WebSocket ping frames, see Exchange.WsPing
	readTimeout = 90 * time.Second
)

// connOpts are the GorillaOpts of the DIFF streams.
func (e *TqSdk) connOpts() banexg.GorillaOpts {
	return banexg.GorillaOpts{
		ReadLimit: readTimeout, Lazy: true, Compression: true,
		Handshake: e.handshake,
		Permanent: permanent,
		OnFail: func(url, acc string, err error) {
			e.session(url, acc).setFail(err)
			log.Error("tqsdk connection failed permanently", zap.String("conn", acc+"@"+url), zap.Error(err))
		},
		OnConnect: func(url, acc string, write func([]byte) error) {
			s := e.session(url, acc)
			s.st.reset()
			s.onConnect()
			s.mu.Lock()
			s.write = write
			s.mu.Unlock()
			for _, p := range append(s.packs, tree{"aid": "peek_message"}) {
				s.send(p)
			}
			log.Info("tqsdk connected", zap.String("conn", s.key))
		},
	}
}

// permanent tells the failures a retry cannot fix: bad credentials, no permission.
func permanent(err error, status int) bool {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return true
	}
	var e *errs.Error
	if errors.As(err, &e) {
		switch e.Code {
		case errs.CodeUnauthorized, errs.CodeForbidden, errs.CodeParamRequired, errs.CodeParamInvalid,
			errs.CodeCredsRequired, errs.CodeNotSupport, errs.CodeAccountRestricted, errs.CodeAccKeyError:
			return true
		}
	}
	return false
}

// send marshals and writes a request packet. On a disconnected conn it is dropped: the packets of the handshake
// (login, subscriptions) are sent again on connect, orders never are.
func (s *session) send(pack tree) {
	s.mu.Lock()
	write := s.write
	s.mu.Unlock()
	if write == nil {
		return
	}
	data, err := json.Marshal(pack)
	if err == nil {
		err = write(data)
	}
	if err != nil && s.e.DebugWS {
		log.Debug("tqsdk send failed", zap.String("aid", str(pack, "aid")), zap.Error(err))
	}
}

// handshake is GorillaOpts.Handshake: it resolves the endpoint (name service / broker file) and the headers of one
// dial, and keeps the requests (login, subscribe_quote, set_chart) to replay once it is connected.
func (e *TqSdk) handshake(url, acc string) (string, http.Header, error) {
	s := e.session(url, acc)
	tk, err := e.accessToken(s.acc)
	if err != nil {
		return "", nil, err
	}
	if !tk.has("futr") {
		return "", nil, errs.NewMsg(errs.CodeForbidden, "the Shinny account has no futures grant (see https://www.shinnytech.com/tqsdk-buy/)")
	}
	var target string
	var packs []tree
	if s.isTd {
		tg, err := e.tdTargetOf(s.acc, tk)
		if err != nil {
			return "", nil, err
		}
		if !tg.sim {
			if err = e.bindAccount(s.acc, tk, tg.user); err != nil {
				return "", nil, err
			}
		}
		if target, err = e.tdURL(tk, tg.broker, tg.user, tk.sub); err != nil {
			return "", nil, err
		}
		s.setUser(tg.user)
		packs = e.loginPacks(s.acc, tg)
	} else {
		if target, err = e.mdURL(tk); err != nil {
			return "", nil, err
		}
		packs = s.mdRequests()
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+tk.access)
	header.Set("User-Agent", "banexg-tqsdk")
	s.packs = packs
	return target, header, nil
}

// decodeRaw is Exchange.WsDecode: frames travel unchanged (and are recorded as received).
func decodeRaw(client *banexg.WsClient, raw []byte) (*banexg.WsMsg, *errs.Error) {
	return &banexg.WsMsg{Text: string(raw)}, nil
}

func (e *TqSdk) handleWsMsg(client *banexg.WsClient, msg *banexg.WsMsg) {
	if msg != nil {
		e.onFrame(client.URL, client.AccName, []byte(msg.Text))
	}
}
