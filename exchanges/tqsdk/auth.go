package tqsdk

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// The OAuth client of the open source tqsdk-python (tqsdk/auth.py, Apache-2.0). It is public, not a user secret.
const (
	oauthClientID     = "shinny_tq"
	oauthClientSecret = "be30b9f4-6862-488a-99ad-21bde0400081"
)

// token is the OAuth session of a Shinny (信易/快期) account.
type token struct {
	access, refresh string
	exp             time.Time
	sub             string // account id of the Shinny user; also the user id of the simulated trading account
	features        []string
	accounts        []string // futures accounts bound to this Shinny account
}

func (t *token) has(feature string) bool { return slices.Contains(t.features, feature) }

type jwtClaims struct {
	Exp    int64  `json:"exp"`
	Sub    string `json:"sub"`
	Grants struct {
		Features []string `json:"features"`
		Accounts []string `json:"accounts"`
	} `json:"grants"`
}

// parseToken fills a token from an OAuth token response; the grants are read from the unverified JWT payload.
func parseToken(body string) (*token, *errs.Error) {
	var rsp struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if err := json.Unmarshal([]byte(body), &rsp); err != nil || rsp.Access == "" {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "invalid token response")
	}
	parts := strings.Split(rsp.Access, ".")
	if len(parts) != 3 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "invalid access token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errs.New(errs.CodeInvalidResponse, err)
	}
	var c jwtClaims
	if err = json.Unmarshal(payload, &c); err != nil {
		return nil, errs.New(errs.CodeInvalidResponse, err)
	}
	return &token{access: rsp.Access, refresh: rsp.Refresh, exp: time.Unix(c.Exp, 0), sub: c.Sub,
		features: c.Grants.Features, accounts: c.Grants.Accounts}, nil
}

// accessToken returns a valid token of a credential account (ApiKey is the Shinny user name, Secret its
// password), logging in or refreshing when needed.
func (e *TqSdk) accessToken(accName string) (*token, *errs.Error) {
	accName, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return nil, err
	}
	e.authLock.Lock()
	defer e.authLock.Unlock()
	tk := e.tokens[accName]
	if tk != nil && time.Until(tk.exp) > time.Minute {
		return tk, nil
	}
	login := func() (string, *errs.Error) {
		return e.CallApi("accessToken", MethodToken, map[string]interface{}{"client_id": oauthClientID,
			"client_secret": oauthClientSecret, "grant_type": "password", "username": creds.ApiKey, "password": creds.Secret})
	}
	var body string
	if tk != nil && tk.refresh != "" {
		body, err = e.CallApi("accessToken", MethodToken, map[string]interface{}{"client_id": oauthClientID,
			"client_secret": oauthClientSecret, "grant_type": "refresh_token", "refresh_token": tk.refresh})
		if err != nil { // refresh token expired: log in again
			body, err = login()
		}
	} else {
		body, err = login()
	}
	if err != nil {
		return nil, err
	}
	if tk, err = parseToken(body); err != nil {
		return nil, err
	}
	e.tokens[accName] = tk
	return tk, nil
}

// mapApiError maps failed HTTP responses of the account service (OAuth errors are JSON with an "error" field).
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp struct {
		Error string `json:"error"`
		Desc  string `json:"error_description"`
	}
	_ = json.Unmarshal([]byte(content), &rsp)
	msg := strings.TrimSpace(rsp.Error + " " + rsp.Desc)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusBadRequest && rsp.Error == "invalid_grant":
		return errs.NewMsg(errs.CodeUnauthorized, "tqsdk auth failed: %s", msg)
	case status == http.StatusForbidden:
		return errs.NewMsg(errs.CodeForbidden, "tqsdk forbidden: %s", msg)
	case status == http.StatusTooManyRequests:
		return errs.NewMsg(errs.CodeRateLimit, "tqsdk rate limit")
	}
	return nil
}

// mdURL is the market data websocket: the Hosts override "md", else the name service answer.
func (e *TqSdk) mdURL(tk *token) (string, *errs.Error) {
	if u := e.GetHost(HostMd); u != "" {
		return u, nil
	}
	body, err := e.CallApi("mdURL", MethodNs, map[string]interface{}{"stock": "false", "backtest": "false", paramToken: tk.access})
	if err != nil {
		return "", err
	}
	var rsp struct {
		MdURL string `json:"mdurl"`
	}
	if err_ := json.Unmarshal([]byte(body), &rsp); err_ != nil || rsp.MdURL == "" {
		return "", errs.NewMsg(errs.CodeInvalidResponse, "name service returned no mdurl: %s", body)
	}
	return rsp.MdURL, nil
}

// brokerInfo is one entry of the broker file files.shinnytech.com/{broker}.json.
type brokerInfo struct {
	Env      string   `json:"trade_environment"`
	Category []string `json:"category"`
	URL      string   `json:"url"`
	Type     string   `json:"broker_type"`
}

// tdURL resolves the trading gateway of a broker.
func (e *TqSdk) tdURL(tk *token, broker, accountID, user string) (string, *errs.Error) {
	body, err := e.CallApi("tdURL", MethodBroker, map[string]interface{}{
		"broker": broker, "account_id": accountID, "auth": user, paramToken: tk.access})
	if err != nil {
		return "", errs.NewMsg(errs.CodeParamInvalid, "broker %q is not supported by tqsdk: %s", broker, err.Short())
	}
	var rsp map[string]*brokerInfo
	if err_ := json.Unmarshal([]byte(body), &rsp); err_ != nil || rsp[broker] == nil {
		return "", errs.NewMsg(errs.CodeInvalidResponse, "invalid broker file of %q", broker)
	}
	info := rsp[broker]
	if !slices.Contains(info.Category, "TQ") {
		return "", errs.NewMsg(errs.CodeNotSupport, "broker %q does not support tqsdk logins", broker)
	}
	if info.Type != "" && info.Type != "FUTURE" {
		return "", errs.NewMsg(errs.CodeNotSupport, "broker %q is a %s account, only FUTURE is supported", broker, info.Type)
	}
	return info.URL, nil
}

// bindAccount binds a futures account to the Shinny account when it is not bound yet (a Shinny account holds
// at most 3); the token is dropped so the next login carries the new grant.
func (e *TqSdk) bindAccount(accName string, tk *token, accountID string) *errs.Error {
	if slices.Contains(tk.accounts, accountID) {
		return nil
	}
	if _, err := e.CallApi("bindAccount", MethodAddAccount, map[string]interface{}{"account_id": accountID, paramToken: tk.access}); err != nil {
		return errs.NewMsg(errs.CodeAccountRestricted, "bind futures account %s failed (a Shinny account allows 3): %s", accountID, err.Short())
	}
	e.authLock.Lock()
	tk.exp = time.Time{} // force a refresh: the refresh grant returns the updated accounts
	e.authLock.Unlock()
	return nil
}

// tdTarget describes what a trading connection logs in with.
type tdTarget struct {
	broker, user, password string // futures broker id, account and password
	sim                    bool   // the Shinny simulated account: user and password are derived from the token
}

// tdTargetOf reads the futures account of a credential account: Creds UID is the futures account, Password its
// password and the Creds key broker_id the broker. Env "test" or broker 快期模拟 selects the simulated account.
func (e *TqSdk) tdTargetOf(accName string, tk *token) (*tdTarget, *errs.Error) {
	acc, err := e.GetAccount(accName)
	if err != nil {
		return nil, err
	}
	broker := utils.GetMapVal(acc.Data, DataBrokerID, utils.GetMapVal(e.Options, DataBrokerID, ""))
	if broker == "" && e.Hosts.TestNet {
		broker = BrokerSim
	}
	if broker == "" {
		return nil, errs.NewMsg(errs.CodeParamRequired, "broker_id is required; set Env=test or broker_id=%q for the simulated account", BrokerSim)
	}
	if broker == BrokerSim {
		return &tdTarget{broker: BrokerSim, user: tk.sub, password: tk.sub, sim: true}, nil
	}
	if acc.Creds.UID == "" || acc.Creds.Password == "" {
		return nil, errs.NewMsg(errs.CodeCredsRequired, "UID (futures account) and Password are required for broker %q", broker)
	}
	return &tdTarget{broker: broker, user: acc.Creds.UID, password: acc.Creds.Password}, nil
}
