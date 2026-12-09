package pacifica

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"strings"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/onchain"
)

// parseSecret decodes the base58 Solana private key: a 64 byte keypair (seed followed by the public key, the
// format of Phantom exports and solders) or the bare 32 byte seed.
func parseSecret(secret string) (ed25519.PrivateKey, *errs.Error) {
	raw, err := onchain.Base58Decode(strings.TrimSpace(secret))
	if err != nil || len(raw) != ed25519.SeedSize && len(raw) != ed25519.PrivateKeySize {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "pacifica Secret must be a base58 encoded 64 byte keypair or 32 byte seed")
	}
	key := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
	if len(raw) == ed25519.PrivateKeySize && !bytes.Equal(raw[ed25519.SeedSize:], key[ed25519.SeedSize:]) {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "pacifica Secret: the public key half does not match the seed")
	}
	return key, nil
}

func pubAddress(key ed25519.PrivateKey) string {
	return onchain.Base58Encode(key.Public().(ed25519.PublicKey))
}

// canonicalJSON renders v as compact JSON with the keys of every object sorted (encoding/json sorts map keys)
// and without HTML escaping, the form the exchange verifies. Only maps, slices, strings, bools and integers
// may appear in v; non-ASCII text would differ from the Python SDK (which escapes it) but never occurs in the payloads.
func canonicalJSON(v interface{}) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// signedMessage builds the text that is signed: the header fields and the operation payload (under "data").
func signedMessage(opType string, ts, window int64, payload map[string]interface{}) (string, error) {
	return canonicalJSON(map[string]interface{}{
		"type": opType, "timestamp": ts, "expiry_window": window, "data": payload,
	})
}

// signPayload returns the base58 Ed25519 signature of an operation.
func signPayload(key ed25519.PrivateKey, opType string, ts, window int64, payload map[string]interface{}) (string, *errs.Error) {
	msg, err := signedMessage(opType, ts, window, payload)
	if err != nil {
		return "", errs.New(errs.CodeMarshalFail, err)
	}
	return onchain.Base58Encode(ed25519.Sign(key, []byte(msg))), nil
}
