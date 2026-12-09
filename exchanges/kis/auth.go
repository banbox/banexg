package kis

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Reserved request params consumed by Sign: the TR id of the call and the continuation flag ("N" fetches the next page).
const (
	paramTrID   = "tr_id"
	paramTrCont = "tr_cont"
)

const tokenLead = 10 * time.Minute // refresh the access token this long before it expires

// trForEnv converts a production TR id to the paper trading one: ids starting with T, J or C take a V prefix.
func trForEnv(tr string, test bool) string {
	if test && strings.ContainsRune("TJC", rune(tr[0])) {
		return "V" + tr[1:]
	}
	return tr
}

// accountNo splits the "12345678-01" account of the credentials into CANO and ACNT_PRDT_CD.
func accountNo(c *banexg.Credential) (string, string, *errs.Error) {
	no := strings.ReplaceAll(strings.TrimSpace(c.UID), "-", "")
	if len(no) != 10 {
		return "", "", errs.NewMsg(errs.CodeCredsRequired, "UID must be the account number like 12345678-01")
	}
	return no[:8], no[8:], nil
}

// acctParams returns the request params of a trading call: the account fields every call needs plus the key/value pairs.
func (e *Kis) acctParams(params map[string]interface{}, kv ...interface{}) (map[string]interface{}, *errs.Error) {
	_, creds, err := e.GetAccountCreds(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	cano, prdt, err := accountNo(creds)
	if err != nil {
		return nil, err
	}
	res := banexg.AccParams(params, kv...)
	res["CANO"], res["ACNT_PRDT_CD"] = cano, prdt
	return res, nil
}

func (e *Kis) cachedToken(acc string) string {
	if v, ok := e.tokens.Load(acc); ok {
		return v.(tokenInfo).token
	}
	return ""
}

// issue calls a token endpoint of the account.
func (e *Kis) issue(method, name string) (*envelope, *errs.Error) {
	raw, err := e.RequestData(method, method, map[string]interface{}{banexg.ParamAccount: name})
	if err != nil {
		return nil, err
	}
	var rsp envelope
	return &rsp, utils.UnmarshalTo(raw, &rsp)
}

// ensureToken issues the access token of the account when there is none, it is about to expire, or force is set.
// A token lives 24 hours and issuing is limited to once a minute, so tokens are cached per account.
func (e *Kis) ensureToken(accName string, force bool) *errs.Error {
	name, _, err := e.GetAccountCreds(accName)
	if err != nil {
		return err
	}
	fresh := func(t tokenInfo) bool { return !force && t.expire-e.MilliSeconds() > tokenLead.Milliseconds() }
	_, err = e.tokens.Get(name, fresh, func() (tokenInfo, *errs.Error) {
		rsp, err := e.issue(MethodToken, name)
		if err != nil {
			return tokenInfo{}, err
		}
		if rsp.AccessTok == "" {
			return tokenInfo{}, errs.NewMsg(errs.CodeInvalidResponse, "kis token response has no access_token")
		}
		return tokenInfo{token: rsp.AccessTok, expire: e.MilliSeconds() + int64(rsp.ExpiresIn)*1000}, nil
	})
	return err
}

// approvalKey returns the websocket approval key of the account, issuing it once.
func (e *Kis) approvalKey(accName string) (string, *errs.Error) {
	name, _, err := e.GetAccountCreds(accName)
	if err != nil {
		return "", err
	}
	return e.approval.Get(name, nil, func() (string, *errs.Error) {
		rsp, err := e.issue(MethodApproval, name)
		if err != nil {
			return "", err
		}
		if rsp.Approval == "" {
			return "", errs.NewMsg(errs.CodeInvalidResponse, "kis approval response has no approval_key")
		}
		return rsp.Approval, nil
	})
}

// split leaves every parameter in Req.Params: tr_id and tr_cont become headers.
func split(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	return nil, params
}

func makeAuth(e *Kis) banexg.FuncAuth {
	return func(r *banexg.Req) *errs.Error {
		r.Header.Del("Accept")
		r.Header.Set("Content-Type", "application/json; charset=UTF-8")
		r.Body = ""
		if r.Creds == nil { // token endpoints
			_, creds, err := e.GetAccountCreds(r.AccName)
			if err != nil {
				return err
			}
			secretKey := "appsecret"
			if r.Api.Path == "oauth2/Approval" {
				secretKey = "secretkey"
			}
			r.Body, _ = utils.MarshalString(map[string]interface{}{"grant_type": "client_credentials", "appkey": creds.ApiKey, secretKey: creds.Secret})
			return nil
		}
		token := e.cachedToken(r.AccName)
		if token == "" {
			return errs.NewMsg(errs.CodeUnauthorized, "kis access token is not issued")
		}
		// the gateway names its headers in lower case: assign the keys as they are instead of canonicalizing them
		r.Header["authorization"] = []string{"Bearer " + token}
		r.Header["appkey"] = []string{r.Creds.ApiKey}
		r.Header["appsecret"] = []string{r.Creds.Secret}
		r.Header["custtype"] = []string{"P"}
		r.Header["tr_id"] = []string{trForEnv(utils.PopMapVal(r.Params, paramTrID, ""), e.Hosts.TestNet)}
		r.Header["tr_cont"] = []string{utils.PopMapVal(r.Params, paramTrCont, "")}
		if r.Api.Method == "GET" {
			r.Query = utils.EncodeQuery(r.Params)
		} else {
			r.Body, _ = utils.MarshalString(r.Params)
		}
		return nil
	}
}

// request calls an endpoint after making sure the access token is valid; a token the server rejects is
// renewed once. It returns the response with its headers, whose tr_cont header drives pagination.
func (e *Kis) request(caller, method string, params map[string]interface{}) (*banexg.HttpRes, *errs.Error) {
	api := e.Apis[method]
	acc := e.GetAccName(params)
	for attempt := 0; ; attempt++ {
		if api.Auth {
			if err := e.ensureToken(acc, attempt > 0); err != nil {
				return nil, err
			}
		}
		res := e.RequestApiRetryAdv(context.Background(), method, params, e.RetryNum(caller, api), false, false)
		if res.Error == nil {
			return res, nil
		}
		if attempt > 0 || res.Error.Code != errs.CodeUnauthorized || !api.Auth {
			return nil, res.Error
		}
	}
}

// call requests an endpoint and decodes the response envelope.
func (e *Kis) call(caller, method, trID string, params map[string]interface{}) (*envelope, http.Header, *errs.Error) {
	args := utils.SafeParams(params)
	args[paramTrID] = trID
	res, err := e.request(caller, method, args)
	if err != nil {
		return nil, nil, err
	}
	var rsp envelope
	if err = utils.UnmarshalTo([]byte(res.Content), &rsp); err != nil {
		return nil, nil, err
	}
	return &rsp, res.Headers, nil
}

// morePages reports whether the response headers announce another page (tr_cont M or F).
func morePages(h http.Header) bool {
	c := h.Get("tr_cont")
	return c == "M" || c == "F"
}
