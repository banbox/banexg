package tqsdk

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"sync"

	"github.com/banbox/banexg/errs"
)

// tree is a JSON document kept as nested maps. DIFF servers keep a business snapshot and push
// JSON merge patches (RFC 7386) of it; the client mirrors the snapshot by merging every patch.
type tree = map[string]interface{}

// mergePatch applies a merge patch to dst in place: objects merge recursively, null deletes a key,
// everything else replaces.
func mergePatch(dst, patch tree) {
	for k, v := range patch {
		switch pv := v.(type) {
		case nil:
			delete(dst, k)
		case map[string]interface{}:
			sub, ok := dst[k].(map[string]interface{})
			if !ok {
				sub = tree{}
				dst[k] = sub
			}
			mergePatch(sub, pv)
		default:
			dst[k] = v
		}
	}
}

// store is a mutex guarded snapshot.
type store struct {
	mu   sync.RWMutex
	data tree
}

func newStore() *store { return &store{data: tree{}} }

// apply merges patches in order.
func (s *store) apply(patches []tree) {
	s.mu.Lock()
	for _, p := range patches {
		mergePatch(s.data, p)
	}
	s.mu.Unlock()
}

// read runs fn on the snapshot under the read lock; fn must not retain references.
func (s *store) read(fn func(root tree)) {
	s.mu.RLock()
	fn(s.data)
	s.mu.RUnlock()
}

// write runs fn on the snapshot under the write lock.
func (s *store) write(fn func(root tree)) {
	s.mu.Lock()
	fn(s.data)
	s.mu.Unlock()
}

// reset drops the snapshot (after a reconnect the server sends a complete one again).
func (s *store) reset() {
	s.mu.Lock()
	s.data = tree{}
	s.mu.Unlock()
}

// at walks nested objects by key; nil when any step is missing.
func at(root tree, path ...string) tree {
	cur := root
	for _, k := range path {
		next, _ := cur[k].(map[string]interface{})
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

// num reads a number; strings ("-", "NaN") and missing keys give NaN like the Python client's prototype defaults.
func num(m tree, key string) float64 {
	switch v := m[key].(type) {
	case float64:
		return v
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return math.NaN()
}

// numOr is num with a default for NaN.
func numOr(m tree, key string, def float64) float64 {
	if v := num(m, key); !math.IsNaN(v) {
		return v
	}
	return def
}

func str(m tree, key string) string {
	s, _ := m[key].(string)
	return s
}

// decodeFrame parses a DIFF frame. The server writes NaN/Infinity as bare tokens, which are not valid JSON;
// they are replaced by null (a deleted key reads back as NaN).
func decodeFrame(raw []byte) (tree, error) {
	if bytes.Contains(raw, []byte("NaN")) || bytes.Contains(raw, []byte("Infinity")) {
		raw = scrubNonFinite(raw)
	}
	var res tree
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res, nil
}

// scrubNonFinite replaces the bare tokens NaN, Infinity and -Infinity outside of strings by null.
func scrubNonFinite(raw []byte) []byte {
	out := make([]byte, 0, len(raw))
	inStr := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inStr {
			out = append(out, c)
			if c == '\\' && i+1 < len(raw) {
				i++
				out = append(out, raw[i])
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			out = append(out, c)
		case bytes.HasPrefix(raw[i:], []byte("-Infinity")):
			out = append(out, "null"...)
			i += len("-Infinity") - 1
		case bytes.HasPrefix(raw[i:], []byte("Infinity")):
			out = append(out, "null"...)
			i += len("Infinity") - 1
		case bytes.HasPrefix(raw[i:], []byte("NaN")):
			out = append(out, "null"...)
			i += len("NaN") - 1
		default:
			out = append(out, c)
		}
	}
	return out
}

// frameData returns the patches of an rtn_data frame, or nil for other packets.
func frameData(frame tree) []tree {
	if frame["aid"] != "rtn_data" {
		return nil
	}
	arr, _ := frame["data"].([]interface{})
	res := make([]tree, 0, len(arr))
	for _, it := range arr {
		if p, ok := it.(map[string]interface{}); ok {
			res = append(res, p)
		}
	}
	return res
}

func decodeStrings(content string) ([]string, *errs.Error) {
	var arr []string
	if err := json.Unmarshal([]byte(content), &arr); err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	return arr, nil
}
