package utils

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/banbox/banexg/errs"
)

// FillPath substitutes {name} segments of the url from params (removing them from params).
func FillPath(rawUrl string, params map[string]interface{}) (string, *errs.Error) {
	for {
		i := strings.IndexByte(rawUrl, '{')
		if i < 0 {
			return rawUrl, nil
		}
		j := strings.IndexByte(rawUrl[i:], '}') + i
		key := rawUrl[i+1 : j]
		val, ok := params[key]
		if !ok {
			return "", errs.NewMsg(errs.CodeParamRequired, "missing path parameter: %s", key)
		}
		delete(params, key)
		rawUrl = rawUrl[:i] + url.PathEscape(fmt.Sprint(val)) + rawUrl[j+1:]
	}
}

// EncodeQuery encodes params as a sorted, escaped query string; []string values repeat the key.
func EncodeQuery(params map[string]interface{}) string {
	vals := url.Values{}
	for k, v := range params {
		if arr, ok := v.([]string); ok {
			for _, s := range arr {
				vals.Add(k, s)
			}
		} else {
			vals.Set(k, ParamStr(v))
		}
	}
	return vals.Encode()
}
