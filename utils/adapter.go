package utils

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"maps"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg/errs"
)

// Num decodes a JSON number or numeric string; "" and null become 0.
type Num float64

func (n *Num) UnmarshalJSON(b []byte) error {
	b = bytes.Trim(bytes.TrimSpace(b), `"`)
	if len(b) == 0 || string(b) == "null" {
		*n = 0
		return nil
	}
	v, err := strconv.ParseFloat(string(b), 64)
	*n = Num(v)
	return err
}

// Str decodes a JSON string or number into its text (ids arrive as strings or 64 bit integers); null becomes "".
type Str string

func (s *Str) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if string(b) == "null" {
		*s = ""
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		u, err := strconv.Unquote(string(b))
		*s = Str(u)
		return err
	}
	*s = Str(b)
	return nil
}

// FmtFloat formats v in plain decimal notation with the shortest exact digits.
func FmtFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// RoundTo rounds v to the given number of decimals.
func RoundTo(v float64, decimals int) float64 {
	pow := math.Pow10(decimals)
	return math.Round(v*pow) / pow
}

// RandHex returns n random bytes as 2n lowercase hex characters (nonces, client order ids).
func RandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// StrToFloat parses a decimal string, returning 0 when invalid.
func StrToFloat(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// ParseTimeMs parses an RFC3339 timestamp into unix milliseconds (0 when empty or invalid).
func ParseTimeMs(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// UnmarshalTo decodes JSON into out, wrapping failures as errs.CodeUnmarshalFail.
func UnmarshalTo(raw []byte, out interface{}) *errs.Error {
	if err := json.Unmarshal(raw, out); err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	return nil
}

// DecodeItem decodes raw JSON once into a typed value; the row's raw bytes are kept (unparsed) as its Info.
func DecodeItem[T any](raw json.RawMessage) (*T, *Info, *errs.Error) {
	var item T
	if err := UnmarshalTo(raw, &item); err != nil {
		return nil, nil, err
	}
	return &item, NewInfo(raw), nil
}

// DecodeRows decodes each raw JSON row into a typed value plus its Info (see DecodeItem).
func DecodeRows[T any](rows []json.RawMessage) ([]*T, []*Info, *errs.Error) {
	items := make([]*T, 0, len(rows))
	infos := make([]*Info, 0, len(rows))
	slab := make([]Info, len(rows)) // one allocation for all rows' Info
	for i, row := range rows {
		item := new(T)
		if err := UnmarshalTo(row, item); err != nil {
			return nil, nil, err
		}
		slab[i].raw = row
		items = append(items, item)
		infos = append(infos, &slab[i])
	}
	return items, infos, nil
}

// DecodeList decodes a raw JSON array via DecodeRows.
func DecodeList[T any](raw json.RawMessage) ([]*T, []*Info, *errs.Error) {
	var rows []json.RawMessage
	if err := UnmarshalTo(raw, &rows); err != nil {
		return nil, nil, err
	}
	return DecodeRows[T](rows)
}

// ItemOf decodes the result of a raw request (pass `request(...)` directly): see DecodeItem.
func ItemOf[T any](raw json.RawMessage, err *errs.Error) (*T, *Info, *errs.Error) {
	if err != nil {
		return nil, nil, err
	}
	return DecodeItem[T](raw)
}

// ListOf decodes the array result of a raw request (pass `request(...)` directly): see DecodeList.
func ListOf[T any](raw json.RawMessage, err *errs.Error) ([]*T, []*Info, *errs.Error) {
	if err != nil {
		return nil, nil, err
	}
	return DecodeList[T](raw)
}

// Clip keeps `limit` rows of ascending items: the newest (last) ones when latest, else the first ones.
func Clip[T any](items []T, latest bool, limit int) []T {
	if limit <= 0 || len(items) <= limit {
		return items
	}
	if latest {
		return items[len(items)-limit:]
	}
	return items[:limit]
}

// Fields is a JSON object read key by key. encoding/json matches struct fields case-insensitively, so pushes
// whose single letter keys differ only in case (e/E, s/S, t/T) must be read through Fields instead.
type Fields map[string]json.RawMessage

// DecodeFields splits a JSON object into its members.
func DecodeFields(raw []byte) (Fields, *errs.Error) {
	var f Fields
	return f, UnmarshalTo(raw, &f)
}

// Str reads a member as text (numbers and booleans give their literal).
func (f Fields) Str(k string) string {
	var s Str
	_ = s.UnmarshalJSON(f[k])
	return string(s)
}

// Num reads a numeric member (number or numeric string); missing or invalid gives 0.
func (f Fields) Num(k string) float64 {
	var n Num
	_ = n.UnmarshalJSON(f[k])
	return float64(n)
}

// Int reads a numeric member as an integer.
func (f Fields) Int(k string) int64 { return int64(f.Num(k)) }

// Bool reports whether a member is true (or the text "true").
func (f Fields) Bool(k string) bool { return f.Str(k) == "true" }

// CursorPages walks a cursor paged endpoint until limit rows were read or it is exhausted. Each request is a copy of
// base with sizeKey = min(rows left, maxSize) and "cursor"; fetch returns the number of rows it added and the next
// cursor ("" stops, so does an unchanged one, which would repeat the page forever).
func CursorPages(base map[string]interface{}, sizeKey string, maxSize, limit int,
	fetch func(req map[string]interface{}) (int, string, *errs.Error)) *errs.Error {
	cursor := ""
	for got := 0; got < limit; {
		req := make(map[string]interface{}, len(base)+2)
		maps.Copy(req, base)
		req[sizeKey] = min(limit-got, maxSize)
		if cursor != "" {
			req["cursor"] = cursor
		}
		n, next, err := fetch(req)
		if err != nil {
			return err
		}
		got += n
		if n == 0 || next == "" || next == cursor {
			break
		}
		cursor = next
	}
	return nil
}

// PadZero left pads a code with zeros to width.
func PadZero(code string, width int) string {
	return strings.Repeat("0", max(width-len(code), 0)) + code
}
