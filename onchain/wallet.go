// Package onchain holds the signing primitives shared by on-chain (wallet-signed)
// exchange adapters: secp256k1 wallets, keccak256 and EIP-712 typed data hashing.
package onchain

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"golang.org/x/crypto/sha3"
)

// Keccak256 hashes the concatenation of all parts.
func Keccak256(parts ...[]byte) []byte {
	h := sha3.NewLegacyKeccak256()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// Signature is an Ethereum style recoverable signature; V is 27 or 28.
type Signature struct {
	R, S string // 0x-prefixed 32 byte hex
	V    int
}

// Hex returns r||s||v as one 0x-prefixed hex string.
func (s Signature) Hex() string {
	return fmt.Sprintf("0x%s%s%02x", s.R[2:], s.S[2:], s.V)
}

// Wallet is an EVM account backed by a secp256k1 private key.
type Wallet struct {
	key     *secp256k1.PrivateKey
	address string
}

// NewWallet parses a hex private key (with or without 0x prefix).
func NewWallet(privHex string) (*Wallet, error) {
	raw, err := hex.DecodeString(strings.TrimPrefix(strings.TrimSpace(privHex), "0x"))
	if err != nil || len(raw) != 32 {
		return nil, fmt.Errorf("invalid private key: need 32 bytes hex")
	}
	key := secp256k1.PrivKeyFromBytes(raw)
	pub := key.PubKey().SerializeUncompressed()[1:]
	addr := "0x" + hex.EncodeToString(Keccak256(pub)[12:])
	return &Wallet{key: key, address: addr}, nil
}

// Address is the lowercase 0x address of the wallet.
func (w *Wallet) Address() string { return w.address }

// SignHash signs a 32 byte digest and returns an Ethereum style signature.
func (w *Wallet) SignHash(digest []byte) Signature {
	// SignCompact returns [v(27+recid), r, s]
	c := ecdsa.SignCompact(w.key, digest, false)
	return Signature{R: "0x" + hex.EncodeToString(c[1:33]), S: "0x" + hex.EncodeToString(c[33:65]), V: int(c[0])}
}

// SignTypedData signs the EIP-712 digest of td.
func (w *Wallet) SignTypedData(td *TypedData) (Signature, error) {
	digest, err := td.Hash()
	if err != nil {
		return Signature{}, err
	}
	return w.SignHash(digest), nil
}

// ChecksumAddress renders a 0x address in EIP-55 mixed-case checksum form.
func ChecksumAddress(addr string) string {
	lower := strings.TrimPrefix(strings.ToLower(addr), "0x")
	hash := hex.EncodeToString(Keccak256([]byte(lower)))
	out := []byte(lower)
	for i, c := range out {
		if c >= 'a' && c <= 'f' && hash[i] >= '8' {
			out[i] = c - 32
		}
	}
	return "0x" + string(out)
}
