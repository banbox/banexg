package eodhd

import (
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// splitSymbol splits a banexg symbol or EODHD id at the last dot into the code and the suffix.
func splitSymbol(s string) (code, suffix string) {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// idOf maps a banexg symbol (AAPL.US, 600519.SH) to the EODHD id (AAPL.US, 600519.SHG). Suffixes that are not in
// the table (FOREX, CC, INDX, ...) already are EODHD exchange codes and pass through.
func idOf(symbol string) string {
	code, suffix := splitSymbol(symbol)
	if ex, ok := bySuffix[strings.ToUpper(suffix)]; ok {
		return code + "." + ex.code
	}
	return symbol
}

// symbolOf maps an EODHD id to the banexg symbol; the inverse of idOf.
func symbolOf(id string) string {
	code, exg := splitSymbol(id)
	if ex, ok := byCode[exg]; ok {
		return code + "." + ex.Suffix
	}
	return id
}

// locOf is the time zone of the exchange of a symbol or id, UTC when unknown.
func locOf(symbol string) *time.Location {
	_, suffix := splitSymbol(symbol)
	ex, ok := bySuffix[suffix]
	if !ok {
		ex, ok = byCode[suffix]
	}
	if ok {
		return ex.Loc()
	}
	return utc
}

// periodStart is the first calendar day of the week (Monday) or month holding ms, 00:00 in loc; other
// timeframes give the day.
func periodStart(ms int64, tf string, loc *time.Location) int64 {
	t := time.UnixMilli(ms).In(loc)
	switch tf {
	case "1M":
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc).UnixMilli()
	case "1w":
		return time.Date(t.Year(), t.Month(), t.Day()-(int(t.Weekday())+6)%7, 0, 0, 0, 0, loc).UnixMilli()
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).UnixMilli()
}

// jsonQuery asks every endpoint for JSON; all of them are GET.
func jsonQuery(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	params["fmt"] = "json"
	return params, nil
}

// auth puts the token into the Authorization header so it never lands in urls or logs (EODHD accepts both that and
// the api_token query parameter).
func auth(r *banexg.Req) *errs.Error {
	r.Header.Set("Authorization", "Bearer "+r.Creds.ApiKey)
	return nil
}

// mapApiError maps the documented statuses: 401 invalid token, 402 daily calls exhausted, 403 not in the plan
// (the demo token answers it for any other symbol), 404 unknown ticker, 429 minute limit. Bodies are plain text.
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	code := banexg.DataStatusCode(status)
	if code == 0 {
		return nil
	}
	msg := strings.TrimSpace(content)
	if len(msg) > 200 || strings.HasPrefix(msg, "<") {
		msg = ""
	}
	return errs.NewMsg(code, "eodhd HTTP %d %s", status, msg)
}

// get calls an endpoint with the {id} path value and query pairs, and returns the raw body.
func (e *EODHD) get(caller, method, id string, params map[string]interface{}, kv ...interface{}) (string, *errs.Error) {
	return e.CallApi(caller, method, banexg.AccParams(params, append([]interface{}{"id", id}, kv...)...))
}
