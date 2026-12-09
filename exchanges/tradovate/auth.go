package tradovate

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	renewBefore = 10 * time.Minute // access tokens last 80 minutes; renewal is limited to 15 per hour
	maxPenalty  = 60               // seconds a request waits for a time penalty to pass before it is retried
)

// token is the session of one credential account.
type token struct {
	access, md string
	exp        time.Time
	userID     int64
}

// opt reads an adapter option of the account: the account's credential map first, then the exchange options.
func (e *Tradovate) opt(acc *banexg.Account, key, def string) string {
	return utils.GetMapVal(acc.Data, key, utils.GetMapVal(e.Options, key, def))
}

// loginBody builds the access token request. cid is sent as a number when it is one (the official examples do),
// the secret and client id are omitted when unset.
func (e *Tradovate) loginBody(acc *banexg.Account) map[string]interface{} {
	c := acc.Creds
	dev := e.opt(acc, OptDeviceID, "")
	if dev == "" {
		sum := sha1.Sum([]byte("banexg|" + c.ApiKey))
		dev = hex.EncodeToString(sum[:8])
	}
	body := map[string]interface{}{"name": c.ApiKey, "password": c.Password, "deviceId": dev,
		"appId": e.opt(acc, OptAppID, "banexg"), "appVersion": e.opt(acc, OptAppVersion, "1.0")}
	if c.Secret != "" {
		body["sec"] = c.Secret
	}
	if cid := e.opt(acc, OptCid, ""); cid != "" {
		if n, err := strconv.ParseInt(cid, 10, 64); err == nil {
			body["cid"] = n
		} else {
			body["cid"] = cid
		}
	}
	return body
}

type tokenRsp struct {
	AccessToken   string `json:"accessToken"`
	MdAccessToken string `json:"mdAccessToken"`
	Expiration    string `json:"expirationTime"`
	UserID        int64  `json:"userId"`
}

func (r *tokenRsp) token() (*token, *errs.Error) {
	exp := time.UnixMilli(utils.ParseTimeMs(r.Expiration))
	if r.AccessToken == "" || r.Expiration == "" || exp.Before(time.Now()) {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "access token response without a valid token")
	}
	md := r.MdAccessToken
	if md == "" {
		md = r.AccessToken
	}
	return &token{access: r.AccessToken, md: md, exp: exp, userID: r.UserID}, nil
}

// send requests one endpoint without retrying on authorization or penalties. tok is the access token ("" none).
func (a *acct) send(method string, params map[string]interface{}, tok string) (string, *errs.Error) {
	args := utils.SafeParams(params)
	args[banexg.ParamAccount] = a.name
	if tok != "" {
		args[paramToken] = tok
	}
	// The root retry loop would sleep 30s+ on rate limits; penalties and 429s are handled by the callers, so only
	// network failures of read requests are retried here (never trading requests).
	reads := !a.e.Apis[method].Risky
	var res *banexg.HttpRes
	for try := 0; try < 2; try++ {
		res = a.e.RequestApiRetryAdv(context.Background(), method, args, 0, false, false)
		if res.Error == nil || !reads || res.Error.Code != errs.CodeNetFail {
			break
		}
		time.Sleep(time.Second)
	}
	if res.Error != nil {
		return "", res.Error
	}
	return res.Content, nil
}

// token returns a valid session: renewed shortly before it expires, a new login when there is none.
func (a *acct) token() (*token, *errs.Error) {
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	a.mu.Lock()
	cur := a.tok
	a.mu.Unlock()
	if cur != nil && time.Until(cur.exp) > renewBefore {
		return cur, nil
	}
	var t *token
	var err *errs.Error
	if cur != nil && time.Until(cur.exp) > 0 {
		if t, err = a.renew(cur); err != nil {
			t = nil // the session was lost: log in again
		}
	}
	if t == nil {
		if t, err = a.login(); err != nil {
			return nil, err
		}
	}
	a.mu.Lock()
	a.tok = t
	a.mu.Unlock()
	return t, nil
}

func (a *acct) renew(cur *token) (*token, *errs.Error) {
	raw, err := a.send(MethodRenew, nil, cur.access)
	if err != nil {
		return nil, err
	}
	var r tokenRsp
	if err = utils.UnmarshalTo([]byte(raw), &r); err != nil {
		return nil, err
	}
	return r.token()
}

func (a *acct) login() (*token, *errs.Error) {
	if _, _, err := a.e.GetAccountCreds(a.name); err != nil {
		return nil, err
	}
	acc, err := a.e.GetAccount(a.name)
	if err != nil {
		return nil, err
	}
	body := a.e.loginBody(acc)
	raw, err := a.waitPenalty(func(extra map[string]interface{}) (string, *errs.Error) {
		args := utils.SafeParams(body)
		for k, v := range extra {
			args[k] = v
		}
		return a.send(MethodAuth, args, "")
	})
	if err != nil {
		return nil, err
	}
	var r tokenRsp
	if err = utils.UnmarshalTo([]byte(raw), &r); err != nil {
		return nil, err
	}
	return r.token()
}

// waitPenalty runs do; when the answer is a time penalty without captcha it waits the penalty and runs do once
// more with the ticket in extra. Captcha penalties and long waits are returned as rate limit errors.
func (a *acct) waitPenalty(do func(extra map[string]interface{}) (string, *errs.Error)) (string, *errs.Error) {
	raw, err := do(nil)
	pen, ok := penaltyFrom(err)
	if !ok || pen.Captcha || pen.Time > maxPenalty {
		return raw, err
	}
	time.Sleep(time.Duration(pen.Time * float64(time.Second)))
	return do(map[string]interface{}{"p-ticket": pen.Ticket})
}

func penaltyFrom(err *errs.Error) (*penalty, bool) {
	if err == nil {
		return nil, false
	}
	p, ok := err.Data.(*penalty)
	return p, ok
}

// invalidate drops the session when it is still the current one (a request was rejected as unauthorized).
func (a *acct) invalidate(t *token) {
	a.mu.Lock()
	if a.tok == t {
		a.tok = nil
	}
	a.mu.Unlock()
}

// call requests an endpoint with the session token, logging in again once when the token is rejected and
// waiting out a time penalty once. The body is decoded into out when it is not nil.
func (a *acct) call(method string, params map[string]interface{}, out interface{}) *errs.Error {
	var raw string
	var err *errs.Error
	for try := 0; try < 2; try++ {
		var t *token
		if t, err = a.token(); err != nil {
			return err
		}
		raw, err = a.waitPenalty(func(extra map[string]interface{}) (string, *errs.Error) {
			args := utils.SafeParams(params)
			for k, v := range extra {
				args[k] = v
			}
			return a.send(method, args, t.access)
		})
		if err == nil || err.Code != errs.CodeUnauthorized {
			break
		}
		a.invalidate(t)
	}
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return utils.UnmarshalTo([]byte(raw), out)
}

// ids joins ids for the "masterids" / "ids" query parameters.
func ids(list []int64) string {
	b, _ := json.Marshal(list)
	return string(b[1 : len(b)-1])
}
