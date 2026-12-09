package dydx

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"golang.org/x/crypto/pbkdf2"
	"golang.org/x/crypto/ripemd160"
	"golang.org/x/text/unicode/norm"
)

const (
	addrPrefix     = "dydx"
	hardened       = uint32(1 << 31)
	bech32Charset  = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
	bech32Checksum = 1
)

// dydx wallets are Cosmos accounts: BIP44 coin type 118, path m/44'/118'/0'/0/0 (the default path of the
// official clients).
var cosmosPath = []uint32{44 | hardened, 118 | hardened, 0 | hardened, 0, 0}

// key is a secp256k1 signing key with its dydx address.
type key struct {
	priv    *secp256k1.PrivateKey
	pub     []byte // 33 bytes compressed
	address string
}

// parseKey accepts a 32 byte hex private key (optional 0x prefix) or a BIP39 mnemonic (12-24 words; the checksum
// and the wordlist are not validated).
func parseKey(secret string) (*key, error) {
	secret = strings.TrimSpace(secret)
	var raw []byte
	if strings.ContainsAny(secret, " \t\n") {
		var err error
		if raw, err = mnemonicToKey(secret, ""); err != nil {
			return nil, err
		}
	} else {
		var err error
		if raw, err = hex.DecodeString(strings.TrimPrefix(secret, "0x")); err != nil || len(raw) != 32 {
			return nil, fmt.Errorf("secret must be a 32 byte hex private key or a mnemonic")
		}
	}
	var s secp256k1.ModNScalar
	if overflow := s.SetByteSlice(raw); overflow || s.IsZero() {
		return nil, fmt.Errorf("invalid private key")
	}
	priv := secp256k1.PrivKeyFromBytes(raw)
	pub := priv.PubKey().SerializeCompressed()
	return &key{priv: priv, pub: pub, address: addressOf(pub)}, nil
}

// addressOf is bech32("dydx", ripemd160(sha256(pubkey))).
func addressOf(pub []byte) string {
	sum := sha256.Sum256(pub)
	h := ripemd160.New()
	h.Write(sum[:])
	addr, _ := bech32Encode(addrPrefix, h.Sum(nil))
	return addr
}

// sign signs sha256(msg) with a deterministic (RFC6979) low-S signature, serialized as 64 bytes R||S.
func (k *key) sign(msg []byte) []byte {
	hash := sha256.Sum256(msg)
	sig := ecdsa.Sign(k.priv, hash[:])
	r, s := sig.R(), sig.S()
	rb, sb := r.Bytes(), s.Bytes()
	return append(rb[:], sb[:]...)
}

// mnemonicToKey derives the private key at m/44'/118'/0'/0/0 from the BIP39 seed.
func mnemonicToKey(mnemonic, passphrase string) ([]byte, error) {
	words := strings.Fields(mnemonic)
	if n := len(words); n < 12 || n > 24 || n%3 != 0 {
		return nil, fmt.Errorf("mnemonic must have 12, 15, 18, 21 or 24 words")
	}
	phrase := norm.NFKD.String(strings.Join(words, " "))
	seed := pbkdf2.Key([]byte(phrase), []byte(norm.NFKD.String("mnemonic"+passphrase)), 2048, 64, sha512.New)
	return deriveBIP32(seed, cosmosPath)
}

// deriveBIP32 implements BIP32 private key derivation for secp256k1.
func deriveBIP32(seed []byte, path []uint32) ([]byte, error) {
	mac := hmac.New(sha512.New, []byte("Bitcoin seed"))
	mac.Write(seed)
	sum := mac.Sum(nil)
	priv, chain := sum[:32], sum[32:]
	order := secp256k1.S256().N
	for _, idx := range path {
		data := make([]byte, 0, 37)
		if idx >= hardened {
			data = append(append(data, 0), priv...)
		} else {
			data = append(data, secp256k1.PrivKeyFromBytes(priv).PubKey().SerializeCompressed()...)
		}
		data = append(data, byte(idx>>24), byte(idx>>16), byte(idx>>8), byte(idx))
		mac = hmac.New(sha512.New, chain)
		mac.Write(data)
		sum = mac.Sum(nil)
		il := new(big.Int).SetBytes(sum[:32])
		if il.Cmp(order) >= 0 {
			return nil, fmt.Errorf("invalid bip32 child key")
		}
		child := il.Add(il, new(big.Int).SetBytes(priv))
		child.Mod(child, order)
		if child.Sign() == 0 {
			return nil, fmt.Errorf("invalid bip32 child key")
		}
		priv = child.FillBytes(make([]byte, 32))
		chain = sum[32:]
	}
	return priv, nil
}

func bech32Polymod(values []byte) uint32 {
	gen := [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	chk := uint32(1)
	for _, v := range values {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i := 0; i < 5; i++ {
			if top>>uint(i)&1 == 1 {
				chk ^= gen[i]
			}
		}
	}
	return chk
}

func bech32HrpExpand(hrp string) []byte {
	res := make([]byte, 0, len(hrp)*2+1)
	for i := 0; i < len(hrp); i++ {
		res = append(res, hrp[i]>>5)
	}
	res = append(res, 0)
	for i := 0; i < len(hrp); i++ {
		res = append(res, hrp[i]&31)
	}
	return res
}

// convertBits regroups bits (8 <-> 5); pad adds the trailing partial group.
func convertBits(data []byte, from, to uint, pad bool) ([]byte, bool) {
	var acc, bits uint
	maxv := uint(1)<<to - 1
	var out []byte
	for _, v := range data {
		if uint(v)>>from != 0 {
			return nil, false
		}
		acc = acc<<from | uint(v)
		bits += from
		for bits >= to {
			bits -= to
			out = append(out, byte(acc>>bits&maxv))
		}
	}
	if pad {
		if bits > 0 {
			out = append(out, byte(acc<<(to-bits)&maxv))
		}
	} else if bits >= from || acc<<(to-bits)&maxv != 0 {
		return nil, false
	}
	return out, true
}

func bech32Encode(hrp string, data []byte) (string, error) {
	vals, ok := convertBits(data, 8, 5, true)
	if !ok {
		return "", fmt.Errorf("bech32 convert fail")
	}
	chk := bech32Polymod(append(append(bech32HrpExpand(hrp), vals...), 0, 0, 0, 0, 0, 0)) ^ bech32Checksum
	var sb strings.Builder
	sb.WriteString(hrp + "1")
	for _, v := range vals {
		sb.WriteByte(bech32Charset[v])
	}
	for i := 0; i < 6; i++ {
		sb.WriteByte(bech32Charset[chk>>uint(5*(5-i))&31])
	}
	return sb.String(), nil
}

// bech32Decode returns the human readable part and the payload bytes, verifying the checksum.
func bech32Decode(s string) (string, []byte, error) {
	s = strings.ToLower(s)
	pos := strings.LastIndexByte(s, '1')
	if pos < 1 || pos+7 > len(s) {
		return "", nil, fmt.Errorf("invalid bech32 address")
	}
	hrp := s[:pos]
	vals := make([]byte, 0, len(s)-pos-1)
	for _, c := range s[pos+1:] {
		i := strings.IndexRune(bech32Charset, c)
		if i < 0 {
			return "", nil, fmt.Errorf("invalid bech32 character %q", c)
		}
		vals = append(vals, byte(i))
	}
	if bech32Polymod(append(bech32HrpExpand(hrp), vals...)) != bech32Checksum {
		return "", nil, fmt.Errorf("bech32 checksum mismatch")
	}
	data, ok := convertBits(vals[:len(vals)-6], 5, 8, false)
	if !ok {
		return "", nil, fmt.Errorf("invalid bech32 padding")
	}
	return hrp, data, nil
}

// validAddress reports whether s is a dydx bech32 address.
func validAddress(s string) bool {
	hrp, data, err := bech32Decode(s)
	return err == nil && hrp == addrPrefix && len(data) == 20
}
