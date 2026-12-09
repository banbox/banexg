package utils

import (
	"encoding/json"
	"sync/atomic"
)

// Info is the venue's original payload behind a normalized struct. It stays unparsed until first read:
// Map parses once and caches. A nil *Info is valid and reads as empty. Build it with NewInfo (raw JSON,
// kept without copying) or InfoOf (a Go value, for non-JSON protocols or payloads merged from several sources).
type Info struct {
	raw []byte
	val any
	m   atomic.Pointer[map[string]interface{}]
}

// NewInfo keeps raw JSON as Info. The slice is referenced, not copied: the caller must not modify it afterwards.
func NewInfo(raw []byte) *Info {
	if len(raw) == 0 {
		return nil
	}
	return &Info{raw: raw}
}

// InfoOf keeps a Go value as Info; a map[string]interface{} is served as is, anything else is converted
// through JSON when first read.
func InfoOf(v any) *Info {
	if v == nil {
		return nil
	}
	i := &Info{val: v}
	if m, ok := v.(map[string]interface{}); ok {
		if m == nil {
			return nil
		}
		i.m.Store(&m)
	}
	return i
}

// Raw returns the original JSON (marshaled from the Go value when built by InfoOf).
func (i *Info) Raw() []byte {
	if i == nil {
		return nil
	}
	if i.raw == nil && i.val != nil {
		b, _ := json.Marshal(i.val)
		return b
	}
	return i.raw
}

// Map returns the payload as a generic map (numbers are float64), parsed on the first call and cached.
// The result is shared: do not modify it.
func (i *Info) Map() map[string]interface{} {
	if i == nil {
		return nil
	}
	if p := i.m.Load(); p != nil {
		return *p
	}
	var m map[string]interface{}
	_ = json.Unmarshal(i.Raw(), &m)
	i.m.CompareAndSwap(nil, &m)
	return *i.m.Load()
}

// Get returns the value of a top level key, or nil.
func (i *Info) Get(key string) interface{} {
	return i.Map()[key]
}

// Decode unmarshals the payload into out.
func (i *Info) Decode(out interface{}) error {
	raw := i.Raw()
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// MarshalJSON writes the original JSON as is.
func (i *Info) MarshalJSON() ([]byte, error) {
	if raw := i.Raw(); len(raw) > 0 {
		return raw, nil
	}
	return []byte("null"), nil
}

// UnmarshalJSON keeps a copy of the JSON text.
func (i *Info) UnmarshalJSON(b []byte) error {
	i.raw = append([]byte(nil), b...)
	i.val = nil
	i.m.Store(nil)
	return nil
}
