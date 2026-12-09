package hyperliquid

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
)

// kv is one member of an omap.
type kv struct {
	K string
	V interface{}
}

// omap is an ordered map. Hyperliquid hashes the msgpack encoding of an action, so the
// key order must match the order the exchange itself serializes (same as the official SDKs).
// It marshals to msgpack and to a JSON object in insertion order.
type omap []kv

func (m omap) MarshalJSON() ([]byte, error) {
	buf := []byte{'{'}
	for i, it := range m {
		if i > 0 {
			buf = append(buf, ',')
		}
		k, _ := json.Marshal(it.K)
		v, err := json.Marshal(it.V)
		if err != nil {
			return nil, err
		}
		buf = append(append(append(buf, k...), ':'), v...)
	}
	return append(buf, '}'), nil
}

// toMap converts to a plain map (used as EIP-712 message).
func (m omap) toMap() map[string]interface{} {
	res := make(map[string]interface{}, len(m))
	for _, it := range m {
		res[it.K] = it.V
	}
	return res
}

// packMsg appends the canonical msgpack encoding of v (shortest integer/str/array/map forms,
// identical to python msgpack.packb) to buf.
// Supported: nil, bool, string, ints, float64, []interface{}, omap.
func packMsg(buf []byte, v interface{}) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return append(buf, 0xc0), nil
	case bool:
		if x {
			return append(buf, 0xc3), nil
		}
		return append(buf, 0xc2), nil
	case int:
		return packInt(buf, int64(x)), nil
	case int64:
		return packInt(buf, x), nil
	case uint64:
		return packUint(buf, x), nil
	case float64:
		return binary.BigEndian.AppendUint64(append(buf, 0xcb), math.Float64bits(x)), nil
	case string:
		n := len(x)
		switch {
		case n < 32:
			buf = append(buf, 0xa0|byte(n))
		case n < 1<<8:
			buf = append(buf, 0xd9, byte(n))
		case n < 1<<16:
			buf = binary.BigEndian.AppendUint16(append(buf, 0xda), uint16(n))
		default:
			buf = binary.BigEndian.AppendUint32(append(buf, 0xdb), uint32(n))
		}
		return append(buf, x...), nil
	case []interface{}:
		buf = packHeader(buf, len(x), 0x90, 0xdc, 0xdd)
		var err error
		for _, it := range x {
			if buf, err = packMsg(buf, it); err != nil {
				return nil, err
			}
		}
		return buf, nil
	case omap:
		buf = packHeader(buf, len(x), 0x80, 0xde, 0xdf)
		var err error
		for _, it := range x {
			if buf, err = packMsg(buf, it.K); err != nil {
				return nil, err
			}
			if buf, err = packMsg(buf, it.V); err != nil {
				return nil, err
			}
		}
		return buf, nil
	}
	return nil, fmt.Errorf("msgpack: unsupported type %T", v)
}

// packHeader writes an array/map header: fix form below 16 items, 16 or 32 bit length otherwise.
func packHeader(buf []byte, n int, fix, b16, b32 byte) []byte {
	switch {
	case n < 16:
		return append(buf, fix|byte(n))
	case n < 1<<16:
		return binary.BigEndian.AppendUint16(append(buf, b16), uint16(n))
	}
	return binary.BigEndian.AppendUint32(append(buf, b32), uint32(n))
}

func packUint(buf []byte, x uint64) []byte {
	switch {
	case x < 128:
		return append(buf, byte(x))
	case x < 1<<8:
		return append(buf, 0xcc, byte(x))
	case x < 1<<16:
		return binary.BigEndian.AppendUint16(append(buf, 0xcd), uint16(x))
	case x < 1<<32:
		return binary.BigEndian.AppendUint32(append(buf, 0xce), uint32(x))
	}
	return binary.BigEndian.AppendUint64(append(buf, 0xcf), x)
}

func packInt(buf []byte, x int64) []byte {
	switch {
	case x >= 0:
		return packUint(buf, uint64(x))
	case x >= -32:
		return append(buf, byte(x))
	case x >= math.MinInt8:
		return append(buf, 0xd0, byte(x))
	case x >= math.MinInt16:
		return binary.BigEndian.AppendUint16(append(buf, 0xd1), uint16(x))
	case x >= math.MinInt32:
		return binary.BigEndian.AppendUint32(append(buf, 0xd2), uint32(x))
	}
	return binary.BigEndian.AppendUint64(append(buf, 0xd3), uint64(x))
}
