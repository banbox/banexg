package databento

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var (
	// continuousRe matches continuous symbols: ROOT.RULE.RANK such as ES.c.0, CL.n.1, ZN.v.0.
	continuousRe = regexp.MustCompile(`^([A-Za-z0-9]+)\.([cnvCNV])\.(\d+)$`)
	// stdRe matches the standard symbol of a dated future: product + contract month YYMM (ES2612).
	stdRe = regexp.MustCompile(`^([A-Z0-9]+)(\d{4})$`)
)

// auth is HTTP Basic auth with the API key as user name and an empty password; POST params travel as a form body
// (as the official clients do). The key only ever goes into the header.
func auth(r *banexg.Req) *errs.Error {
	r.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(r.Creds.ApiKey+":")))
	if r.Api.Method == http.MethodPost {
		r.Body = utils.UrlEncodeMap(r.Params, true)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return nil
}

// mapApiError maps failed responses. The body is {"detail": "message"} or {"detail": {"case": "...",
// "message": "...", "payload": {...}}}. 422 carries the specific cases (symbology_invalid_request,
// data_start_before_available_start ...).
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var body struct {
		Detail json.RawMessage `json:"detail"`
	}
	var detail struct {
		Case    string `json:"case"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal([]byte(content), &body)
	if json.Unmarshal(body.Detail, &detail) != nil {
		_ = json.Unmarshal(body.Detail, &detail.Message)
	}
	msg := strings.TrimSpace(detail.Case + " " + detail.Message)
	code := banexg.DataStatusCode(status)
	if code == 0 {
		return nil // let the shared HTTP status mapping decide
	}
	if status == http.StatusUnprocessableEntity && strings.Contains(detail.Case, "symbology") {
		code = errs.CodeSymbolInvalid
	}
	return errs.NewMsg(code, "databento HTTP %d %s", status, msg)
}

// dataset returns the dataset of a call: params[banexg.ParamFeed] (removed from args) or the option.
func (e *Databento) dataset(args map[string]interface{}) string {
	return utils.PopMapVal(args, banexg.ParamFeed, e.defDataset)
}

// call requests an endpoint and returns the raw body.
func (e *Databento) call(caller, method string, args map[string]interface{}, kv ...interface{}) (string, *errs.Error) {
	return e.CallApi(caller, method, banexg.AccParams(args, kv...))
}

// fetchRows queries get_range as JSON lines and decodes every record. start and end are unix ms, end is exclusive.
func fetchRows[T any](e *Databento, caller, dataset, schema, stype, symbols string, startMS, endMS int64, limit int, args map[string]interface{}) ([]*T, *errs.Error) {
	kv := []interface{}{"dataset", dataset, "schema", schema, "encoding", "json", "stype_in", stype, "stype_out", "instrument_id",
		"symbols", symbols, "start", ms2ns(startMS), "end", ms2ns(endMS)}
	if limit > 0 {
		kv = append(kv, "limit", limit)
	}
	content, err := e.call(caller, MethodGetRange, args, kv...)
	if err != nil {
		return nil, err
	}
	rows, _, err := utils.DecodeRows[T](splitLines(content))
	return rows, err
}

// splitLines splits a JSON Lines body into its records.
func splitLines(content string) []json.RawMessage {
	var rows []json.RawMessage
	for _, line := range strings.Split(content, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			rows = append(rows, json.RawMessage(line))
		}
	}
	return rows
}

// i64 parses a 64 bit integer text field (0 when empty or invalid).
func i64(s utils.Str) int64 {
	v, _ := strconv.ParseInt(string(s), 10, 64)
	return v
}

// px converts a fixed point price (1e-9 units) to float; the null price i64::MAX gives ok=false.
func px(s utils.Str) (float64, bool) {
	v, err := strconv.ParseInt(string(s), 10, 64)
	if err != nil || v == math.MaxInt64 {
		return 0, false
	}
	return float64(v) / pxScale, true
}

// qty converts a statistics quantity; the null values (i64::MAX, or i32::MAX of older DBN versions) give ok=false.
func qty(s utils.Str) (float64, bool) {
	v, err := strconv.ParseInt(string(s), 10, 64)
	if err != nil || v == math.MaxInt64 || v == undefQty {
		return 0, false
	}
	return float64(v), true
}

// tsMS converts a nanosecond timestamp text to unix ms; the null timestamp u64::MAX and 0 give 0.
func tsMS(s utils.Str) int64 {
	if string(s) == undefTsText {
		return 0
	}
	v, _ := strconv.ParseInt(string(s), 10, 64)
	return v / nsPerMs
}

// rawCandidates lists the raw symbols a standard symbol (ES2612) may have on the venue: the month letter followed
// by a one digit year (ESZ6) or a two digit year (ESZ26); symbols that do not exist are reported as unresolved by
// the API, which still answers for the others.
func rawCandidates(product, yymm string) []string {
	mm, _ := strconv.Atoi(yymm[2:])
	if mm < 1 || mm > 12 {
		return nil
	}
	pre := product + string(monthCodes[mm-1])
	return []string{pre + yymm[1:2], pre + yymm[:2]}
}

// querySyms maps a banexg symbol to the stype_in and the symbols parameter of a request:
// continuous (ES.c.0), a standard symbol of the loaded catalog or YYMM form (ES2612), else a raw symbol (ESZ6).
func (e *Databento) querySyms(symbol string) (stype, symbols string) {
	if m := continuousRe.FindStringSubmatch(symbol); m != nil {
		return "continuous", strings.ToUpper(m[1]) + "." + strings.ToLower(m[2]) + "." + m[3]
	}
	up := strings.ToUpper(strings.TrimSpace(symbol))
	if m, ok := e.GetMarketBy(up); ok {
		return "raw_symbol", m.ID
	}
	if m := stdRe.FindStringSubmatch(up); m != nil {
		if raws := rawCandidates(m[1], m[2]); raws != nil {
			return "raw_symbol", strings.Join(raws, ",")
		}
	}
	return "raw_symbol", up
}

// stdSymbol is the standard symbol of a dated future: product + YYMM, as in the tradovate adapter.
func stdSymbol(product string, year, month int) string {
	return fmt.Sprintf("%s%02d%02d", product, year%100, month)
}

// parseISO parses the RFC 3339 timestamps of metadata responses to unix ms (0 when empty or invalid).
func parseISO(s string) int64 {
	return utils.ParseTimeMs(s)
}

func dateStr(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.DateOnly)
}

// backfill collects the latest n items ending at end: it fetches [end-span, end) and triples the span until n items
// came back or the start of the data is reached. Every fetch is billed by Databento, so spans start close to the estimate.
func backfill[T any](dataStart, end, span int64, n int, fetch func(start int64) ([]T, *errs.Error)) ([]T, *errs.Error) {
	for i := 0; ; i++ {
		start := max(end-span, dataStart)
		items, err := fetch(start)
		if err != nil || len(items) >= n || start <= dataStart || i >= maxWidens {
			return items, err
		}
		span *= 3
	}
}

// ms2ns formats unix ms as the nanosecond text the API takes for start and end.
func ms2ns(ms int64) string {
	return strconv.FormatInt(ms*nsPerMs, 10)
}
