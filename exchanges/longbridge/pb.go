package longbridge

import (
	"strconv"

	"google.golang.org/protobuf/encoding/protowire"
)

// Minimal protobuf wire codec for the few Longbridge messages in use
// (https://github.com/longbridge/openapi-protobufs). Only strings, varints and nested messages occur.

// pbMsg is a decoded message: raw values grouped by field number (varint -> uint64, bytes -> []byte).
type pbMsg map[protowire.Number][]interface{}

func pbDecode(b []byte) pbMsg {
	m := pbMsg{}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		var v interface{}
		switch typ {
		case protowire.VarintType:
			v, n = protowire.ConsumeVarint(b)
		case protowire.BytesType:
			var raw []byte
			raw, n = protowire.ConsumeBytes(b)
			v = raw
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			break
		}
		if v != nil {
			m[num] = append(m[num], v)
		}
		b = b[n:]
	}
	return m
}

func (m pbMsg) str(n protowire.Number) string {
	if vs := m[n]; len(vs) > 0 {
		if b, ok := vs[len(vs)-1].([]byte); ok {
			return string(b)
		}
	}
	return ""
}

func (m pbMsg) strs(n protowire.Number) []string {
	var res []string
	for _, v := range m[n] {
		if b, ok := v.([]byte); ok {
			res = append(res, string(b))
		}
	}
	return res
}

func (m pbMsg) int(n protowire.Number) int64 {
	if vs := m[n]; len(vs) > 0 {
		if u, ok := vs[len(vs)-1].(uint64); ok {
			return int64(u)
		}
	}
	return 0
}

// num parses a decimal string field.
func (m pbMsg) num(n protowire.Number) float64 {
	f, _ := strconv.ParseFloat(m.str(n), 64)
	return f
}

func (m pbMsg) msg(n protowire.Number) pbMsg {
	if vs := m[n]; len(vs) > 0 {
		if b, ok := vs[len(vs)-1].([]byte); ok {
			return pbDecode(b)
		}
	}
	return nil
}

func (m pbMsg) msgs(n protowire.Number) []pbMsg {
	var res []pbMsg
	for _, v := range m[n] {
		if b, ok := v.([]byte); ok {
			res = append(res, pbDecode(b))
		}
	}
	return res
}

// pbEnc builds a message; zero values are skipped (proto3).
type pbEnc []byte

func (p pbEnc) str(n protowire.Number, s string) pbEnc {
	if s == "" {
		return p
	}
	p = protowire.AppendTag(p, n, protowire.BytesType)
	return protowire.AppendString(p, s)
}

func (p pbEnc) strs(n protowire.Number, ss ...string) pbEnc {
	for _, s := range ss {
		p = protowire.AppendTag(p, n, protowire.BytesType)
		p = protowire.AppendString(p, s)
	}
	return p
}

func (p pbEnc) int(n protowire.Number, v int64) pbEnc {
	if v == 0 {
		return p
	}
	p = protowire.AppendTag(p, n, protowire.VarintType)
	return protowire.AppendVarint(p, uint64(v))
}

// ints appends a repeated int field unpacked (always accepted by decoders).
func (p pbEnc) ints(n protowire.Number, vs ...int64) pbEnc {
	for _, v := range vs {
		p = protowire.AppendTag(p, n, protowire.VarintType)
		p = protowire.AppendVarint(p, uint64(v))
	}
	return p
}

func (p pbEnc) bool(n protowire.Number, v bool) pbEnc {
	if !v {
		return p
	}
	return p.int(n, 1)
}

func (p pbEnc) msg(n protowire.Number, sub pbEnc) pbEnc {
	p = protowire.AppendTag(p, n, protowire.BytesType)
	return protowire.AppendBytes(p, sub)
}
