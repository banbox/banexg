package stark

import (
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/banbox/banexg/onchain"
)

var (
	mask250      = new(big.Int).Sub(new(big.Int).Lsh(one, 250), one)
	addrUpper    = new(big.Int).Sub(new(big.Int).Lsh(one, 251), big.NewInt(256))
	addrPrefix   = ShortString("STARKNET_CONTRACT_ADDRESS")
	messagePrefx = ShortString("StarkNet Message")
)

// ShortString encodes an ASCII string of at most 31 characters as a felt (first character most significant).
func ShortString(s string) *big.Int { return new(big.Int).SetBytes([]byte(s)) }

// Selector is starknet_keccak: the keccak256 of name truncated to 250 bits.
func Selector(name string) *big.Int {
	x := new(big.Int).SetBytes(onchain.Keccak256([]byte(name)))
	return x.And(x, mask250)
}

// ComputeAddress is the address of a contract deployed with the given class hash, salt and constructor calldata.
func ComputeAddress(classHash, salt, deployer *big.Int, calldata []*big.Int) *big.Int {
	h := HashOnElements(addrPrefix, deployer, salt, classHash, HashOnElements(calldata...))
	return h.Mod(h, addrUpper)
}

// Field is one member of a typed data struct.
type Field struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// TypedData is SNIP-12 revision 0 typed data (domain type "StarkNetDomain", pedersen hashing).
// Supported member types are felt (numbers, 0x hex, decimal strings or short strings) and nested structs.
type TypedData struct {
	Types       map[string][]Field
	PrimaryType string
	Domain      map[string]interface{}
	Message     map[string]interface{}
}

// typeString is the revision 0 encoding of a struct type followed by its sorted dependencies.
func (t *TypedData) typeString(name string) string {
	deps := []string{name}
	for i := 0; i < len(deps); i++ {
		for _, f := range t.Types[deps[i]] {
			if _, ok := t.Types[f.Type]; ok && !contains(deps, f.Type) {
				deps = append(deps, f.Type)
			}
		}
	}
	rest := deps[1:]
	sort.Strings(rest)
	var sb strings.Builder
	for _, d := range deps {
		parts := make([]string, 0, len(t.Types[d]))
		for _, f := range t.Types[d] {
			parts = append(parts, f.Name+":"+f.Type)
		}
		sb.WriteString(d + "(" + strings.Join(parts, ",") + ")")
	}
	return sb.String()
}

func contains(arr []string, s string) bool {
	for _, a := range arr {
		if a == s {
			return true
		}
	}
	return false
}

func parseFelt(v interface{}) (*big.Int, error) {
	switch x := v.(type) {
	case *big.Int:
		return x, nil
	case int:
		return big.NewInt(int64(x)), nil
	case int64:
		return big.NewInt(x), nil
	case uint64:
		return new(big.Int).SetUint64(x), nil
	case string:
		if strings.HasPrefix(x, "0x") {
			if n, ok := new(big.Int).SetString(x[2:], 16); ok {
				return n, nil
			}
			return nil, fmt.Errorf("stark: bad hex felt %q", x)
		}
		if n, ok := new(big.Int).SetString(x, 10); ok && x != "" && x[0] != '-' && x[0] != '+' {
			return n, nil
		}
		if len(x) > 31 {
			return nil, fmt.Errorf("stark: short string longer than 31 characters: %q", x)
		}
		return ShortString(x), nil
	}
	return nil, fmt.Errorf("stark: unsupported felt value %T", v)
}

// StructHash hashes a struct value of the given type.
func (t *TypedData) StructHash(typeName string, data map[string]interface{}) (*big.Int, error) {
	fields, ok := t.Types[typeName]
	if !ok {
		return nil, fmt.Errorf("stark: type %s is not defined", typeName)
	}
	elems := []*big.Int{Selector(t.typeString(typeName))}
	for _, f := range fields {
		val, ok := data[f.Name]
		if !ok {
			return nil, fmt.Errorf("stark: missing member %s.%s", typeName, f.Name)
		}
		var e *big.Int
		var err error
		if _, isStruct := t.Types[f.Type]; isStruct {
			sub, ok := val.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("stark: member %s.%s must be an object", typeName, f.Name)
			}
			e, err = t.StructHash(f.Type, sub)
		} else {
			e, err = parseFelt(val)
		}
		if err != nil {
			return nil, err
		}
		elems = append(elems, e)
	}
	return HashOnElements(elems...), nil
}

// MessageHash is the hash an account signs: h("StarkNet Message", domain hash, account, message hash).
func (t *TypedData) MessageHash(account *big.Int) (*big.Int, error) {
	dom, err := t.StructHash("StarkNetDomain", t.Domain)
	if err != nil {
		return nil, err
	}
	msg, err := t.StructHash(t.PrimaryType, t.Message)
	if err != nil {
		return nil, err
	}
	return HashOnElements(messagePrefx, dom, account, msg), nil
}

// SignTypedData hashes and signs typed data; seed is the optional RFC6979 extra entropy (see Sign).
func SignTypedData(t *TypedData, account, priv, seed *big.Int) (r, s *big.Int, err error) {
	h, err := t.MessageHash(account)
	if err != nil {
		return nil, nil, err
	}
	return Sign(h, priv, seed)
}
