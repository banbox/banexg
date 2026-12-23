package pacifica

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Pacifica) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot, banexg.MarketLinear}
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapApiError
	e.MapBodyError = mapBodyError
	for _, api := range e.Apis {
		api.Risky = api.Method != "GET"
	}
	return nil
}

// window returns the signature expiry window in ms: option RecvWindow, default 5000.
func (e *Pacifica) window() int64 {
	if w := utils.GetMapVal(e.Options, banexg.OptRecvWindow, int64(defWindow)); w > 0 {
		return w
	}
	return defWindow
}

// identity is the signer behind an account: Secret signs, ApiKey is the main account address. When ApiKey is
// not the address of the Secret, the Secret is an agent wallet key acting for ApiKey.
type identity struct {
	account string // the account address (query parameter and `account` field)
	agent   string // the agent wallet address, empty when the account signs itself
	key     ed25519.PrivateKey
}

func (e *Pacifica) privateKey(secret string) (ed25519.PrivateKey, *errs.Error) {
	return e.keys.Get(secret, nil, func() (ed25519.PrivateKey, *errs.Error) { return parseSecret(secret) })
}

// identity resolves the account address (ApiKey, or the address of Secret) and the signing key (nil without Secret).
func (e *Pacifica) identity(accID string) (*identity, *errs.Error) {
	acc, err := e.GetAccount(accID)
	if err != nil {
		return nil, err
	}
	if acc.Creds == nil || acc.Creds.ApiKey == "" && acc.Creds.Secret == "" {
		return nil, errs.NewMsg(errs.CodeCredsRequired, "pacifica needs ApiKey (account address) and/or Secret (base58 private key)")
	}
	id := &identity{account: acc.Creds.ApiKey}
	if acc.Creds.Secret != "" {
		if id.key, err = e.privateKey(acc.Creds.Secret); err != nil {
			return nil, err
		}
		if addr := pubAddress(id.key); id.account == "" {
			id.account = addr
		} else if id.account != addr {
			id.agent = addr
		}
	}
	return id, nil
}

// accountAddr returns the account address of the account selected in args.
func (e *Pacifica) accountAddr(args map[string]interface{}) (string, *errs.Error) {
	id, err := e.identity(e.GetAccName(args))
	if err != nil {
		return "", err
	}
	return id.account, nil
}

// makeSign builds requests: GET parameters go to the query string (endpoints flagged with moreAccount also get
// the account address); other methods sign the parameters as the operation payload and send them in a JSON body.
func makeSign(e *Pacifica) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		accID := e.PopAccName(params)
		fail := func(err *errs.Error) *banexg.HttpReq {
			return &banexg.HttpReq{Error: err, Private: api.Method != "GET"}
		}
		for k, v := range params {
			if v == nil {
				delete(params, k)
			}
		}
		headers := http.Header{"Accept": {"application/json"}}
		if key, _ := e.AccountOpt(accID, OptApiConfigKey).(string); key != "" {
			headers.Set("PF-API-KEY", key)
		}
		if api.Method == "GET" {
			if api.More[moreAccount] == true {
				addr, err := e.accountAddr(map[string]interface{}{banexg.ParamAccount: accID})
				if err != nil {
					return fail(err)
				}
				params[fldAccount] = addr
			}
			reqUrl := api.Url
			if len(params) > 0 {
				reqUrl += "?" + utils.EncodeQuery(params)
			}
			return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: api.Method, Headers: headers}
		}
		if err := e.CheckRiskyAllowed(api, accID); err != nil {
			return fail(err)
		}
		id, err := e.identity(accID)
		if err != nil {
			return fail(err)
		}
		if id.key == nil {
			return fail(errs.NewMsg(errs.CodeCredsRequired, "pacifica Secret (private key) is required to sign"))
		}
		opType, _ := api.More[moreType].(string)
		ts, window := e.VenueMilliSeconds(), e.window()
		sig, err := signPayload(id.key, opType, ts, window, params)
		if err != nil {
			return fail(err)
		}
		body := make(map[string]interface{}, len(params)+5)
		for k, v := range params {
			body[k] = v
		}
		body[fldAccount], body["signature"], body["timestamp"], body["expiry_window"] = id.account, sig, ts, window
		if id.agent != "" {
			body["agent_wallet"] = id.agent
		}
		text, merr := json.Marshal(body)
		if merr != nil {
			return fail(errs.New(errs.CodeMarshalFail, merr))
		}
		headers.Set("Content-Type", "application/json")
		return &banexg.HttpReq{AccName: accID, Url: api.Url, Method: api.Method, Headers: headers, Body: string(text), Private: true}
	}
}

// call requests an endpoint and decodes the response envelope.
func (e *Pacifica) call(caller, method string, params map[string]interface{}) (*envelope, *errs.Error) {
	content, err := e.CallApi(caller, method, params)
	if err != nil {
		return nil, err
	}
	var env envelope
	if err := utils.UnmarshalTo([]byte(content), &env); err != nil {
		return nil, err
	}
	return &env, nil
}

// getList requests an endpoint whose data is a list of T.
func getList[T any](e *Pacifica, caller, method string, params map[string]interface{}) ([]*T, *envelope, *errs.Error) {
	env, err := e.call(caller, method, params)
	if err != nil {
		return nil, nil, err
	}
	items, _, err := utils.DecodeList[T](env.Data)
	return items, env, err
}

// getItem requests an endpoint whose data is one T.
func getItem[T any](e *Pacifica, caller, method string, params map[string]interface{}) (*T, *errs.Error) {
	env, err := e.call(caller, method, params)
	if err != nil {
		return nil, err
	}
	item, _, err := utils.DecodeItem[T](env.Data)
	return item, err
}

// pages follows the cursor of a history endpoint (newest first) until done reports true for a row, the data
// is exhausted or max rows were read (max <= 0: no row limit). done is called for each row in order; the row
// that returns true is not included.
func pages[T any](e *Pacifica, caller, method string, params map[string]interface{}, max int, done func(*T) bool) ([]*T, *errs.Error) {
	var res []*T
	req := utils.SafeParams(params)
	if _, ok := req["limit"]; !ok {
		req["limit"] = pageLimit
	}
	for round := 0; round < maxPageRounds; round++ {
		items, env, err := getList[T](e, caller, method, req)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if done != nil && done(it) || max > 0 && len(res) >= max {
				return res, nil
			}
			res = append(res, it)
		}
		if !env.HasMore || env.NextCursor == "" {
			break
		}
		req["cursor"] = string(env.NextCursor)
	}
	return res, nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// sideFromWire maps the wire side (bid/ask) to buy/sell.
func sideFromWire(s string) string {
	if s == sideBid {
		return banexg.OdSideBuy
	}
	return banexg.OdSideSell
}

func sideToWire(side string) (string, *errs.Error) {
	switch side {
	case banexg.OdSideBuy:
		return sideBid, nil
	case banexg.OdSideSell:
		return sideAsk, nil
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %q", side)
}
