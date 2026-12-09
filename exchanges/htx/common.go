package htx

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// percentEncode encodes like HTX expects: uppercase hex, space as %20.
func percentEncode(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// sortedQuery joins params ordered by key (ASCII) as k=v&k=v with percent encoding.
func sortedQuery(params map[string]interface{}) string {
	keys := slices.Sorted(maps.Keys(params))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, percentEncode(k)+"="+percentEncode(fmt.Sprint(params[k])))
	}
	return strings.Join(parts, "&")
}

// signQuery returns the signature (base64 HmacSHA256) of "METHOD\nhost\n/path\nquery".
func signQuery(secret, method, host, path, query string) (string, *errs.Error) {
	payload := method + "\n" + host + "\n" + path + "\n" + query
	sig, err := utils.Signature(payload, secret, "hmac", "sha256", "base64")
	if err != nil {
		return "", err
	}
	return sig, nil
}

// authParams are the four fields every signed request carries in its query string.
func authParams(apiKey, timestamp string) map[string]interface{} {
	return map[string]interface{}{
		"AccessKeyId":      apiKey,
		"SignatureMethod":  "HmacSHA256",
		"SignatureVersion": "2",
		"Timestamp":        timestamp,
	}
}
