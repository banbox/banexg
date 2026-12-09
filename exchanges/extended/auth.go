package extended

import (
	"encoding/json"
	"math/big"
	"net/http"
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain/stark"
	"github.com/banbox/banexg/utils"
)

// acct is the signing identity of a sub-account: its Stark key pair and vault (position id).
type acct struct {
	name  string
	priv  *big.Int
	pub   *big.Int
	vault int64
}

func (a *acct) pubHex() string { return hexOf(a.pub) }

func hexOf(v *big.Int) string { return "0x" + v.Text(16) }

// account resolves the signing identity of a named account. Credentials: Secret = Stark private key,
// UID = vault (position id), looked up from the account info when empty.
func (e *Extended) account(accName string) (*acct, *errs.Error) {
	accName, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return nil, err
	}
	return e.accts.Get(accName, nil, func() (*acct, *errs.Error) { return e.resolveAccount(accName, creds) })
}

func (e *Extended) resolveAccount(accName string, creds *banexg.Credential) (a *acct, err *errs.Error) {
	a = &acct{name: accName}
	if a.priv, a.pub, err = stark.ParseKey("extended", creds.Secret); err != nil {
		return nil, err
	}
	var perr error
	if creds.UID != "" {
		if a.vault, perr = strconv.ParseInt(creds.UID, 10, 64); perr != nil {
			return nil, errs.NewMsg(errs.CodeAccKeyError, "extended UID must be the numeric vault id")
		}
	} else {
		text, err := e.CallApi(MethodAccount, MethodAccount, map[string]interface{}{banexg.ParamAccount: accName})
		if err != nil {
			return nil, err
		}
		info, _, err := decodeData[AccountInfo](text)
		if err != nil {
			return nil, err
		}
		if l2, err := stark.ParseHex("extended", "account l2Key", info.L2Key); err != nil || l2.Cmp(a.pub) != 0 {
			return nil, errs.NewMsg(errs.CodeAccKeyError, "extended Secret does not belong to the account of the API key (l2Key %s)", info.L2Key)
		}
		if a.vault, perr = strconv.ParseInt(string(info.L2Vault), 10, 64); perr != nil {
			return nil, errs.NewMsg(errs.CodeInvalidResponse, "extended account info has no l2Vault")
		}
	}
	return a, nil
}

// signingDomain returns the SNIP-12 domain of the environment (GET /info/starknet), cached.
func (e *Extended) signingDomain() (*Domain, *errs.Error) {
	e.domainMu.Lock()
	defer e.domainMu.Unlock()
	if e.domain != nil {
		return e.domain, nil
	}
	text, err := e.CallApi(MethodStarknet, MethodStarknet, nil)
	if err != nil {
		return nil, err
	}
	d, _, err := decodeData[Domain](text)
	if err != nil {
		return nil, err
	}
	if d.Name == "" || d.ChainID == "" {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "extended /info/starknet lacks the signing domain")
	}
	e.domain = d
	return d, nil
}

// decodeData decodes the data member of a response envelope.
func decodeData[T any](text string) (*T, *banexg.Info, *errs.Error) {
	var env envelope
	if err := utils.UnmarshalTo([]byte(text), &env); err != nil {
		return nil, nil, err
	}
	return utils.DecodeItem[T](env.Data)
}

// decodeList decodes the data member of a response envelope as a list.
func decodeList[T any](text string) ([]*T, []*banexg.Info, *errs.Error) {
	var env envelope
	if err := utils.UnmarshalTo([]byte(text), &env); err != nil {
		return nil, nil, err
	}
	return utils.DecodeList[T](env.Data)
}

func makeSign(e *Extended) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		private := api.More["auth"] == true
		fail := func(err *errs.Error) *banexg.HttpReq { return &banexg.HttpReq{Error: err, Private: private} }
		accID := e.PopAccName(params)
		if api.Risky {
			if err := e.CheckRiskyAllowed(api, accID); err != nil {
				return fail(err)
			}
		}
		reqUrl, err := utils.FillPath(api.Url, params)
		if err != nil {
			return fail(err)
		}
		headers := http.Header{"Accept": {"application/json"}, "User-Agent": {userAgent}}
		if private {
			name, creds, err := e.GetAccountCreds(accID)
			if err != nil {
				return fail(err)
			}
			if creds.ApiKey == "" {
				return fail(errs.NewMsg(errs.CodeCredsRequired, "extended needs ApiKey for private endpoints"))
			}
			headers.Set("X-Api-Key", creds.ApiKey)
			accID = name
		}
		body := ""
		if api.Method == http.MethodPost {
			raw, _ := json.Marshal(params)
			body = string(raw)
			headers.Set("Content-Type", "application/json")
		} else if len(params) > 0 {
			reqUrl += "?" + utils.EncodeQuery(params)
		}
		return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: api.Method, Headers: headers, Body: body, Private: private}
	}
}
