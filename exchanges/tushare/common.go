package tushare

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	dayLayout = "20060102"
	minLayout = "2006-01-02 15:04:05"
	isoLayout = "2006-01-02"
	dayMS     = int64(24 * 3600 * 1000)
)

var cnLoc = banexg.MicOf("XSHG").Loc() // trade dates and times are Beijing time

// Row is one record of a response table, keyed by field name. Numbers are float64, missing values nil.
type Row = map[string]interface{}

func cnTime(ms int64, layout string) string {
	return time.UnixMilli(ms).In(cnLoc).Format(layout)
}

// parseCn parses a Beijing time string into unix milliseconds (0 when empty or invalid).
func parseCn(layout, s string) int64 {
	t, err := time.ParseInLocation(layout, s, cnLoc)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

func str(r Row, key string) string {
	switch v := r[key].(type) {
	case string:
		return v
	case float64:
		return utils.FmtFloat(v)
	}
	return ""
}

func num(r Row, key string) float64 {
	switch v := r[key].(type) {
	case float64:
		return v
	case string:
		return utils.StrToFloat(v)
	}
	return 0
}

// makeSign builds the POST body {api_name, token, params, fields}; every interface needs the token.
func makeSign(e *Tushare) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		if len(e.Accounts) == 0 {
			return &banexg.HttpReq{Private: true, Error: errs.NewMsg(errs.CodeCredsRequired,
				"tushare requires the token: set option ApiKey (https://tushare.pro/document/1?doc_id=39)")}
		}
		accID, creds, err := e.GetAccountCreds(e.PopAccName(params))
		if err != nil {
			return &banexg.HttpReq{Error: err, Private: true}
		}
		fields := utils.PopMapVal(params, paramFields, "")
		body, _ := utils.MarshalString(map[string]interface{}{
			"api_name": api.More["api"], "token": creds.ApiKey, "params": params, "fields": fields,
		})
		headers := http.Header{}
		headers.Set("Content-Type", "application/json")
		return &banexg.HttpReq{AccName: accID, Url: api.Url, Method: api.Method, Headers: headers, Body: body, Private: true}
	}
}

type response struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data *struct {
		Fields []string        `json:"fields"`
		Items  [][]interface{} `json:"items"`
	} `json:"data"`
}

// bodyCodes maps substrings of Tushare error messages to neutral codes. Business errors come with HTTP 200 and
// a numeric code that is not documented in detail (2002 means permission, 40101 an invalid token as observed,
// 40203 is used for both a missing permission and the rate limit), so the message decides.
var bodyCodes = []struct {
	sub  string
	code int
}{
	{"最多访问", errs.CodeRateLimit},
	{"token", errs.CodeAccKeyError},
	{"权限", errs.CodeForbidden},
	{"积分", errs.CodeForbidden},
}

// mapBodyError turns {"code":40203,"msg":"..."} responses into errors; code 0 is success.
func mapBodyError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp response
	if err := json.Unmarshal([]byte(content), &rsp); err != nil || rsp.Code == 0 {
		return nil
	}
	lower := strings.ToLower(rsp.Msg)
	for _, it := range bodyCodes {
		if strings.Contains(lower, it.sub) {
			return errs.NewMsg(it.code, "%s", rsp.Msg)
		}
	}
	code := errs.CodeInvalidRequest
	switch rsp.Code {
	case 2002:
		code = errs.CodeForbidden
	case 40101:
		code = errs.CodeAccKeyError
	}
	return errs.NewMsg(code, "%s (code %d)", rsp.Msg, rsp.Code)
}

// query calls a Tushare interface and returns its rows. fields is the comma separated column list ("" = defaults).
func (e *Tushare) query(caller, method string, params map[string]interface{}, fields string) ([]Row, *errs.Error) {
	args := utils.SafeParams(params)
	if fields != "" {
		args[paramFields] = fields
	}
	content, err := e.CallApi(caller, method, args)
	if err != nil {
		return nil, err
	}
	var rsp response
	if err_ := json.Unmarshal([]byte(content), &rsp); err_ != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err_)
	}
	if rsp.Data == nil {
		return nil, nil
	}
	rows := make([]Row, len(rsp.Data.Items))
	for i, item := range rsp.Data.Items {
		row := make(Row, len(rsp.Data.Fields))
		for j, name := range rsp.Data.Fields {
			if j < len(item) {
				row[name] = item[j]
			}
		}
		rows[i] = row
	}
	return rows, nil
}

// fetchBack queries an interface that returns the newest rows first and pages backwards through end_date until
// a page is not full, start_date is passed, or `limit` rows (when > 0) are collected. dateKey is the row field
// holding the date, formatted as layout; step is its resolution.
func (e *Tushare) fetchBack(caller, method string, args map[string]interface{}, fields, dateKey, layout string,
	step time.Duration, limit int) ([]Row, *errs.Error) {
	size, ok := pageCaps[method]
	if !ok {
		size = defPageCap
	}
	args = utils.SafeParams(args)
	var all []Row
	for {
		rows, err := e.query(caller, method, args, fields)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if len(rows) < size || limit > 0 && len(all) >= limit {
			return all, nil
		}
		oldest := int64(0)
		for _, r := range rows {
			if ms := parseCn(layout, str(r, dateKey)); ms > 0 && (oldest == 0 || ms < oldest) {
				oldest = ms
			}
		}
		if oldest == 0 {
			return all, nil
		}
		end := time.UnixMilli(oldest).In(cnLoc).Add(-step).Format(layout)
		if start, _ := args["start_date"].(string); start != "" && end < start {
			return all, nil
		}
		args["end_date"] = end
	}
}
