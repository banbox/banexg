package zerodha

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// SessionChecksum is the checksum of the session exchange: hex SHA-256 of api_key + request_token + api_secret.
func SessionChecksum(apiKey, requestToken, apiSecret string) string {
	sum := sha256.Sum256([]byte(apiKey + requestToken + apiSecret))
	return hex.EncodeToString(sum[:])
}

// LoginURL is the page the user logs in at; it redirects to the registered redirect URL with a request_token that
// GenerateSession exchanges for the access token (valid until 06:00 IST of the next day).
func (e *Zerodha) LoginURL(params map[string]interface{}) (string, *errs.Error) {
	_, creds, err := e.GetAccountCreds(e.GetAccName(params))
	if err != nil {
		return "", err
	}
	return e.GetHost(HostWww) + "/connect/login?" + url.Values{"v": {apiVersion}, "api_key": {creds.ApiKey}}.Encode(), nil
}

// SetAccessToken sets the access token of an account, overriding the Token credential.
func (e *Zerodha) SetAccessToken(accessToken string, params map[string]interface{}) *errs.Error {
	name, _, err := e.GetAccountCreds(e.GetAccName(params))
	if err != nil {
		return err
	}
	e.tokens.Store(name, accessToken)
	return nil
}

// GenerateSession exchanges the request_token of the login redirect for an access token (the Secret credential is
// the api_secret) and keeps it for the account.
func (e *Zerodha) GenerateSession(requestToken string, params map[string]interface{}) (*Session, *errs.Error) {
	name, creds, err := e.GetAccountCreds(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	if creds.Secret == "" || requestToken == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "GenerateSession needs the request token and the api secret (Secret credential)")
	}
	data, err := e.RequestData("GenerateSession", MethodSession, map[string]interface{}{
		banexg.ParamAccount: name, "api_key": creds.ApiKey, "request_token": requestToken,
		"checksum": SessionChecksum(creds.ApiKey, requestToken, creds.Secret)})
	if err != nil {
		return nil, err
	}
	var ses Session
	if err = utils.UnmarshalTo(data, &ses); err != nil {
		return nil, err
	}
	if ses.AccessToken == "" {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "session response has no access_token")
	}
	return &ses, e.SetAccessToken(ses.AccessToken, map[string]interface{}{banexg.ParamAccount: name})
}

// accessToken returns the token of an account: the one set at run time, else the Token credential.
func (e *Zerodha) accessToken(name string, creds *banexg.Credential) string {
	if tok, ok := e.tokens.Load(name); ok && tok != "" {
		return tok.(string)
	}
	return creds.Token
}

// split leaves every parameter in Req.Params: queries and form bodies repeat list keys.
func split(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	return nil, params
}

// makeAuth builds requests: "Authorization: token api_key:access_token", form encoded bodies for POST and PUT, query
// strings for GET and DELETE.
func makeAuth(e *Zerodha) banexg.FuncAuth {
	return func(r *banexg.Req) *errs.Error {
		r.Header.Del("Accept")
		r.Header.Del("Content-Type")
		r.Header.Set("X-Kite-Version", apiVersion)
		r.Body = ""
		if len(r.Params) > 0 {
			if r.Api.Method == http.MethodPost || r.Api.Method == http.MethodPut {
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.Body = utils.EncodeQuery(r.Params)
			} else {
				r.Query = utils.EncodeQuery(r.Params)
			}
		}
		if r.Creds == nil {
			return nil
		}
		tok := e.accessToken(r.AccName, r.Creds)
		if tok == "" {
			return errs.NewMsg(errs.CodeCredsRequired, "access token required: set the Token credential, SetAccessToken or GenerateSession")
		}
		r.Header.Set("Authorization", "token "+r.Creds.ApiKey+":"+tok)
		return nil
	}
}

// unwrap returns the data of the response envelope; the instruments dump is CSV.
func unwrap(api *banexg.Entry, content string) (string, *errs.Error) {
	if api.More["csv"] == true {
		return content, nil
	}
	var rsp envelope
	if err := utils.UnmarshalTo([]byte(content), &rsp); err != nil {
		return "", err
	}
	if rsp.Status == "error" {
		return "", errs.NewMsg(errs.CodeExchangeError, "%s: %s", rsp.ErrorType, rsp.Message)
	}
	return string(rsp.Data), nil
}
