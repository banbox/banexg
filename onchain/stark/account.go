package stark

import (
	"math/big"
	"strings"

	"github.com/banbox/banexg/errs"
)

// ParseHex parses a 0x hex felt of a venue's credentials or account info; what names the value in the error.
func ParseHex(venue, what, s string) (*big.Int, *errs.Error) {
	v, ok := new(big.Int).SetString(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s), "0x"), "0X"), 16)
	if !ok {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "%s %s must be a hex number", venue, what)
	}
	return v, nil
}

// ParseKey parses the Stark private key given as Secret and derives its public key.
func ParseKey(venue, secret string) (priv, pub *big.Int, err *errs.Error) {
	if secret == "" {
		return nil, nil, errs.NewMsg(errs.CodeCredsRequired, "%s needs the Stark private key as Secret", venue)
	}
	if priv, err = ParseHex(venue, "Secret", secret); err != nil {
		return nil, nil, err
	}
	pub, perr := PublicKey(priv)
	if perr != nil {
		return nil, nil, errs.NewMsg(errs.CodeAccKeyError, "%s Secret: %v", venue, perr)
	}
	return priv, pub, nil
}
