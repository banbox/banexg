package longbridge

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	tokenKey          = "lbToken"
	oauthRefreshLead  = time.Hour          // refresh OAuth access tokens this long before expiry
	legacyRefreshLead = 7 * 24 * time.Hour // legacy tokens live 90 days
	legacyLifetime    = 90 * 24 * time.Hour
)

func stripBearer(tok string) string { return strings.TrimPrefix(tok, "Bearer ") }

// isOAuth reports whether the credentials use OAuth 2.0 bearer tokens (no app secret).
func isOAuth(c *banexg.Credential) bool { return c.Secret == "" }

// tokenOf returns the current token state of the account, initialising it from the credentials.
func (e *Longbridge) tokenOf(acc *banexg.Account) *banexg.Token {
	acc.LockData.Lock()
	defer acc.LockData.Unlock()
	if ti, ok := acc.Data[tokenKey].(*banexg.Token); ok {
		return ti
	}
	rt, _ := acc.Data[banexg.OptRefreshToken].(string)
	if rt == "" {
		rt = utils.GetMapVal(e.Options, banexg.OptRefreshToken, "")
	}
	tok := stripBearer(acc.Creds.Token)
	ti := &banexg.Token{AccessToken: tok, RefreshToken: rt, ExpiresAt: utils.JWTExpiry(tok)}
	acc.Data[tokenKey] = ti
	return ti
}

// ensureToken refreshes the account's access token when it is close to expiry (or force is set).
// OAuth accounts use the refresh_token grant; legacy API-key accounts use /v1/token/refresh. The rotated
// token only lives in memory: persist it from the banexg.OptOnToken callback.
func (e *Longbridge) ensureToken(accName string, force bool) *errs.Error {
	name, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return err
	}
	acc, _ := e.GetAccount(name)
	ti := e.tokenOf(acc)
	oauth := isOAuth(creds)
	lead := legacyRefreshLead
	if oauth {
		lead = oauthRefreshLead
	}
	e.tokLock.Lock()
	defer e.tokLock.Unlock()
	if !force && (ti.ExpiresAt == 0 || ti.ExpiresAt-e.MilliSeconds() > lead.Milliseconds()) {
		return nil
	}
	var next banexg.Token
	if oauth {
		next, err = e.refreshOAuth(name, creds, ti)
	} else {
		next, err = e.refreshLegacy(name, ti)
	}
	if err != nil {
		return err
	}
	acc.LockData.Lock()
	acc.Data[tokenKey] = &next
	acc.LockData.Unlock()
	if cb, ok := e.Options[banexg.OptOnToken].(banexg.FuncOnToken); ok {
		cb(name, next)
	}
	return nil
}

func (e *Longbridge) refreshOAuth(acc string, creds *banexg.Credential, ti *banexg.Token) (banexg.Token, *errs.Error) {
	if ti.RefreshToken == "" {
		return *ti, errs.NewMsg(errs.CodeCredsRequired, "longbridge access token expired and no RefreshToken is configured")
	}
	raw, err := e.RequestData(MethodOAuthToken, MethodOAuthToken, map[string]interface{}{
		banexg.ParamAccount: acc, "grant_type": "refresh_token", "client_id": creds.ApiKey, "refresh_token": ti.RefreshToken,
	})
	if err != nil {
		return *ti, err
	}
	var rsp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &rsp); err != nil || rsp.AccessToken == "" {
		return *ti, errs.NewMsg(errs.CodeInvalidResponse, "longbridge oauth refresh failed: %s", raw)
	}
	next := banexg.Token{AccessToken: rsp.AccessToken, RefreshToken: rsp.RefreshToken, ExpiresAt: e.MilliSeconds() + rsp.ExpiresIn*1000}
	if next.RefreshToken == "" {
		next.RefreshToken = ti.RefreshToken
	}
	return next, nil
}

func (e *Longbridge) refreshLegacy(acc string, ti *banexg.Token) (banexg.Token, *errs.Error) {
	expire := time.UnixMilli(e.MilliSeconds()).Add(legacyLifetime).UTC().Format("2006-01-02T15:04:05.000Z")
	raw, err := e.RequestData(MethodTokenRefresh, MethodTokenRefresh, map[string]interface{}{banexg.ParamAccount: acc, "expired_at": expire})
	if err != nil {
		return *ti, err
	}
	var rsp struct {
		Token     string `json:"token"`
		ExpiredAt string `json:"expired_at"`
	}
	if err_ := json.Unmarshal(raw, &rsp); err_ != nil || rsp.Token == "" {
		return *ti, errs.NewMsg(errs.CodeInvalidResponse, "longbridge token refresh failed: %s", string(raw))
	}
	exp, _ := time.Parse(time.RFC3339, rsp.ExpiredAt)
	return banexg.Token{AccessToken: rsp.Token, ExpiresAt: exp.UnixMilli()}, nil
}

// split leaves every parameter in Req.Params: the query repeats list keys and the OAuth endpoint takes a form.
func split(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	return nil, params
}

func makeAuth(e *Longbridge) banexg.FuncAuth {
	return func(r *banexg.Req) *errs.Error {
		switch {
		case r.Api.More["form"] == true:
			form := url.Values{}
			for k, v := range r.Params {
				form.Set(k, fmt.Sprint(v))
			}
			r.Body = form.Encode()
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		case r.Api.Method == "GET" || r.Api.Method == "DELETE":
			r.Query, r.Body = utils.EncodeQuery(r.Params), ""
			r.Header.Del("Content-Type")
		case r.Body != "":
			r.Header.Set("Content-Type", "application/json; charset=utf-8")
		}
		if r.Creds == nil {
			return nil
		}
		acc, err := e.GetAccount(r.AccName)
		if err != nil {
			return err
		}
		tok := e.tokenOf(acc).AccessToken
		r.Header.Set("x-api-key", r.Creds.ApiKey)
		if strings.HasPrefix(tok, "us_") {
			r.Header.Set("x-dc-region", "us")
		} else {
			r.Header.Set("x-dc-region", "ap")
		}
		if isOAuth(r.Creds) {
			r.Header.Set("Authorization", "Bearer "+tok)
		} else {
			ts := strconv.FormatInt(r.TS/1000, 10)
			r.Header.Set("Authorization", tok)
			r.Header.Set("x-timestamp", ts)
			r.Header.Set("x-api-signature", signature(r.Creds.Secret, r.Api.Method, r.Path(), r.Query, tok, r.Creds.ApiKey, ts, []byte(r.Body)))
		}
		return nil
	}
}
