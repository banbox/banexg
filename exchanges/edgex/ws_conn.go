package edgex

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
)

/*
edgeX needs a custom transport for two reasons: the private stream authenticates the handshake with the
HMAC headers (and accountId/timestamp query), and the server heartbeat is an application JSON ping that must
be answered with a pong (Exchange.WsPing.OnFrame, which keeps it out of the stream). The handshake goes through
Exchange.GorillaDial, which also reconnects with backoff, pings every 20s and restores the subscriptions.
*/

func (e *Edgex) wsDial() banexg.FuncWsDial {
	return e.GorillaDial(banexg.GorillaOpts{
		ReadLimit: 70 * time.Second,
		Handshake: func(wsURL, accName string) (string, http.Header, error) {
			if !strings.HasSuffix(wsURL, privPath) {
				return wsURL, nil, nil
			}
			return e.privateHandshake(wsURL, accName)
		},
	})
}

// privateHandshake signs the private stream url: query accountId and timestamp, signed over
// "GET" + privPath + "accountId=..&timestamp=..".
func (e *Edgex) privateHandshake(wsURL, accName string) (string, http.Header, error) {
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return "", nil, err
	}
	ts := strconv.FormatInt(e.VenueMilliSeconds(), 10)
	query := "accountId=" + creds.UID + "&timestamp=" + ts
	return wsURL + "?" + query, authHeaders(creds, ts, http.MethodGet, privPath, query), nil
}

// pingTime recognizes the server heartbeat {"type":"ping","time":"..."} and returns its time.
func pingTime(data []byte) (string, bool) {
	if !bytes.Contains(data, []byte(`"ping"`)) {
		return "", false
	}
	var m struct {
		Type string      `json:"type"`
		Time json.Number `json:"time"`
	}
	if err := json.Unmarshal(data, &m); err != nil || m.Type != "ping" {
		return "", false
	}
	return m.Time.String(), true
}
