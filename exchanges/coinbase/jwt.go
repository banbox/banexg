package coinbase

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"strings"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const jwtTTL = 120 // seconds; CDP JWTs expire after two minutes

// parsePrivateKey reads the CDP secret: an EC (P-256) PEM, a PKCS#8 PEM (EC or Ed25519), or a base64
// Ed25519 key (32 byte seed or 64 byte seed+public). Literal "\n" sequences (as copied from the key JSON) are accepted.
func parsePrivateKey(secret string) (crypto.PrivateKey, *errs.Error) {
	secret = strings.ReplaceAll(strings.TrimSpace(secret), `\n`, "\n")
	if block, _ := pem.Decode([]byte(secret)); block != nil {
		if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			return key, nil
		}
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, errs.NewMsg(errs.CodeAccKeyError, "invalid coinbase private key PEM: %v", err)
		}
		return key, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(secret), ""))
	if err != nil || (len(raw) != ed25519.SeedSize && len(raw) != ed25519.PrivateKeySize) {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "coinbase secret must be a PEM private key or a base64 Ed25519 key")
	}
	return ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize]), nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// buildJWT signs a CDP JWT. uri ("GET api.coinbase.com/api/v3/brokerage/accounts") binds it to one REST
// request; websocket messages carry no uri.
func buildJWT(keyName, secret, uri string, now time.Time) (string, *errs.Error) {
	key, err := parsePrivateKey(secret)
	if err != nil {
		return "", err
	}
	header := map[string]string{"typ": "JWT", "kid": keyName, "nonce": utils.RandHex(16)}
	claims := map[string]interface{}{"sub": keyName, "iss": "cdp", "nbf": now.Unix(), "exp": now.Unix() + jwtTTL}
	if uri != "" {
		claims["uri"] = uri
	}
	var sign func(data []byte) ([]byte, error)
	switch k := key.(type) {
	case *ecdsa.PrivateKey:
		if k.Curve != elliptic.P256() {
			return "", errs.NewMsg(errs.CodeAccKeyError, "coinbase ECDSA key must use curve P-256")
		}
		header["alg"] = "ES256"
		sign = func(data []byte) ([]byte, error) {
			h := sha256.Sum256(data)
			r, s, err := ecdsa.Sign(rand.Reader, k, h[:])
			if err != nil {
				return nil, err
			}
			sig := make([]byte, 64) // JWS ES256 is raw r||s, not ASN.1
			r.FillBytes(sig[:32])
			s.FillBytes(sig[32:])
			return sig, nil
		}
	case ed25519.PrivateKey:
		header["alg"] = "EdDSA"
		sign = func(data []byte) ([]byte, error) { return ed25519.Sign(k, data), nil }
	default:
		return "", errs.NewMsg(errs.CodeAccKeyError, "unsupported coinbase private key type %T", key)
	}
	hb, _ := json.Marshal(header)
	cb, _ := json.Marshal(claims)
	input := b64(hb) + "." + b64(cb)
	sig, err_ := sign([]byte(input))
	if err_ != nil {
		return "", errs.New(errs.CodeAccKeyError, err_)
	}
	return input + "." + b64(sig), nil
}
