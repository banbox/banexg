package saxo

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// Saxo access tokens are bearer tokens. The 24 hour developer token and tokens of the OAuth2 flows are
// handed to the adapter as Credential.Token; with a refresh token (banexg.OptRefreshToken), the app key
// (Credential.ApiKey) and app secret (Credential.Secret) the adapter refreshes them itself:
// before they expire (when the expiry is known) and once after a 401 answer.

const dataTokenExp = "saxo.tokenExp" // Account.Data: access token expiry in unix ms, 0 when unknown

const refreshAheadMS = 60_000

// accessToken returns the current access token of an account.
func (e *Saxo) accessToken(accName string) (string, *errs.Error) {
	e.tokenLock.Lock()
	defer e.tokenLock.Unlock()
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return "", err
	}
	return creds.Token, nil
}

// refreshToken is the current refresh token of an account: Account.Data (where rotated ones are kept), else the option.
func (e *Saxo) refreshToken(accData map[string]interface{}) string {
	if v, ok := accData[banexg.OptRefreshToken].(string); ok && v != "" {
		return v
	}
	return utils.GetMapVal(e.Options, banexg.OptRefreshToken, "")
}

// ensureToken refreshes the access token of the account when it is about to expire (failed == "") or was
// rejected by the server (failed is the rejected token; nothing happens when it was already replaced).
func (e *Saxo) ensureToken(accName, failed string) *errs.Error {
	e.tokenLock.Lock()
	defer e.tokenLock.Unlock()
	acc, err := e.GetAccount(accName)
	if err != nil {
		return err
	}
	creds := acc.Creds
	if creds == nil || creds.Token == "" {
		return errs.NewMsg(errs.CodeCredsRequired, "saxo access token (Token) required")
	}
	acc.LockData.Lock()
	exp, known := acc.Data[dataTokenExp].(int64)
	if !known {
		exp = utils.JWTExpiry(creds.Token)
		acc.Data[dataTokenExp] = exp
	}
	refresh := e.refreshToken(acc.Data)
	acc.LockData.Unlock()
	if failed != "" {
		if creds.Token != failed {
			return nil // another call refreshed it already
		}
	} else if exp == 0 || exp-e.MilliSeconds() > refreshAheadMS {
		return nil
	}
	if refresh == "" || creds.ApiKey == "" || creds.Secret == "" {
		if failed != "" {
			return errs.NewMsg(errs.CodeUnauthorized, "access token rejected; a refresh needs %s, ApiKey (app key) and "+
				"ApiSecret (app secret)", banexg.OptRefreshToken)
		}
		return nil
	}
	tok, err := e.requestToken(creds.ApiKey, creds.Secret, refresh)
	if err != nil {
		return err
	}
	creds.Token = tok.AccessToken
	if tok.RefreshToken != "" {
		refresh = tok.RefreshToken
	}
	exp = e.MilliSeconds() + tok.ExpiresIn*1000
	acc.LockData.Lock()
	acc.Data[dataTokenExp], acc.Data[banexg.OptRefreshToken] = exp, refresh
	acc.LockData.Unlock()
	if cb, ok := e.Options[banexg.OptOnToken].(banexg.FuncOnToken); ok {
		cb(acc.Name, banexg.Token{AccessToken: creds.Token, RefreshToken: refresh, ExpiresAt: exp})
	}
	go e.reauthStream(acc.Name)
	return nil
}

type tokenRsp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

// requestToken exchanges a refresh token (grant_type=refresh_token, HTTP Basic client authentication).
func (e *Saxo) requestToken(appKey, secret, refresh string) (*tokenRsp, *errs.Error) {
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}
	if uri := utils.GetMapVal(e.Options, OptRedirectUri, ""); uri != "" {
		form.Set("redirect_uri", uri)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.GetHost(HostAuth)+"/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errs.New(errs.CodeInvalidRequest, err)
	}
	req.SetBasicAuth(appKey, secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rsp, err := e.HttpClient.Do(req)
	if err != nil {
		return nil, errs.New(errs.CodeNetFail, err)
	}
	defer rsp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(rsp.Body, 1<<20))
	if rsp.StatusCode != http.StatusOK {
		log.Warn("saxo token refresh rejected", zap.Int("status", rsp.StatusCode))
		return nil, errs.NewMsg(errs.CodeUnauthorized, "saxo token refresh failed: HTTP %d", rsp.StatusCode)
	}
	var tok tokenRsp
	if err_ := utils.UnmarshalTo(body, &tok); err_ != nil {
		return nil, err_
	}
	if tok.AccessToken == "" {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "saxo token response has no access_token")
	}
	return &tok, nil
}
