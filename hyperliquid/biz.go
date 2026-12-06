package hyperliquid

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
	"github.com/banbox/banexg/utils"
)

// internal params of the exchange entry, consumed by Sign
const (
	fldAction  = "_action"
	fldNonce   = "_nonce"
	fldVault   = "_vault"
	fldExpires = "_expires"
)

func (e *Hyperliquid) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = banexg.DefaultCareMarkets()
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapHTTPError
	return nil
}

func (e *Hyperliquid) isMainnet() bool {
	return !e.Hosts.TestNet
}

// nextNonce returns a strictly increasing millisecond nonce.
func (e *Hyperliquid) nextNonce() uint64 {
	for {
		last := e.lastNonce.Load()
		now := max(e.MilliSeconds(), last+1)
		if e.lastNonce.CompareAndSwap(last, now) {
			return uint64(now)
		}
	}
}

func (e *Hyperliquid) wallet(secret string) (*onchain.Wallet, *errs.Error) {
	if w, ok := e.wallets.Load(secret); ok {
		return w.(*onchain.Wallet), nil
	}
	w, err := onchain.NewWallet(secret)
	if err != nil {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "%s", err.Error())
	}
	e.wallets.Store(secret, w)
	return w, nil
}

func omapGet(m omap, key string) interface{} {
	for _, it := range m {
		if it.K == key {
			return it.V
		}
	}
	return nil
}

func makeSign(e *Hyperliquid) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		headers := http.Header{"Content-Type": {"application/json"}}
		if api.Path == "info" {
			body, _ := json.Marshal(params)
			return &banexg.HttpReq{Url: api.Url, Method: api.Method, Headers: headers, Body: string(body)}
		}
		fail := func(err *errs.Error) *banexg.HttpReq { return &banexg.HttpReq{Error: err, Private: true} }
		accID := e.PopAccName(params)
		if err := e.CheckRiskyAllowed(api, accID); err != nil {
			return fail(err)
		}
		accID, creds, err := e.GetAccountCreds(accID)
		if err != nil {
			return fail(err)
		}
		wallet, err := e.wallet(creds.Secret)
		if err != nil {
			return fail(err)
		}
		action, _ := params[fldAction].(omap)
		nonce, _ := params[fldNonce].(uint64)
		vault, _ := params[fldVault].(string)
		expires, _ := params[fldExpires].(uint64)
		actType, _ := omapGet(action, "type").(string)
		var sig onchain.Signature
		var serr error
		if us := userSignedTypes[actType]; us != nil {
			chain := "Testnet"
			if e.isMainnet() {
				chain = "Mainnet"
			}
			action = append(slices.Clone(action), kv{"signatureChainId", signatureChainID}, kv{"hyperliquidChain", chain})
			sig, serr = signUser(wallet, us, action)
			if actType == "approveAgent" && omapGet(action, "agentName") == "" {
				// an unnamed agent is signed with an empty name but sent without the field
				action = slices.DeleteFunc(action, func(it kv) bool { return it.K == "agentName" })
			}
			expires, vault = 0, "" // user-signed actions take neither (a sub-account goes into the transfer amount)
		} else {
			sig, serr = signL1(wallet, action, vault, nonce, expires, e.isMainnet())
		}
		if serr != nil {
			return fail(errs.New(errs.CodeSignFail, serr))
		}
		body := omap{{"action", action}, {"nonce", nonce}, {"signature", omap{{"r", sig.R}, {"s", sig.S}, {"v", sig.V}}},
			{"vaultAddress", nilIfEmpty(vault)}}
		if expires > 0 {
			body = append(body, kv{"expiresAfter", expires})
		}
		text, _ := json.Marshal(body)
		return &banexg.HttpReq{AccName: accID, Url: api.Url, Method: api.Method, Headers: headers, Body: string(text), Private: true}
	}
}

func nilIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

// info posts an info query. Heavy queries have a higher rate-limit weight.
func (e *Hyperliquid) info(typ string, heavy bool, fields map[string]interface{}, out interface{}) *errs.Error {
	body := utils.SafeParams(fields)
	body["type"] = typ
	method := MethodInfo
	if heavy {
		method = MethodInfoHeavy
	}
	res := e.RequestApiRetryAdv(context.Background(), method, body, e.GetRetryNum("Info", 1), false, false)
	if res.Error != nil {
		return res.Error
	}
	if out == nil {
		return nil
	}
	return decode(res.Content, out)
}

// exchangeRsp is the generic /exchange envelope.
type exchangeRsp struct {
	Status   string          `json:"status"`
	Response json.RawMessage `json:"response"`
}

// postAction signs and sends an action. Trading actions are never retried (a retry would be a new nonce).
// args may carry the account, ParamVaultAddress and ParamExpiresAfter overrides.
func (e *Hyperliquid) postAction(action omap, args map[string]interface{}) (*exchangeRsp, *errs.Error) {
	params := map[string]interface{}{fldAction: action, fldNonce: nonceOf(action, e)}
	if acc := e.GetAccName(args); acc != "" {
		params[banexg.ParamAccount] = acc
	}
	params[fldVault] = e.vaultAddr(args)
	if exp := utils.GetMapVal(args, ParamExpiresAfter, int64(0)); exp > 0 {
		params[fldExpires] = uint64(exp)
	} else if win := utils.GetMapVal(e.Options, OptExpiresAfter, int64(0)); win > 0 {
		params[fldExpires] = uint64(e.MilliSeconds() + win)
	}
	res := e.RequestApiRetryAdv(context.Background(), MethodExchange, params, 0, false, false)
	if res.Error != nil {
		return nil, res.Error
	}
	var rsp exchangeRsp
	if err := decode(res.Content, &rsp); err != nil {
		return nil, err
	}
	if rsp.Status != "ok" {
		var msg string
		if json.Unmarshal(rsp.Response, &msg) != nil {
			msg = string(rsp.Response)
		}
		return nil, newError(msg)
	}
	return &rsp, nil
}

// nonceOf reuses the nonce embedded in user-signed actions (their nonce/time field must equal the posted nonce).
func nonceOf(action omap, e *Hyperliquid) uint64 {
	for _, key := range []string{"nonce", "time"} {
		if n, ok := omapGet(action, key).(uint64); ok {
			return n
		}
	}
	return e.nextNonce()
}

// vaultAddr returns the vault / sub-account the signed actions act for ("" for the account itself).
func (e *Hyperliquid) vaultAddr(args map[string]interface{}) string {
	if v := utils.GetMapVal(args, ParamVaultAddress, ""); v != "" {
		return v
	}
	return utils.GetMapVal(e.Options, OptVaultAddress, "")
}

// statuses decodes response.data.statuses of an order/cancel/modify action.
func statusesOf(rsp *exchangeRsp) ([]orderResult, *errs.Error) {
	var body struct {
		Data struct {
			Statuses []orderResult `json:"statuses"`
		} `json:"data"`
	}
	if err := decode(string(rsp.Response), &body); err != nil {
		return nil, err
	}
	return body.Data.Statuses, nil
}

// firstResult returns the single order result of the action, mapping per-order errors.
func firstResult(rsp *exchangeRsp) (*orderResult, *errs.Error) {
	list, err := statusesOf(rsp)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "empty order statuses")
	}
	if list[0].Error != "" {
		return nil, newError(list[0].Error)
	}
	return &list[0], nil
}

// accountAddr returns the lower case address of the account in args (ApiKey, or the signer address).
func (e *Hyperliquid) accountAddr(args map[string]interface{}) (string, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return "", err
	}
	if acc.Creds == nil {
		return "", errs.NewMsg(errs.CodeCredsRequired, "Creds not exits")
	}
	if acc.Creds.ApiKey != "" {
		return strings.ToLower(acc.Creds.ApiKey), nil
	}
	if acc.Creds.Secret == "" {
		return "", errs.NewMsg(errs.CodeCredsRequired, "ApiKey (account address) or Secret required")
	}
	w, err := e.wallet(acc.Creds.Secret)
	if err != nil {
		return "", err
	}
	return w.Address(), nil
}

// queryAddr is the address whose data is queried: the vault when one is configured, else the account.
func (e *Hyperliquid) queryAddr(args map[string]interface{}) (string, *errs.Error) {
	if v := e.vaultAddr(args); v != "" {
		return strings.ToLower(v), nil
	}
	return e.accountAddr(args)
}
