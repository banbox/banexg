package grvt

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const loginPath = "/auth/api_key/login"

// session is the cookie session returned by the API key login.
type session struct {
	cookie    string // gravity=<value>
	accountID string
	expire    time.Time
}

func (s *session) valid() bool {
	return s != nil && time.Now().Add(time.Minute).Before(s.expire)
}

// headers returns the headers that authenticate REST requests and the private websocket handshake.
func (s *session) headers() http.Header {
	return http.Header{"Cookie": {s.cookie}, "X-Grvt-Account-Id": {s.accountID}}
}

// parseLogin extracts the session from a login response (Set-Cookie gravity + X-Grvt-Account-Id).
func parseLogin(rsp *http.Response, now time.Time) (*session, *errs.Error) {
	var cookie *http.Cookie
	for _, c := range rsp.Cookies() {
		if c.Name == "gravity" {
			cookie = c
		}
	}
	accID := rsp.Header.Get("X-Grvt-Account-Id")
	if cookie == nil || accID == "" {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "grvt login: response lacks the gravity cookie or X-Grvt-Account-Id")
	}
	expire := cookie.Expires
	if expire.IsZero() {
		expire = now.Add(time.Hour)
	}
	return &session{cookie: "gravity=" + cookie.Value, accountID: accID, expire: expire}, nil
}

// session returns the live session of an account, logging in when absent or about to expire.
func (e *Grvt) session(accName string) (*session, *errs.Error) {
	accName, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return nil, err
	}
	return e.sessions.Get(accName, (*session).valid, func() (*session, *errs.Error) { return e.login(creds.ApiKey) })
}

func (e *Grvt) dropSession(accName string) {
	if acc, err := e.GetAccount(accName); err == nil {
		e.sessions.Delete(acc.Name)
	}
}

func (e *Grvt) login(apiKey string) (*session, *errs.Error) {
	body, _ := json.Marshal(map[string]string{"api_key": apiKey})
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, e.GetHost(HostEdge)+loginPath, bytes.NewReader(body))
	if err != nil {
		return nil, errs.New(errs.CodeInvalidRequest, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", "rm=true;") // documented login header: asks for a long lived cookie
	rsp, err := e.HttpClient.Do(req)
	if err != nil {
		return nil, errs.New(errs.CodeNetFail, err)
	}
	defer rsp.Body.Close()
	data, _ := io.ReadAll(rsp.Body)
	if rsp.StatusCode >= 400 {
		// only a client error speaks about the key: a throttled or failing login says nothing about the credentials
		code := errs.CodeAccKeyError
		switch {
		case rsp.StatusCode == http.StatusTooManyRequests || rsp.StatusCode == http.StatusTeapot:
			code = errs.CodeRateLimit
		case rsp.StatusCode == http.StatusRequestTimeout:
			code = errs.CodeTimeout
		case rsp.StatusCode >= http.StatusInternalServerError:
			code = errs.CodeServerError
		}
		// rejections are {"status":"failure","error":"Invalid Credentials"} (testnet) or the code/message form
		var eb struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if json.Unmarshal(data, &eb) == nil && (eb.Code != 0 || eb.Error != "") {
			return nil, errs.NewMsg(code, "grvt login failed (HTTP %d): %s%s", rsp.StatusCode, eb.Message, eb.Error)
		}
		return nil, errs.NewMsg(code, "grvt login failed (HTTP %d)", rsp.StatusCode)
	}
	return parseLogin(rsp, time.Now())
}

// subAccount returns the trading sub account id of the account.
func (e *Grvt) subAccount(accName string) (string, *errs.Error) {
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return "", err
	}
	return creds.UID, nil
}

// auth sends every request as a JSON body with sorted keys ("{}" when empty); private ones carry the session cookie
// and the trading sub account.
func (e *Grvt) auth(r *banexg.Req) *errs.Error {
	r.Header = http.Header{"Content-Type": {"application/json"}}
	if r.Creds != nil {
		sess, err := e.session(r.AccName)
		if err != nil {
			return err
		}
		if _, ok := r.Params["sub_account_id"]; !ok {
			r.Params["sub_account_id"] = r.Creds.UID
		}
		for k, v := range sess.headers() {
			r.Header[k] = v
		}
	}
	raw, _ := json.Marshal(r.Params)
	r.Body = string(raw)
	return nil
}

// callPrivate requests a private endpoint; an expired session (401) is renewed once.
func (e *Grvt) callPrivate(caller, method string, params map[string]interface{}) (string, *errs.Error) {
	text, err := e.CallApi(caller, method, params)
	if err != nil && err.Code == errs.CodeUnauthorized {
		e.dropSession(e.GetAccName(params))
		return e.CallApi(caller, method, params)
	}
	return text, err
}
