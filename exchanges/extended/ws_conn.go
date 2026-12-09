package extended

import (
	"net/http"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

/*
Every Extended stream is its own websocket url (the subscription is the path), and the handshake needs a
User-Agent (and the X-Api-Key header for the account stream), which the default root dialer cannot send. The
adapter therefore supplies Exchange.WsDial through Exchange.GorillaDial: it adds those headers, answers the server
pings (every 15s, pong due within 10s), drops a silent connection and reconnects by itself with backoff. A
reconnect needs no resubscription: the url is the subscription and the server starts every stream with a snapshot.
*/

func (e *Extended) wsDial() banexg.FuncWsDial {
	return e.GorillaDial(banexg.GorillaOpts{
		ReadLimit: 45 * time.Second, // the server pings every 15 seconds
		Handshake: func(wsURL, accName string) (string, http.Header, error) {
			header := http.Header{"User-Agent": {userAgent}}
			if wsURL == e.streamURL(ChanAccount, "") { // the account stream authenticates with the API key
				_, creds, err := e.GetAccountCreds(accName)
				if err != nil {
					return "", nil, err
				}
				if creds.ApiKey == "" {
					return "", nil, errs.NewMsg(errs.CodeCredsRequired, "extended needs ApiKey for the account stream")
				}
				header.Set("X-Api-Key", creds.ApiKey)
			}
			return wsURL, header, nil
		},
	})
}
