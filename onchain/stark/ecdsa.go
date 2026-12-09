package stark

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"math/big"
)

const orderBits = 252

var (
	one       = big.NewInt(1)
	twoPow251 = new(big.Int).Lsh(one, 251)
)

// PublicKey returns the Stark public key (the x coordinate of priv*G) of a private key.
func PublicKey(priv *big.Int) (*big.Int, error) {
	if priv.Sign() <= 0 || priv.Cmp(Order) >= 0 {
		return nil, errors.New("stark: private key out of range")
	}
	var q jacPoint
	q.mul(&gen, priv)
	x, _, _ := q.toAffine()
	return x, nil
}

func bits2int(b []byte) *big.Int {
	x := new(big.Int).SetBytes(b)
	if blen := len(b) * 8; blen > orderBits {
		x.Rsh(x, uint(blen-orderBits))
	}
	return x
}

func int2octets(x *big.Int) []byte { return x.FillBytes(make([]byte, 32)) }

func hmacSum(key []byte, parts ...[]byte) []byte {
	h := hmac.New(sha256.New, key)
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

// generateK is the RFC6979 nonce of the StarkWare reference implementation (sha256 HMAC-DRBG),
// with the optional extra entropy "seed" (nil for none).
func generateK(msgHash, priv, seed *big.Int) *big.Int {
	h := new(big.Int).Set(msgHash)
	// pad the message hash like the elliptic.js library when it is one nibble short
	if bl := h.BitLen(); bl >= 248 && bl%8 >= 1 && bl%8 <= 4 {
		h.Lsh(h, 4)
	}
	var data []byte
	if h.Sign() > 0 {
		data = h.Bytes()
	}
	var extra []byte
	if seed != nil && seed.Sign() > 0 {
		extra = seed.Bytes()
	}
	z := bits2int(data)
	if z.Cmp(Order) >= 0 {
		z.Sub(z, Order)
	}
	bx := append(append(int2octets(priv), int2octets(z)...), extra...)
	v := make([]byte, 32)
	k := make([]byte, 32)
	for i := range v {
		v[i] = 1
	}
	k = hmacSum(k, v, []byte{0}, bx)
	v = hmacSum(k, v)
	k = hmacSum(k, v, []byte{1}, bx)
	v = hmacSum(k, v)
	for {
		var t []byte
		for len(t)*8 < orderBits {
			v = hmacSum(k, v)
			t = append(t, v...)
		}
		if s := bits2int(t); s.Sign() > 0 && s.Cmp(Order) < 0 {
			return s
		}
		k = hmacSum(k, v, []byte{0})
		v = hmacSum(k, v)
	}
}

// Sign signs msgHash (a field element below 2^251) with the Stark ECDSA. The nonce is deterministic
// (RFC6979); seed is optional extra entropy mixed into it (paradex-py uses 32), nil for none.
func Sign(msgHash, priv, seed *big.Int) (r, s *big.Int, err error) {
	if priv.Sign() <= 0 || priv.Cmp(Order) >= 0 {
		return nil, nil, errors.New("stark: private key out of range")
	}
	if msgHash.Sign() < 0 || msgHash.Cmp(twoPow251) >= 0 {
		return nil, nil, errors.New("stark: message hash out of range")
	}
	k := generateK(msgHash, priv, seed)
	var kg jacPoint
	kg.mul(&gen, k)
	r, _, _ = kg.toAffine()
	if r.Sign() == 0 || r.Cmp(twoPow251) >= 0 {
		return nil, nil, errors.New("stark: invalid r")
	}
	den := new(big.Int).Mul(r, priv)
	den.Add(den, msgHash).Mod(den, Order)
	if den.Sign() == 0 {
		return nil, nil, errors.New("stark: invalid message hash")
	}
	w := new(big.Int).ModInverse(den, Order)
	w.Mul(w, k).Mod(w, Order) // w = k / (h + r*priv)
	if w.Sign() == 0 || w.Cmp(twoPow251) >= 0 {
		return nil, nil, errors.New("stark: invalid w")
	}
	s = new(big.Int).ModInverse(w, Order)
	return r, s, nil
}

// Verify checks a signature against a Stark public key (x coordinate).
func Verify(msgHash, r, s, pubX *big.Int) bool {
	if r.Sign() <= 0 || r.Cmp(twoPow251) >= 0 || s.Sign() <= 0 || s.Cmp(Order) >= 0 ||
		msgHash.Sign() < 0 || msgHash.Cmp(twoPow251) >= 0 {
		return false
	}
	y, ok := recoverY(pubX)
	if !ok {
		return false
	}
	var q jacPoint
	q.x.SetBigInt(pubX)
	q.y.SetBigInt(y)
	q.z.SetOne()
	w := new(big.Int).ModInverse(s, Order)
	if w.Sign() == 0 || w.Cmp(twoPow251) >= 0 {
		return false
	}
	u1 := new(big.Int).Mul(msgHash, w)
	u1.Mod(u1, Order)
	u2 := new(big.Int).Mul(r, w)
	u2.Mod(u2, Order)
	var a, b, sum jacPoint
	a.mul(&gen, u1)
	b.mul(&q, u2)
	for _, qq := range []*jacPoint{&b, b.neg()} {
		sum.add(&a, qq)
		if x, _, ok := sum.toAffine(); ok && x.Cmp(r) == 0 {
			return true
		}
	}
	return false
}
