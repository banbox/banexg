package lighter

// Schnorr API keys (ecgfp5 curve) use the elliottech/poseidon_crypto implementation (pure Go).

import (
	curve "github.com/elliottech/poseidon_crypto/curve/ecgfp5"
	g "github.com/elliottech/poseidon_crypto/field/goldilocks"
	gFp5 "github.com/elliottech/poseidon_crypto/field/goldilocks_quintic_extension"
	p2 "github.com/elliottech/poseidon_crypto/hash/poseidon2_goldilocks"
	schnorr "github.com/elliottech/poseidon_crypto/signature/schnorr"
)

func init() {
	newSchnorrSigner = func(priv []byte) (keySigner, error) {
		return schnorrSigner{curve.ScalarElementFromLittleEndianBytes(priv)}, nil
	}
}

type schnorrSigner struct{ key curve.ECgFp5Scalar }

func (s schnorrSigner) SignTx(hash []byte) ([]byte, error) {
	msg, err := gFp5.FromCanonicalLittleEndianBytes(hash)
	if err != nil {
		return nil, err
	}
	return schnorr.SchnorrSignHashedMessage(msg, s.key).ToBytes(), nil
}

// SignAuth hashes the message bytes into the field first (the ECDSA variant signs the raw bytes).
func (s schnorrSigner) SignAuth(msg []byte) ([]byte, error) {
	elems, err := g.ArrayFromCanonicalLittleEndianBytes(msg)
	if err != nil {
		return nil, err
	}
	return s.SignTx(p2.HashToQuinticExtension(elems).ToLittleEndianBytes())
}
