package edgex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// hmacSig is the private request signature: hex(HMAC-SHA256(key = base64(secret), ts+method+uri+body)).
// Note the key is the base64 text of the secret, not the decoded bytes (both official SDKs do this).
func hmacSig(secret, ts, method, uri, body string) string {
	mac := hmac.New(sha256.New, []byte(base64.StdEncoding.EncodeToString([]byte(secret))))
	mac.Write([]byte(ts + method + uri + body))
	return hex.EncodeToString(mac.Sum(nil))
}

// flatValue serializes a request value for the signature: nil -> "", bool lowercase, arrays joined by "&",
// objects as key-sorted "k=v" pairs joined by "&".
func flatValue(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case []string:
		parts := make([]string, len(x))
		copy(parts, x)
		return strings.Join(parts, "&")
	case []interface{}:
		parts := make([]string, len(x))
		for i, it := range x {
			parts[i] = flatValue(it)
		}
		return strings.Join(parts, "&")
	case map[string]interface{}:
		keys := slices.Sorted(maps.Keys(x))
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = k + "=" + flatValue(x[k])
		}
		return strings.Join(parts, "&")
	}
	return utils.ParamStr(v) // plain decimals, as the JSON body renders them
}

// queryString is the key-sorted "k=v" query of a GET request, empty values skipped. The same string is
// signed (raw values) and sent (escaped by sortedQuery).
func queryPairs(params map[string]interface{}) (keys []string, vals map[string]string) {
	vals = make(map[string]string, len(params))
	for k, v := range params {
		if s := flatValue(v); s != "" {
			vals[k] = s
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys, vals
}

func signedQuery(params map[string]interface{}) (signed, query string) {
	keys, vals := queryPairs(params)
	parts := make([]string, len(keys))
	uv := url.Values{}
	for i, k := range keys {
		parts[i] = k + "=" + vals[k]
		uv.Set(k, vals[k])
	}
	return strings.Join(parts, "&"), uv.Encode()
}

// authHeaders builds the four HMAC headers; also used by the private websocket handshake.
func authHeaders(creds *banexg.Credential, ts, method, uri, body string) http.Header {
	return http.Header{
		"X-Edgex-Api-Key":    {creds.ApiKey},
		"X-Edgex-Passphrase": {creds.Password},
		"X-Edgex-Timestamp":  {ts},
		"X-Edgex-Signature":  {hmacSig(creds.Secret, ts, method, uri, body)},
	}
}

func makeSign(e *Edgex) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		private := api.More["auth"] == true
		headers := http.Header{"Accept": {"application/json"}}
		fail := func(err *errs.Error) *banexg.HttpReq { return &banexg.HttpReq{Error: err, Private: private} }
		accID := ""
		var creds *banexg.Credential
		if private {
			accID = e.PopAccName(params)
			if err := e.CheckRiskyAllowed(api, accID); err != nil {
				return fail(err)
			}
			var err *errs.Error
			if accID, creds, err = e.GetAccountCreds(accID); err != nil {
				return fail(err)
			}
		}
		reqUrl, body, signBody := api.Url, "", ""
		if api.Method == http.MethodGet {
			signed, query := signedQuery(params)
			signBody = signed
			if query != "" {
				reqUrl += "?" + query
			}
		} else {
			raw, _ := json.Marshal(params)
			body, signBody = string(raw), flatValue(params)
			headers.Set("Content-Type", "application/json")
		}
		if private {
			ts := strconv.FormatInt(e.VenueMilliSeconds(), 10)
			for k, v := range authHeaders(creds, ts, api.Method, "/"+api.Path, signBody) {
				headers[k] = v
			}
		}
		return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: api.Method, Headers: headers, Body: body, Private: private}
	}
}
