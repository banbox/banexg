package onchain

import (
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// Field is one member of an EIP-712 struct type.
type Field struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// TypedData is an EIP-712 typed data message. EIP712Domain must be present in Types.
type TypedData struct {
	Types       map[string][]Field
	PrimaryType string
	Domain      map[string]interface{}
	Message     map[string]interface{}
}

// Hash returns keccak256(0x1901 || domainSeparator || hashStruct(message)).
func (t *TypedData) Hash() ([]byte, error) {
	dom, err := t.hashStruct("EIP712Domain", t.Domain)
	if err != nil {
		return nil, err
	}
	msg, err := t.hashStruct(t.PrimaryType, t.Message)
	if err != nil {
		return nil, err
	}
	return Keccak256([]byte{0x19, 0x01}, dom, msg), nil
}

func (t *TypedData) hashStruct(name string, data map[string]interface{}) ([]byte, error) {
	enc, err := t.encodeData(name, data)
	if err != nil {
		return nil, err
	}
	return Keccak256(Keccak256([]byte(t.encodeType(name))), enc), nil
}

// encodeType renders the primary type followed by referenced struct types in name order.
func (t *TypedData) encodeType(primary string) string {
	deps := map[string]bool{}
	t.collect(primary, deps)
	delete(deps, primary)
	names := make([]string, 0, len(deps))
	for n := range deps {
		names = append(names, n)
	}
	sort.Strings(names)
	var sb strings.Builder
	for _, n := range append([]string{primary}, names...) {
		sb.WriteString(n + "(")
		for i, f := range t.Types[n] {
			if i > 0 {
				sb.WriteString(",")
			}
			sb.WriteString(f.Type + " " + f.Name)
		}
		sb.WriteString(")")
	}
	return sb.String()
}

func (t *TypedData) collect(name string, seen map[string]bool) {
	name = strings.SplitN(name, "[", 2)[0]
	fields, ok := t.Types[name]
	if !ok || seen[name] {
		return
	}
	seen[name] = true
	for _, f := range fields {
		t.collect(f.Type, seen)
	}
}

func (t *TypedData) encodeData(name string, data map[string]interface{}) ([]byte, error) {
	out := make([]byte, 0, 32*len(t.Types[name]))
	for _, f := range t.Types[name] {
		val, ok := data[f.Name]
		if !ok || val == nil {
			return nil, fmt.Errorf("eip712 %s.%s: missing member", name, f.Name)
		}
		v, err := t.encodeValue(f.Type, val)
		if err != nil {
			return nil, fmt.Errorf("eip712 %s.%s: %w", name, f.Name, err)
		}
		out = append(out, v...)
	}
	return out, nil
}

func (t *TypedData) encodeValue(typ string, val interface{}) ([]byte, error) {
	if strings.HasSuffix(typ, "]") {
		elem := typ[:strings.LastIndex(typ, "[")]
		items, ok := val.([]interface{})
		if !ok {
			return nil, fmt.Errorf("expect array for %s", typ)
		}
		var buf []byte
		for _, it := range items {
			e, err := t.encodeValue(elem, it)
			if err != nil {
				return nil, err
			}
			buf = append(buf, e...)
		}
		return Keccak256(buf), nil
	}
	if _, ok := t.Types[typ]; ok {
		m, ok := val.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("expect object for %s", typ)
		}
		return t.hashStruct(typ, m)
	}
	switch {
	case typ == "string":
		s, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("expect string, got %T", val)
		}
		return Keccak256([]byte(s)), nil
	case typ == "bytes":
		b, err := decodeHex(val)
		if err != nil {
			return nil, err
		}
		return Keccak256(b), nil
	case typ == "bool":
		b, ok := val.(bool)
		if !ok {
			return nil, fmt.Errorf("expect bool, got %T", val)
		}
		if b {
			return leftPad([]byte{1}), nil
		}
		return leftPad(nil), nil
	case typ == "address":
		b, err := decodeHex(val)
		if err != nil || len(b) != 20 {
			return nil, fmt.Errorf("invalid address %v", val)
		}
		return leftPad(b), nil
	case strings.HasPrefix(typ, "bytes"):
		n, err := strconv.Atoi(typ[5:])
		b, err2 := decodeHex(val)
		if err != nil || err2 != nil || len(b) != n || n > 32 {
			return nil, fmt.Errorf("invalid %s value %v", typ, val)
		}
		return append(b, make([]byte, 32-n)...), nil
	case strings.HasPrefix(typ, "uint"), strings.HasPrefix(typ, "int"):
		return encodeInt(typ, val)
	}
	return nil, fmt.Errorf("unsupported type %s", typ)
}

// encodeInt validates val against the uintN/intN range and returns its 32-byte (two's complement) encoding.
func encodeInt(typ string, val interface{}) ([]byte, error) {
	signed := !strings.HasPrefix(typ, "uint")
	bits := 256
	if sz := strings.TrimPrefix(strings.TrimPrefix(typ, "uint"), "int"); sz != "" {
		var err error
		if bits, err = strconv.Atoi(sz); err != nil || bits <= 0 || bits > 256 || bits%8 != 0 {
			return nil, fmt.Errorf("invalid type %s", typ)
		}
	}
	n, err := toBig(val)
	if err != nil {
		return nil, err
	}
	var lo, hi *big.Int
	if signed {
		hi = new(big.Int).Lsh(big.NewInt(1), uint(bits-1))
		lo = new(big.Int).Neg(hi)
	} else {
		hi = new(big.Int).Lsh(big.NewInt(1), uint(bits))
		lo = new(big.Int)
	}
	if n.Cmp(lo) < 0 || n.Cmp(hi) >= 0 {
		return nil, fmt.Errorf("value %s out of range for %s", n, typ)
	}
	if n.Sign() < 0 {
		n = new(big.Int).Add(n, new(big.Int).Lsh(big.NewInt(1), 256))
	}
	return leftPad(n.Bytes()), nil
}

func leftPad(b []byte) []byte {
	return append(make([]byte, 32-len(b)), b...)
}

func decodeHex(v interface{}) ([]byte, error) {
	switch x := v.(type) {
	case []byte:
		return x, nil
	case string:
		return hex.DecodeString(strings.TrimPrefix(x, "0x"))
	}
	return nil, fmt.Errorf("expect hex string, got %T", v)
}

func toBig(v interface{}) (*big.Int, error) {
	switch x := v.(type) {
	case *big.Int:
		return x, nil
	case int:
		return big.NewInt(int64(x)), nil
	case int64:
		return big.NewInt(x), nil
	case uint64:
		return new(big.Int).SetUint64(x), nil
	case float64:
		if x != math.Trunc(x) || math.IsInf(x, 0) || math.IsNaN(x) {
			return nil, fmt.Errorf("integer expected, got %v", x)
		}
		n, _ := new(big.Float).SetFloat64(x).Int(nil)
		return n, nil
	case string:
		n, ok := new(big.Int).SetString(x, 0)
		if !ok {
			return nil, fmt.Errorf("invalid integer %q", x)
		}
		return n, nil
	}
	return nil, fmt.Errorf("invalid integer %v", v)
}
