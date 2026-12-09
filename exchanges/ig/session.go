package ig

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// session is the login state of one credential account. v2 logins carry CST / X-SECURITY-TOKEN (valid 6 hours,
// extended up to 72 hours while in use); v3 logins carry an OAuth access token (about 60 seconds) and a refresh token.
type session struct {
	cst, xst        string
	access, refresh string
	expire          time.Time // access token expiry (v3 only)
	accountID       string
	lsURL           string // Lightstreamer endpoint
	currency        string
}

// tokenInvalid marks the Data of 401 errors caused by an expired or unknown session token.
type tokenInvalid struct{}

func (e *IG) session(acc string) *session {
	v, _ := e.sessions.Load(acc)
	s, _ := v.(*session)
	return s
}

func (e *IG) setSession(acc string, s *session) {
	if s == nil {
		e.sessions.Delete(acc)
	} else {
		e.sessions.Store(acc, s)
	}
}

func (e *IG) useOAuth() bool { return utils.GetMapVal(e.Options, OptOAuth, false) }

// auth adds the API key, the endpoint version and the session tokens of the account.
func (e *IG) auth(r *banexg.Req) *errs.Error {
	r.Header.Set("X-IG-API-KEY", r.Creds.ApiKey)
	r.Header.Set("Version", utils.GetMapVal(r.Api.More, "ver", "1"))
	r.Header.Set("Accept", "application/json; charset=UTF-8")
	r.Header.Set("Content-Type", "application/json; charset=UTF-8")
	if !utils.GetMapVal(r.Api.More, "noToken", false) {
		s := e.session(r.AccName)
		if s == nil {
			return errs.NewMsg(errs.CodeUnauthorized, "ig session not established")
		}
		if s.access != "" {
			r.Header.Set("Authorization", "Bearer "+s.access)
			r.Header.Set("IG-ACCOUNT-ID", s.accountID)
		} else {
			r.Header.Set("CST", s.cst)
			r.Header.Set("X-SECURITY-TOKEN", s.xst)
		}
	}
	if utils.GetMapVal(r.Api.More, "delete", false) {
		r.Header.Set("_method", "DELETE")
	}
	return nil
}

// loginReply is the union of the POST /session v2 and v3 response bodies.
type loginReply struct {
	CurrentAccountID string `json:"currentAccountId"` // v2
	AccountID        string `json:"accountId"`        // v3
	LsEndpoint       string `json:"lightstreamerEndpoint"`
	CurrencyIsoCode  string `json:"currencyIsoCode"`
	OAuth            *oauth `json:"oauthToken"`
}

type oauth struct {
	Access    string    `json:"access_token"`
	Refresh   string    `json:"refresh_token"`
	ExpiresIn utils.Num `json:"expires_in"`
}

func (o *oauth) apply(s *session) {
	s.access, s.refresh = o.Access, o.Refresh
	secs := float64(o.ExpiresIn)
	s.expire = time.Now().Add(time.Duration((secs - min(5, secs/2)) * float64(time.Second))) // renew a bit early
}

// request sends an API request without the 401 retry (session management must not recurse into itself).
func (e *IG) request(method, acc string, params map[string]interface{}) (*banexg.HttpRes, *errs.Error) {
	args := utils.SafeParams(params)
	args[banexg.ParamAccount] = acc
	res := e.RequestApiRetryAdv(context.Background(), method, args, e.RetryNum(method, e.Apis[method]), false, false)
	return res, res.Error
}

// login creates a fresh session (v2 CST tokens, or v3 OAuth tokens) without storing it, then selects the account
// Credential.UID when it differs from the default account.
func (e *IG) login(acc string, v3 bool) (*session, *errs.Error) {
	_, creds, err := e.GetAccountCreds(acc)
	if err != nil {
		return nil, err
	}
	account, err := e.GetAccount(acc)
	if err != nil {
		return nil, err
	}
	user := utils.GetMapVal(account.Data, OptUsername, utils.GetMapVal(e.Options, OptUsername, ""))
	if user == "" {
		return nil, errs.NewMsg(errs.CodeCredsRequired, "credential required [%s]", OptUsername)
	}
	method := MethodLogin
	if v3 {
		method = MethodLoginV3
	}
	body := map[string]interface{}{"identifier": user, "password": creds.Password}
	if utils.GetMapVal(e.Options, OptEncrypt, false) {
		if body["password"], err = e.encryptPassword(acc, creds.Password); err != nil {
			return nil, err
		}
		body["encryptedPassword"] = true
	}
	res, err := e.request(method, acc, body)
	if err != nil {
		return nil, err
	}
	var rsp loginReply
	if err = utils.UnmarshalTo([]byte(res.Content), &rsp); err != nil {
		return nil, err
	}
	s := &session{accountID: rsp.CurrentAccountID, lsURL: rsp.LsEndpoint, currency: rsp.CurrencyIsoCode}
	if rsp.AccountID != "" {
		s.accountID = rsp.AccountID
	}
	if v3 {
		if rsp.OAuth == nil || rsp.OAuth.Access == "" {
			return nil, errs.NewMsg(errs.CodeInvalidResponse, "ig v3 login returned no oauth token")
		}
		rsp.OAuth.apply(s)
	} else if s.cst, s.xst = res.Headers.Get("CST"), res.Headers.Get("X-SECURITY-TOKEN"); s.cst == "" || s.xst == "" {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "ig login returned no CST / X-SECURITY-TOKEN headers")
	}
	want := creds.UID
	if want == "" || want == s.accountID {
		return s, nil
	}
	if v3 { // the account travels in the IG-ACCOUNT-ID header
		s.accountID = want
		return s, nil
	}
	e.setSession(acc, s) // the switch request is signed with the new tokens
	defer e.setSession(acc, nil)
	res, err = e.request(MethodSwitchAcc, acc, map[string]interface{}{"accountId": want, "defaultAccount": false})
	if err != nil {
		return nil, err
	}
	if v := res.Headers.Get("CST"); v != "" {
		s.cst = v
	}
	if v := res.Headers.Get("X-SECURITY-TOKEN"); v != "" {
		s.xst = v
	}
	s.accountID = want
	return s, nil
}

// refreshToken renews the v3 access token (the refresh token is replaced too).
func (e *IG) refreshToken(acc string, s *session) *errs.Error {
	res, err := e.request(MethodRefresh, acc, map[string]interface{}{"refresh_token": s.refresh})
	if err != nil {
		return err
	}
	var o oauth
	if err = utils.UnmarshalTo([]byte(res.Content), &o); err != nil {
		return err
	}
	if o.Access == "" {
		return errs.NewMsg(errs.CodeInvalidResponse, "ig token refresh returned no access token")
	}
	next := *s
	o.apply(&next)
	e.setSession(acc, &next)
	return nil
}

// ensureSession returns the session of an account, logging in or refreshing the OAuth token when needed.
func (e *IG) ensureSession(acc string) (*session, *errs.Error) {
	fresh := func(s *session) bool { return s.access == "" || time.Now().Before(s.expire) }
	return e.sessions.Get(acc, fresh, func() (*session, *errs.Error) {
		if s := e.session(acc); s != nil && s.refresh != "" && e.refreshToken(acc, s) == nil {
			return e.session(acc), nil
		}
		return e.login(acc, e.useOAuth())
	})
}

// call requests an endpoint of the credential account after making sure a session exists. A rejected token
// (IG answers 401 before processing anything) triggers one new login and a repeat of the request.
func (e *IG) call(method string, params map[string]interface{}) (*banexg.HttpRes, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		if _, err = e.ensureSession(acc.Name); err != nil {
			return nil, err
		}
		res, err := e.request(method, acc.Name, params)
		if _, stale := errData(err).(tokenInvalid); stale && attempt == 0 {
			e.setSession(acc.Name, nil)
			continue
		}
		return res, err
	}
}

func errData(err *errs.Error) interface{} {
	if err == nil {
		return nil
	}
	return err.Data
}

// get is call decoding the body into out.
func (e *IG) get(method string, params map[string]interface{}, out interface{}) *errs.Error {
	res, err := e.call(method, params)
	if err != nil {
		return err
	}
	return utils.UnmarshalTo([]byte(res.Content), out)
}

// info keeps a JSON object as Info.
func info(raw []byte) *banexg.Info {
	return banexg.NewInfo(raw)
}

// encryptPassword builds the encryptedPassword login field: base64(RSA-PKCS1v15(base64(password|timeStamp))) with the
// public key of GET /session/encryptionKey.
func (e *IG) encryptPassword(acc, password string) (string, *errs.Error) {
	res, err := e.request(MethodEncKey, acc, nil)
	if err != nil {
		return "", err
	}
	var rsp struct {
		Key       string    `json:"encryptionKey"`
		TimeStamp utils.Num `json:"timeStamp"`
	}
	if err = utils.UnmarshalTo([]byte(res.Content), &rsp); err != nil {
		return "", err
	}
	der, err_ := base64.StdEncoding.DecodeString(rsp.Key)
	if err_ != nil {
		return "", errs.New(errs.CodeInvalidResponse, err_)
	}
	pub, err_ := x509.ParsePKIXPublicKey(der)
	if err_ != nil {
		return "", errs.New(errs.CodeInvalidResponse, err_)
	}
	key, ok := pub.(*rsa.PublicKey)
	if !ok {
		return "", errs.NewMsg(errs.CodeInvalidResponse, "ig encryption key is not an RSA key")
	}
	msg := base64.StdEncoding.EncodeToString([]byte(password + "|" + strconv.FormatInt(int64(rsp.TimeStamp), 10)))
	enc, err_ := rsa.EncryptPKCS1v15(rand.Reader, key, []byte(msg))
	if err_ != nil {
		return "", errs.New(errs.CodeSignFail, err_)
	}
	return base64.StdEncoding.EncodeToString(enc), nil
}
