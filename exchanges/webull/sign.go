package webull

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	algoHMACSHA256 = "HMAC-SHA256"
	signVersion    = "1.0"
	apiVersion     = "v3"
)

// signature computes x-signature as documented at https://developer.webull.com/apis/docs/authentication/signature:
// base64(HMAC-SHA256(secret+"&", urlencode(path&k=v&...&UPPER(SHA256(body))))) over the sorted query and signing headers.
func signature(secret, path, host, appKey, ts, nonce string, query map[string]string, body []byte) string {
	pairs := map[string]string{
		"x-app-key": appKey, "x-signature-algorithm": algoHMACSHA256, "x-signature-version": signVersion,
		"x-signature-nonce": nonce, "x-timestamp": ts, "host": host,
	}
	for k, v := range query {
		pairs[k] = v
	}
	keys := slices.Sorted(maps.Keys(pairs))
	items := make([]string, len(keys))
	for i, k := range keys {
		items[i] = k + "=" + pairs[k]
	}
	text := path + "&" + strings.Join(items, "&")
	if len(body) > 0 {
		sum := sha256.Sum256(body)
		text += "&" + strings.ToUpper(hex.EncodeToString(sum[:]))
	}
	mac := hmac.New(sha256.New, []byte(secret+"&"))
	mac.Write([]byte(strings.ReplaceAll(url.QueryEscape(text), "+", "%20")))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// split leaves every parameter in Req.Params: the signature needs the query values and the exact body bytes.
func split(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	return nil, params
}

// auth signs a request. GET params go to the query string, POST params are the JSON body. The signed body is the
// very byte string that is sent (a mismatch is reported by the API as INVALID_TOKEN).
func auth(r *banexg.Req) *errs.Error {
	u, err := url.Parse(r.Url)
	if err != nil {
		return errs.New(errs.CodeInvalidRequest, err)
	}
	var query map[string]string
	var body []byte
	r.Body = ""
	r.Header.Del("Accept")
	if r.Api.Method == "GET" {
		r.Header.Del("Content-Type")
		query = make(map[string]string, len(r.Params))
		for k, v := range r.Params {
			query[k] = fmt.Sprint(v)
		}
		r.Query = utils.EncodeQuery(r.Params)
	} else if len(r.Params) > 0 {
		if body, err = json.Marshal(r.Params); err != nil {
			return errs.New(errs.CodeMarshalFail, err)
		}
		r.Body = string(body)
	}
	ts, nonce := time.UnixMilli(r.TS).UTC().Format("2006-01-02T15:04:05Z"), utils.RandHex(16)
	r.Header.Set("x-app-key", r.Creds.ApiKey)
	r.Header.Set("x-timestamp", ts)
	r.Header.Set("x-signature-nonce", nonce)
	r.Header.Set("x-signature-algorithm", algoHMACSHA256)
	r.Header.Set("x-signature-version", signVersion)
	r.Header.Set("x-version", apiVersion)
	r.Header.Set("x-signature", signature(r.Creds.Secret, u.Path, u.Host, r.Creds.ApiKey, ts, nonce, query, body))
	if r.Creds.Token != "" {
		r.Header.Set("x-access-token", r.Creds.Token)
	}
	return nil
}
