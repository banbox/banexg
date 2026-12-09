package longbridge

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// codeMap maps documented Longbridge codes (HTTP envelope and quote gateway) to neutral codes.
var codeMap = map[int]int{
	403201: errs.CodeAccKeyError, 403203: errs.CodeAccKeyError, 403202: errs.CodeDuplicateRequest,
	403205: errs.CodeForbidden, 403308: errs.CodeForbidden, 401003: errs.CodeUnauthorized,
	429001: errs.CodeRateLimit, 429002: errs.CodeRateLimit, 500000: errs.CodeServerError,
	301600: errs.CodeParamInvalid, 301602: errs.CodeServerError, 301603: errs.CodeDataNotFound,
	301604: errs.CodeForbidden, 301606: errs.CodeRateLimit, 301607: errs.CodeParamInvalid,
}

func newLbError(code int, msg string) *errs.Error {
	c, ok := codeMap[code]
	if !ok {
		c = errs.CodeExchangeError
	}
	return errs.NewMsg(c, "longbridge %d: %s", code, msg)
}

// mapApiError turns failed HTTP responses ({"code":..,"message":..}) into neutral errors.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp envelope
	if json.Unmarshal([]byte(content), &rsp) != nil || rsp.code() == 0 {
		return nil
	}
	return newLbError(rsp.code(), rsp.Message)
}

// gatewayError maps a non-zero status of a gateway response (body is control.Error{code,msg}).
func gatewayError(status byte, body []byte) *errs.Error {
	m := pbDecode(body)
	if code := int(m.int(1)); code != 0 {
		return newLbError(code, m.str(2))
	}
	codes := map[byte]int{1: errs.CodeTimeout, 3: errs.CodeParamInvalid, 5: errs.CodeUnauthorized, 7: errs.CodeServerError}
	c, ok := codes[status]
	if !ok {
		c = errs.CodeExchangeError
	}
	return errs.NewMsg(c, "longbridge gateway status %d: %s", status, m.str(2))
}

// unwrap checks the envelope of a REST response; the OAuth token endpoint has none.
func unwrap(api *banexg.Entry, content string) (string, *errs.Error) {
	if api.More["form"] == true {
		return content, nil
	}
	var rsp envelope
	if err := json.Unmarshal([]byte(content), &rsp); err != nil {
		return "", errs.New(errs.CodeUnmarshalFail, err)
	}
	return string(rsp.Data), rsp.err()
}

// envelope is the REST response wrapper; code is a number or a numeric string.
type envelope struct {
	Code    json.RawMessage `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (r *envelope) code() int {
	var n json.Number
	if json.Unmarshal(r.Code, &n) != nil {
		var s string
		_ = json.Unmarshal(r.Code, &s)
		n = json.Number(s)
	}
	v, _ := n.Int64()
	return int(v)
}

func (r *envelope) err() *errs.Error {
	if c := r.code(); c != 0 {
		return newLbError(c, r.Message)
	}
	return nil
}
