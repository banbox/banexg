package bingx

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// stringify renders a parameter value; floats use plain decimal notation.
func stringify(v interface{}) string {
	if f, ok := v.(float64); ok {
		return utils.FmtFloat(f)
	}
	return fmt.Sprint(v)
}

// canonical returns the signing string: every parameter (signature excluded) sorted by key as key=value,
// values NOT url-encoded.
func canonical(params map[string]interface{}) string {
	keys := slices.Sorted(maps.Keys(params))
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + stringify(params[k])
	}
	return strings.Join(parts, "&")
}

// sendQuery renders the transmitted parameters (sorted). Per the documentation only values containing '[' or '{'
// (JSON/array text) are percent-encoded (space as %20); keys are never encoded.
func sendQuery(params map[string]interface{}) string {
	keys := slices.Sorted(maps.Keys(params))
	parts := make([]string, len(keys))
	for i, k := range keys {
		v := stringify(params[k])
		if strings.ContainsAny(v, "[{") {
			v = strings.ReplaceAll(url.QueryEscape(v), "+", "%20")
		}
		parts[i] = k + "=" + v
	}
	return strings.Join(parts, "&")
}

// signature is the lowercase hex HMAC-SHA256 of the canonical (unencoded) parameter string.
func signature(secret string, params map[string]interface{}) (string, *errs.Error) {
	return utils.Signature(canonical(params), secret, "hmac", "sha256", "hex")
}

// signedQuery returns the transmitted query of a signed request: sorted parameters plus `&signature=`.
func signedQuery(secret string, params map[string]interface{}) (string, *errs.Error) {
	sig, err := signature(secret, params)
	if err != nil {
		return "", err
	}
	return sendQuery(params) + "&signature=" + sig, nil
}

// splitSymbol splits a BingX id such as BTC-USDT or 1000PEPE-USDT into base and quote.
func splitSymbol(id string) (string, string) {
	i := strings.LastIndexByte(id, '-')
	if i <= 0 {
		return id, ""
	}
	return id[:i], id[i+1:]
}
