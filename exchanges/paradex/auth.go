package paradex

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain/stark"
	"github.com/banbox/banexg/utils"
)

// acct is the signing identity of an account: the Stark key and the Paradex (L2) account it trades for.
// A subkey signs for the main account, so the address is not derived from the key.
type acct struct {
	name    string
	priv    *big.Int
	pub     *big.Int
	address *big.Int
}

func (a *acct) addrHex() string { return "0x" + a.address.Text(16) }
func (a *acct) pubHex() string  { return "0x" + a.pub.Text(16) }

// token is a JWT with its expiry.
type token struct {
	jwt    string
	expire time.Time
}

func (t *token) fresh() bool {
	return t != nil && time.Now().Add(jwtRefreshGap).Before(t.expire)
}

// jwtExpiry reads the exp claim of a JWT; zero when it cannot be read.
func jwtExpiry(jwt string) time.Time {
	if ms := utils.JWTExpiry(jwt); ms > 0 {
		return time.UnixMilli(ms)
	}
	return time.Time{}
}

// chainID returns the starknet chain id of the environment (cached).
func (e *Paradex) chainID() (string, *errs.Error) {
	e.cfgLock.Lock()
	defer e.cfgLock.Unlock()
	if e.chain != "" {
		return e.chain, nil
	}
	var cfg SystemConfig
	if err := e.publicGet("system/config", nil, &cfg); err != nil {
		return "", err
	}
	if cfg.StarknetChainID == "" {
		return "", errs.NewMsg(errs.CodeInvalidResponse, "paradex system config lacks starknet_chain_id")
	}
	e.chain = cfg.StarknetChainID
	return e.chain, nil
}

// publicGet reads a public endpoint directly: it is used inside request signing, which must not re-enter
// the rate limited request pipeline.
func (e *Paradex) publicGet(path string, query map[string]interface{}, out interface{}) *errs.Error {
	reqUrl := e.GetHost(HostApi) + "/" + path
	if len(query) > 0 {
		reqUrl += "?" + utils.EncodeQuery(query)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, reqUrl, nil)
	if err != nil {
		return errs.New(errs.CodeInvalidRequest, err)
	}
	rsp, err := e.HttpClient.Do(req)
	if err != nil {
		return errs.New(errs.CodeNetFail, err)
	}
	defer rsp.Body.Close()
	data, _ := io.ReadAll(rsp.Body)
	if rsp.StatusCode >= 400 {
		if perr := mapHTTPError(nil, rsp.StatusCode, string(data)); perr != nil {
			return perr
		}
		return errs.NewMsg(errs.CodeServerError, "paradex GET %s failed (HTTP %d)", path, rsp.StatusCode)
	}
	return utils.UnmarshalTo(data, out)
}

func parseFelt(s, what string) (*big.Int, *errs.Error) { return stark.ParseHex("paradex", what, s) }

// account resolves the signing identity of a named account. Credentials: Secret = Stark (L2) private key of
// the account or of a registered subkey, UID = address of the Paradex account (required for a subkey, looked
// up from the public key when empty).
func (e *Paradex) account(accName string) (*acct, *errs.Error) {
	accName, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return nil, err
	}
	return e.accts.Get(accName, nil, func() (*acct, *errs.Error) { return e.resolveAccount(accName, creds) })
}

func (e *Paradex) resolveAccount(accName string, creds *banexg.Credential) (a *acct, err *errs.Error) {
	a = &acct{name: accName}
	if a.priv, a.pub, err = stark.ParseKey("paradex", creds.Secret); err != nil {
		return nil, err
	}
	if creds.UID != "" {
		if a.address, err = parseFelt(creds.UID, "UID"); err != nil {
			return nil, err
		}
	} else {
		var ob Onboarding
		query := map[string]interface{}{"account_signer_type": "starknet", "public_key": a.pubHex()}
		if err = e.publicGet("onboarding", query, &ob); err != nil {
			return nil, err
		}
		if a.address, err = parseFelt(ob.Address, "account address"); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// jwt returns a live token of the account, signing in when absent or about to expire.
func (e *Paradex) jwt(accName string) (string, *errs.Error) {
	a, err := e.account(accName)
	if err != nil {
		return "", err
	}
	t, err := e.tokens.Get(a.name, (*token).fresh, func() (*token, *errs.Error) { return e.login(a) })
	if err != nil {
		return "", err
	}
	return t.jwt, nil
}

func (e *Paradex) dropToken(accName string) {
	if acc, err := e.GetAccount(accName); err == nil {
		e.tokens.Delete(acc.Name)
	}
}

// authHeaders signs the auth request of an account.
func (e *Paradex) authHeaders(a *acct, now time.Time) (http.Header, *errs.Error) {
	chain, err := e.chainID()
	if err != nil {
		return nil, err
	}
	ts := now.Unix()
	exp := ts + int64(sigTTL/time.Second)
	sig, serr := signTyped(authTypedData(chain, ts, exp), a.address, a.priv)
	if serr != nil {
		return nil, errs.New(errs.CodeSignFail, serr)
	}
	return http.Header{
		"PARADEX-STARKNET-ACCOUNT":     {a.addrHex()},
		"PARADEX-STARKNET-SIGNATURE":   {sig},
		"PARADEX-TIMESTAMP":            {strconv.FormatInt(ts, 10)},
		"PARADEX-SIGNATURE-EXPIRATION": {strconv.FormatInt(exp, 10)},
		"Content-Type":                 {"application/json"},
	}, nil
}

func (e *Paradex) login(a *acct) (*token, *errs.Error) {
	headers, err := e.authHeaders(a, time.UnixMilli(e.VenueMilliSeconds()))
	if err != nil {
		return nil, err
	}
	req, rerr := http.NewRequestWithContext(context.Background(), http.MethodPost, e.GetHost(HostApi)+"/"+authPath+a.pubHex(), bytes.NewReader(nil))
	if rerr != nil {
		return nil, errs.New(errs.CodeInvalidRequest, rerr)
	}
	req.Header = headers
	rsp, rerr := e.HttpClient.Do(req)
	if rerr != nil {
		return nil, errs.New(errs.CodeNetFail, rerr)
	}
	defer rsp.Body.Close()
	data, _ := io.ReadAll(rsp.Body)
	if rsp.StatusCode >= 400 {
		if perr := mapHTTPError(nil, rsp.StatusCode, string(data)); perr != nil {
			return nil, perr
		}
		return nil, errs.NewMsg(errs.CodeAccKeyError, "paradex login failed (HTTP %d)", rsp.StatusCode)
	}
	var out struct {
		JwtToken string `json:"jwt_token"`
	}
	if err = utils.UnmarshalTo(data, &out); err != nil {
		return nil, err
	}
	if out.JwtToken == "" {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "paradex login: response lacks jwt_token")
	}
	exp := jwtExpiry(out.JwtToken)
	if exp.IsZero() {
		exp = time.Now().Add(jwtTTL)
	}
	return &token{jwt: out.JwtToken, expire: exp}, nil
}

// callPrivate requests a private endpoint; an expired token (401) is renewed once.
func (e *Paradex) callPrivate(method string, params map[string]interface{}) (string, *errs.Error) {
	text, err := e.CallApi(method, method, params)
	if err != nil && err.Code == errs.CodeUnauthorized {
		e.dropToken(e.GetAccName(params))
		return e.CallApi(method, method, params)
	}
	return text, err
}

// auth adds the bearer token of private requests; bodies are sent with sorted keys.
func (e *Paradex) auth(r *banexg.Req) *errs.Error {
	if r.Body != "" {
		raw, _ := json.Marshal(r.Params)
		r.Body = string(raw)
	}
	if r.Creds == nil {
		return nil
	}
	jwt, err := e.jwt(r.AccName)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+jwt)
	return nil
}
