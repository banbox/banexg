package grvt

import (
	"net/http"
	"time"

	"github.com/banbox/banexg"
)

/*
The default root dialer sends no HTTP headers, but the trading stream authenticates the handshake with the
session cookie (Cookie + X-Grvt-Account-Id). The adapter therefore supplies Exchange.WsDial through
Exchange.GorillaDial, which adds those headers for the private url, pings every 20s and renews the session
after a rejected handshake.
*/

func (e *Grvt) wsDial() banexg.FuncWsDial {
	return e.GorillaDial(banexg.GorillaOpts{
		ReadLimit: 70 * time.Second,
		Handshake: func(wsURL, accName string) (string, http.Header, error) {
			if wsURL != e.GetHost(HostWsTrades) {
				return wsURL, nil, nil
			}
			sess, err := e.session(accName)
			if err != nil {
				return "", nil, err
			}
			return wsURL, sess.headers(), nil
		},
		OnReject: e.dropSession,
	})
}
