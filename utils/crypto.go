package utils

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"hash"
	"io"
	"strings"

	"github.com/banbox/banexg/errs"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

/*
Signature
method: rsa, eddsa, hmac

	hashName:
		rsa: sha256/sha384/sha512
		eddsa: 不需要
		hmac:sha256/sha384/sha512
	digest: hmac: base64/hex
*/
func Signature(data string, secret string, method string, hashName string, digest string) (string, *errs.Error) {
	secretBytes, err := EncodeToLatin1(secret)
	if err != nil {
		return "", errs.New(errs.CodeSignFail, err)
	}
	dataBytes, err := EncodeToLatin1(data)
	if err != nil {
		return "", errs.New(errs.CodeSignFail, err)
	}
	algoMap := map[string]crypto.Hash{
		"sha256": crypto.SHA256,
		"sha384": crypto.SHA384,
		"sha512": crypto.SHA512,
	}
	hashType, ok := algoMap[hashName]
	var sign string
	if method == "rsa" {
		if !ok {
			return "", errs.NewMsg(errs.CodeSignFail, "unsupport hash type:"+hashName)
		}
		secretKey, err := loadPrivateKey(secretBytes)
		if err != nil {
			return "", errs.New(errs.CodeSignFail, err)
		}
		sign, err = rsaSign(dataBytes, secretKey, hashType)
	} else if method == "eddsa" {
		sign, err = Eddsa(dataBytes, secretBytes)
	} else if method == "hmac" {
		if !ok {
			return "", errs.NewMsg(errs.CodeSignFail, "unsupport hash type:"+hashName)
		}
		sign = HMAC(dataBytes, secretBytes, hashType.New, digest)
		return sign, nil
	} else {
		msgText := "unsupport sign method: " + method
		return "", errs.NewMsg(errs.CodeSignFail, msgText)
	}
	if err != nil {
		return "", errs.New(errs.CodeSignFail, err)
	}
	sign = EncodeURIComponent(sign, UriEncodeSafe)
	return sign, nil
}

// RSA签名
func rsaSign(data []byte, privateKey *rsa.PrivateKey, hashType crypto.Hash) (string, error) {
	var hashed []byte
	var h hash.Hash

	switch hashType {
	case crypto.SHA256:
		h = sha256.New()
	case crypto.SHA384:
		h = sha512.New384()
	case crypto.SHA512:
		h = sha512.New()
	default:
		return "", errors.New("unsupported hash type")
	}

	h.Write(data)
	hashed = h.Sum(nil)

	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, hashType, hashed)
	if err != nil {
		return "", err
	}

	return base64.StdEncoding.EncodeToString(signature), nil
}

// decodePem decodes the first PEM block, tolerating CRLF, surrounding whitespace and literal "\\n" escapes.
func decodePem(data []byte) (*pem.Block, error) {
	text := strings.TrimSpace(strings.ReplaceAll(string(data), `\n`, "\n"))
	block, _ := pem.Decode([]byte(strings.ReplaceAll(text, "\r\n", "\n")))
	if block == nil {
		return nil, errors.New("failed to parse PEM block containing the key")
	}
	return block, nil
}

// parsePrivateKey returns *rsa.PrivateKey or ed25519.PrivateKey from PKCS#8, PKCS#1 or a raw 32-byte ed25519 seed PEM.
func parsePrivateKey(pemEncoded []byte) (interface{}, error) {
	block, err := decodePem(pemEncoded)
	if err != nil {
		return nil, err
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if len(block.Bytes) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(block.Bytes), nil
	}
	return nil, errors.New("unsupported private key format")
}

// DetectPemKeyType returns "rsa" or "ed25519" if secret is a parsable PEM private key, otherwise "hmac".
func DetectPemKeyType(secret string) string {
	key, err := parsePrivateKey([]byte(secret))
	if err != nil {
		return "hmac"
	}
	switch key.(type) {
	case *rsa.PrivateKey:
		return "rsa"
	case ed25519.PrivateKey:
		return "ed25519"
	}
	return "hmac"
}

// 加载PEM格式的私钥
func loadPrivateKey(pemEncoded []byte) (*rsa.PrivateKey, error) {
	key, err := parsePrivateKey(pemEncoded)
	if err != nil {
		return nil, err
	}
	privKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an RSA private key")
	}
	return privKey, nil
}

func Eddsa(request []byte, secret []byte) (string, error) {
	key, err := parsePrivateKey(secret)
	if err != nil {
		return "", err
	}
	privateKey, ok := key.(ed25519.PrivateKey)
	if !ok {
		return "", errors.New("not an Ed25519 private key")
	}
	sig := ed25519.Sign(privateKey, request)
	return base64.StdEncoding.EncodeToString(sig), nil
}

func HMAC(request []byte, secret []byte, algorithm func() hash.Hash, digest string) string {
	h := hmac.New(algorithm, secret)
	h.Write(request)
	binary := h.Sum(nil)

	switch digest {
	case "hex":
		return hex.EncodeToString(binary)
	case "base64":
		return base64.StdEncoding.EncodeToString(binary)
	default:
		return string(binary)
	}
}

func EncodeToLatin1(input string) ([]byte, error) {
	encoder := charmap.ISO8859_1.NewEncoder()
	reader := transform.NewReader(bytes.NewReader([]byte(input)), encoder)
	return io.ReadAll(reader)
}

// JWTExpiry reads the exp claim of a JWT-shaped token as unix milliseconds; 0 when there is none. The signature
// is not verified.
func JWTExpiry(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return 0
	}
	var claims struct {
		Exp Num `json:"exp"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return 0
	}
	return int64(claims.Exp) * 1000
}
