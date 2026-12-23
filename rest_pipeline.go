package banexg

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// The REST pipeline: a venue that sets Exchange.Auth (and no Sign of its own) gets account selection, the no-trade
// guard, path filling, the query/body split, the clock, retries and caching from the base. It only adds headers and
// signatures (Auth), unwraps its response envelope (Unwrap) and, if needed, splits parameters differently (Split).
// Sign stays the escape hatch of gateway and RPC style venues.

// Req is a request being built, handed to Exchange.Auth.
type Req struct {
	Api     *Entry
	AccName string
	Url     string                 // endpoint url, path parameters filled, without query
	Query   string                 // encoded query string; Auth may append to it
	Params  map[string]interface{} // body parameters, already encoded into Body as JSON
	Body    string                 // Auth may replace it
	Header  http.Header
	Creds   *Credential // set for Entry.Auth endpoints, nil for public ones
	TS      int64       // unix ms, the venue clock for private requests: timestamps and nonces come from here
}

// Path is the escaped path of the request url, PathQuery with the query appended.
func (r *Req) Path() string {
	if u, err := url.Parse(r.Url); err == nil {
		return u.EscapedPath()
	}
	return ""
}

func (r *Req) PathQuery() string {
	if r.Query == "" {
		return r.Path()
	}
	return r.Path() + "?" + r.Query
}

// FuncAuth adds the headers and the signature of a request; it runs for public requests too (Creds nil).
type FuncAuth = func(r *Req) *errs.Error

// FuncUnwrap checks the envelope of a successful HTTP response and returns its payload, or the business error.
type FuncUnwrap = func(api *Entry, content string) (string, *errs.Error)

// FuncSplit splits the parameters of a request into query and body parameters.
type FuncSplit = func(api *Entry, params map[string]interface{}) (query, body map[string]interface{})

// SplitByMethod is the default FuncSplit: GET and DELETE send everything as query, the others as body.
func SplitByMethod(api *Entry, params map[string]interface{}) (query, body map[string]interface{}) {
	if api.Method == http.MethodGet || api.Method == http.MethodDelete {
		return params, nil
	}
	return nil, params
}

// signRest is the Sign of venues that use the pipeline.
func (e *Exchange) signRest(api *Entry, args map[string]interface{}) *HttpReq {
	params := utils.SafeParams(args)
	fail := func(err *errs.Error) *HttpReq { return &HttpReq{Error: err, Private: api.Auth} }
	r := &Req{Api: api, AccName: e.PopAccName(params), Header: http.Header{}, TS: e.MilliSeconds()}
	if api.Auth {
		r.TS = e.VenueMilliSeconds()
	}
	if err := e.CheckRiskyAllowed(api, r.AccName); err != nil {
		return fail(err)
	}
	var err *errs.Error
	if r.Url, err = utils.FillPath(api.Url, params); err != nil {
		return fail(err)
	}
	split := e.Split
	if split == nil {
		split = SplitByMethod
	}
	query, body := split(api, params)
	r.Query, r.Params = utils.UrlEncodeMap(query, true), body
	r.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		r.Body, _ = utils.MarshalString(body)
		r.Header.Set("Content-Type", "application/json")
	}
	if api.Auth {
		if r.AccName, r.Creds, err = e.GetAccountCreds(r.AccName); err != nil {
			return fail(err)
		}
	}
	if err = e.Auth(r); err != nil {
		return fail(err)
	}
	if r.Query != "" {
		r.Url += "?" + r.Query
	}
	return &HttpReq{AccName: r.AccName, Url: r.Url, Method: api.Method, Headers: r.Header, Body: r.Body, Private: api.Auth}
}

// RequestItem calls an endpoint and decodes its payload as one object.
func RequestItem[T any](e *Exchange, caller, method string, params map[string]interface{}) (*T, *Info, *errs.Error) {
	return utils.ItemOf[T](e.RequestData(caller, method, params))
}

// RequestList calls an endpoint and decodes its payload as a list.
func RequestList[T any](e *Exchange, caller, method string, params map[string]interface{}) ([]*T, []*Info, *errs.Error) {
	return utils.ListOf[T](e.RequestData(caller, method, params))
}

// RequestData is CallApi returning the payload as raw JSON.
func (e *Exchange) RequestData(caller, method string, params map[string]interface{}) (json.RawMessage, *errs.Error) {
	content, err := e.CallApi(caller, method, params)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(content), nil
}

// ErrMap translates venue error codes into errs codes: the code table first, then message keywords in order.
type ErrMap struct {
	Codes map[string]int
	Words []ErrWords
}

// ErrWords matches a lower-cased message containing any of Any and, when set, also any of And.
type ErrWords struct {
	Code     int
	Any, And []string
}

// New converts a venue code and message into a neutral error (CodeExchangeError when nothing matches); the native
// code is not exposed.
func (m *ErrMap) New(code, message string) *errs.Error {
	res, ok := m.Codes[code]
	if !ok {
		res = errs.CodeExchangeError
		msg := strings.ToLower(message)
		has := func(w string) bool { return strings.Contains(msg, w) }
		for _, w := range m.Words {
			if slices.ContainsFunc(w.Any, has) && (len(w.And) == 0 || slices.ContainsFunc(w.And, has)) {
				res = w.Code
				break
			}
		}
	}
	return errs.NewMsg(res, "%s", message)
}
