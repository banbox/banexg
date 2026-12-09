package aster

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	neturl "net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
	"github.com/banbox/banexg/utils"
)

var domainFields = []onchain.Field{
	{Name: "name", Type: "string"}, {Name: "version", Type: "string"},
	{Name: "chainId", Type: "uint256"}, {Name: "verifyingContract", Type: "address"},
}

// signMsg signs the AsterSignTransaction typed data Message{msg} and returns the 0x r||s||v hex signature.
func signMsg(w *onchain.Wallet, chainID int, msg string) (string, error) {
	sig, err := w.SignTypedData(&onchain.TypedData{
		Types:       map[string][]onchain.Field{"EIP712Domain": domainFields, "Message": {{Name: "msg", Type: "string"}}},
		PrimaryType: "Message",
		Domain: map[string]interface{}{"name": "AsterSignTransaction", "version": "1",
			"chainId": chainID, "verifyingContract": zeroAddress},
		Message: map[string]interface{}{"msg": msg},
	})
	return sig.Hex(), err
}

// encodeParams renders params as a percent-encoded query string with sorted keys;
// lists and objects are sent as JSON text.
func encodeParams(params map[string]interface{}) string {
	keys := slices.Sorted(maps.Keys(params))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := params[k]
		text := utils.ParamStr(v) // never exponent notation for floats
		if kind := reflect.TypeOf(v); kind != nil && (kind.Kind() == reflect.Slice || kind.Kind() == reflect.Map) {
			raw, _ := json.Marshal(v)
			text = string(raw)
		}
		parts = append(parts, neturl.QueryEscape(k)+"="+neturl.QueryEscape(text))
	}
	return strings.Join(parts, "&")
}

func (e *Aster) signChainID() int {
	if e.Hosts.TestNet {
		return chainIDTest
	}
	return chainIDMain
}

// nextNonce returns a strictly increasing microsecond timestamp, as required per agent address.
func (e *Aster) nextNonce() int64 {
	for {
		last := e.lastNonce.Load()
		now := max(e.Nonce()*1000, last+1)
		if e.lastNonce.CompareAndSwap(last, now) {
			return now
		}
	}
}

func (e *Aster) wallet(secret string) (*onchain.Wallet, *errs.Error) { return e.wallets.Of(secret) }

// userOf is the account the signer acts for: ApiKey, or the signer itself.
func userOf(creds *banexg.Credential, w *onchain.Wallet) string {
	return cmp.Or(creds.ApiKey, onchain.ChecksumAddress(w.Address()))
}

// signedQuery builds the signed payload: nonce, user and signer lead, then the sorted params,
// and the signature over that exact text is appended last.
func (e *Aster) signedQuery(creds *banexg.Credential, params map[string]interface{}) (string, *errs.Error) {
	w, err := e.wallet(creds.Secret)
	if err != nil {
		return "", err
	}
	query := fmt.Sprintf("nonce=%d&user=%s&signer=%s", e.nextNonce(), userOf(creds, w), onchain.ChecksumAddress(w.Address()))
	if len(params) > 0 {
		query += "&" + encodeParams(params)
	}
	sig, err2 := signMsg(w, e.signChainID(), query)
	if err2 != nil {
		return "", errs.New(errs.CodeRunTime, err2)
	}
	return query + "&signature=" + sig, nil
}

// split hands all params to auth, which encodes them its own way.
func split(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	// ParamSettleCoins is introduced for bybit; aster does not support it.
	delete(params, banexg.ParamSettleCoins)
	return nil, params
}

// auth sends the (for private endpoints signed) params as query for GET/DELETE and as form body otherwise.
func (e *Aster) auth(r *banexg.Req) *errs.Error {
	r.Header.Del("Accept") // the default request headers carry it
	r.Header.Del("Content-Type")
	var query string
	if r.Creds != nil {
		var err *errs.Error
		if query, err = e.signedQuery(r.Creds, r.Params); err != nil {
			return err
		}
	} else {
		query = encodeParams(r.Params)
	}
	if r.Api.Method == http.MethodGet || r.Api.Method == http.MethodDelete {
		r.Query, r.Body = query, ""
	} else {
		r.Body = query
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return nil
}

// signWithdraw signs the Action typed data (domain "Aster", chain 56) required by user-withdraw.
func signWithdraw(w *onchain.Wallet, testnet bool, dest, chain, token, amount, fee string, nonce int64) (string, error) {
	asterChain := "Mainnet"
	if testnet {
		asterChain = "Testnet"
	}
	sig, err := w.SignTypedData(&onchain.TypedData{
		Types: map[string][]onchain.Field{"EIP712Domain": domainFields, "Action": {
			{Name: "type", Type: "string"}, {Name: "destination", Type: "address"}, {Name: "destination Chain", Type: "string"},
			{Name: "token", Type: "string"}, {Name: "amount", Type: "string"}, {Name: "fee", Type: "string"},
			{Name: "nonce", Type: "uint256"}, {Name: "aster chain", Type: "string"}}},
		PrimaryType: "Action",
		Domain:      map[string]interface{}{"name": "Aster", "version": "1", "chainId": chainIDMainWallet, "verifyingContract": zeroAddress},
		Message: map[string]interface{}{"type": "Withdraw", "destination": dest, "destination Chain": chain, "token": token,
			"amount": amount, "fee": fee, "nonce": nonce, "aster chain": asterChain},
	})
	return sig.Hex(), err
}
