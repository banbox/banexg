package lighter

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Lighter) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = banexg.DefaultCareMarkets()
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapHTTPError
	e.MapBodyError = mapBodyError
	return nil
}

func (e *Lighter) chainID() uint32 {
	if e.Hosts.TestNet {
		return chainTestnet
	}
	return chainMainnet
}

func makeSign(e *Lighter) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		accID := e.PopAccName(params)
		private := api.More["auth"] == true || api.Risky
		fail := func(err *errs.Error) *banexg.HttpReq { return &banexg.HttpReq{Error: err, Private: private} }
		if err := e.CheckRiskyAllowed(api, accID); err != nil {
			return fail(err)
		}
		sel := map[string]interface{}{banexg.ParamAccount: accID}
		for _, k := range []string{ParamAccountIndex, ParamApiKeyIndex} {
			if v, ok := params[k]; ok {
				sel[k] = v
				delete(params, k)
			}
		}
		headers := http.Header{"Accept": {"application/json"}}
		reqUrl, body := api.Url, ""
		if api.Method == "POST" {
			form := url.Values{}
			for k, v := range params {
				form.Set(k, fmt.Sprint(v))
			}
			body = form.Encode()
			headers.Set("Content-Type", "application/x-www-form-urlencoded")
		} else if len(params) > 0 {
			reqUrl += "?" + utils.EncodeQuery(params)
		}
		if api.More["auth"] == true {
			acc, err := e.account(sel, true)
			if err != nil {
				return fail(err)
			}
			token, err := e.authToken(acc)
			if err != nil {
				return fail(err)
			}
			headers.Set("Authorization", token)
			accID = acc.name
		}
		return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: api.Method, Headers: headers, Body: body, Private: private}
	}
}

// acctCtx identifies the Lighter account and API key of a request.
type acctCtx struct {
	name   string
	index  int64
	keyIdx int
	secret string
}

func (a *acctCtx) key() string { return strconv.FormatInt(a.index, 10) + ":" + strconv.Itoa(a.keyIdx) }

// account resolves the account (and for signed calls the API key slot and secret) of a request.
// Credentials: UID = account index, or ApiKey = the L1 address (resolved to its master account), Secret = API private
// key (hex); the API key slot is the account entry or Option ApiKeyIndex. Params accountIndex / apiKeyIndex override.
func (e *Lighter) account(args map[string]interface{}, signed bool) (*acctCtx, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	res := &acctCtx{name: acc.Name}
	creds := acc.Creds
	if creds == nil {
		creds = &banexg.Credential{}
	}
	if args[ParamAccountIndex] != nil {
		if res.index, err = utils.StrictMapVal(args, ParamAccountIndex, int64(0)); err != nil {
			return nil, err
		}
	} else if res.index, err = e.resolveIndex(creds); err != nil {
		return nil, err
	}
	if !signed {
		return res, nil
	}
	res.secret = creds.Secret
	if res.secret == "" {
		return nil, errs.NewMsg(errs.CodeCredsRequired, "Secret (API private key) required")
	}
	keyIdx, err := utils.StrictMapVal(e.Options, OptApiKeyIndex, -1)
	if err == nil && acc.LockData != nil {
		acc.LockData.Lock()
		keyIdx, err = utils.StrictMapVal(acc.Data, OptApiKeyIndex, keyIdx)
		acc.LockData.Unlock()
	}
	if err == nil {
		res.keyIdx, err = utils.StrictMapVal(args, ParamApiKeyIndex, keyIdx)
	}
	if err != nil {
		return nil, err
	}
	if res.keyIdx < 0 {
		return nil, errs.NewMsg(errs.CodeCredsRequired, "API key index required: set %s on the account or options, or param %s", OptApiKeyIndex, ParamApiKeyIndex)
	}
	return res, nil
}

// resolveIndex returns the account index: UID, else ApiKey (an L1 address resolving to its master account, or digits).
func (e *Lighter) resolveIndex(creds *banexg.Credential) (int64, *errs.Error) {
	apiKey, uid := strings.TrimSpace(creds.ApiKey), strings.TrimSpace(creds.UID)
	n, perr := strconv.ParseInt(apiKey, 10, 64)
	if uid != "" {
		idx, err := strconv.ParseInt(uid, 10, 64)
		if err != nil || perr == nil && n != idx {
			return 0, errs.NewMsg(errs.CodeAccKeyError, "lighter UID is the account index (the API key slot goes into %s), got UID %q and ApiKey %q", OptApiKeyIndex, uid, apiKey)
		}
		return idx, nil
	}
	if apiKey == "" {
		return 0, errs.NewMsg(errs.CodeCredsRequired, "UID (account index) or ApiKey (L1 address) required")
	}
	if perr == nil {
		return n, nil
	}
	addr := strings.ToLower(apiKey)
	if v, ok := e.l1Index.Load(addr); ok {
		return v.(int64), nil
	}
	raw, err := e.CallApi("ResolveAccount", MethodAccountsByL1, map[string]interface{}{"l1_address": apiKey})
	if err != nil {
		return 0, err
	}
	var rsp struct {
		SubAccounts []struct {
			Index int64 `json:"index"`
		} `json:"sub_accounts"`
	}
	if err = utils.UnmarshalTo([]byte(raw), &rsp); err != nil {
		return 0, err
	}
	if len(rsp.SubAccounts) == 0 {
		return 0, errs.NewMsg(errs.CodeAccKeyError, "no Lighter account for L1 address %s", apiKey)
	}
	idx := rsp.SubAccounts[0].Index // the first entry is the master account
	e.l1Index.Store(addr, idx)
	return idx, nil
}

func (e *Lighter) keySigner(secret string) (keySigner, *errs.Error) {
	return e.signers.Get(secret, nil, func() (keySigner, *errs.Error) {
		ks, err := newKeySigner(secret)
		if err != nil {
			return nil, errs.NewMsg(errs.CodeAccKeyError, "%s", err.Error())
		}
		return ks, nil
	})
}

// authToken returns a cached REST/WS auth token of the API key (re-signed when it has under 5 minutes left).
func (e *Lighter) authToken(a *acctCtx) (string, *errs.Error) {
	now := e.VenueMilliSeconds() / 1000
	ent, err := e.tokens.Get(a.key(), func(ent *authEntry) bool { return ent.exp-now > 300 }, func() (*authEntry, *errs.Error) {
		ks, err := e.keySigner(a.secret)
		if err != nil {
			return nil, err
		}
		exp := now + authTTLSecs
		token, err_ := authToken(ks, exp, a.index, a.keyIdx)
		if err_ != nil {
			return nil, errs.New(errs.CodeSignFail, err_)
		}
		return &authEntry{token: token, exp: exp}, nil
	})
	if err != nil {
		return "", err
	}
	return ent.token, nil
}

func (e *Lighter) nonceOf(a *acctCtx) *nonceState {
	v, _ := e.nonces.LoadOrStore(a.key(), &nonceState{})
	return v.(*nonceState)
}

// sendTx signs a transaction with the next nonce of the API key and posts it. Sends of one key are serialised
// so nonces reach the server in order; after any failure the cached nonce is dropped and re-read from the server
// (a rejected transaction does not consume its nonce, an accepted one does).
func (e *Lighter) sendTx(args map[string]interface{}, build func(c txCommon, ks keySigner) (*signedTx, error)) (*signedTx, *errs.Error) {
	a, err := e.account(args, true)
	if err != nil {
		return nil, err
	}
	ks, err := e.keySigner(a.secret)
	if err != nil {
		return nil, err
	}
	st := e.nonceOf(a)
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.valid {
		raw, err := e.RequestData("NextNonce", MethodNextNonce, map[string]interface{}{"account_index": a.index, "api_key_index": a.keyIdx})
		if err != nil {
			return nil, err
		}
		var rsp nonceRsp
		if err = utils.UnmarshalTo(raw, &rsp); err != nil {
			return nil, err
		}
		st.next, st.valid = rsp.Nonce, true
	}
	c := txCommon{AccountIndex: a.index, ApiKeyIndex: uint8(a.keyIdx), ExpiredAt: e.VenueMilliSeconds() + txExpireMs, Nonce: st.next, chainID: e.chainID()}
	tx, err_ := build(c, ks)
	if err_ != nil {
		return nil, errs.New(errs.CodeSignFail, err_)
	}
	params := map[string]interface{}{"tx_type": tx.Type, "tx_info": tx.Info, banexg.ParamAccount: a.name}
	res := e.RequestApiRetryAdv(context.Background(), MethodSendTx, params, 0, false, false)
	if res.Error != nil {
		st.valid = false
		return nil, res.Error
	}
	st.next++
	return tx, nil
}

func (e *Lighter) newClientIndex() int64 {
	// millisecond clock in the high bits, per-process counter in the low 8 bits; stays below 2^48
	return (e.MilliSeconds()&(1<<40-1))<<8 | int64(e.clientNo.Add(1)&0xff)
}

func decode(raw []byte, out interface{}) *errs.Error { return utils.UnmarshalTo(raw, out) }

func fnum(v utils.Num) float64 { return float64(v) }
