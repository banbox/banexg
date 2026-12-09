// Package stark implements the Starknet primitives shared by Stark based adapters (Paradex, Extended):
// the Stark curve, ECDSA with RFC6979 nonces, the Pedersen hash, SNIP-12 (revision 0) typed data
// hashing and contract address computation. It is pure Go and does not need cgo.
package stark

import (
	"math/big"

	"github.com/consensys/gnark-crypto/ecc/stark-curve/fp"
)

var (
	// Prime is the field prime 2^251 + 17*2^192 + 1.
	Prime, _ = new(big.Int).SetString("800000000000011000000000000000000000000000000000000000000000001", 16)
	// Order is the order of the curve group (EC_ORDER).
	Order, _ = new(big.Int).SetString("800000000000010ffffffffffffffffb781126dcae7b2321e66a241adc64d2f", 16)

	curveBeta fp.Element
	gen       jacPoint
)

// jacPoint is a point in Jacobian coordinates; z == 0 is the point at infinity.
type jacPoint struct{ x, y, z fp.Element }

func init() {
	curveBeta.SetString("0x6f21413efbe40de150e596d72f7a8c5609ad26c15c915c1f4cdfcb99cee9e89")
	gen = affine("0x1ef15c18599971b7beced415a40f0c7deacfd9b0d1819e03d723d8bc943cfca",
		"0x5668060aa49730b7be4801df46ec62de53ecd11abe43a32873000c36e8dc1f")
}

func affine(x, y string) jacPoint {
	var p jacPoint
	p.x.SetString(x)
	p.y.SetString(y)
	p.z.SetOne()
	return p
}

func (p *jacPoint) isInf() bool { return p.z.IsZero() }

// double sets p = 2*q (curve a = 1).
func (p *jacPoint) double(q *jacPoint) *jacPoint {
	if q.isInf() || q.y.IsZero() {
		*p = jacPoint{}
		return p
	}
	var xx, yy, yyyy, zz, s, m, t, nx, ny, nz fp.Element
	xx.Square(&q.x)
	yy.Square(&q.y)
	yyyy.Square(&yy)
	zz.Square(&q.z)
	s.Mul(&q.x, &yy).Double(&s).Double(&s) // 4*x*y^2
	m.Double(&xx).Add(&m, &xx)             // 3*x^2
	t.Square(&zz)
	m.Add(&m, &t) // + a*z^4
	nx.Square(&m)
	t.Double(&s)
	nx.Sub(&nx, &t)
	ny.Sub(&s, &nx)
	ny.Mul(&ny, &m)
	t.Double(&yyyy).Double(&t).Double(&t) // 8*y^4
	ny.Sub(&ny, &t)
	nz.Mul(&q.y, &q.z).Double(&nz)
	p.x, p.y, p.z = nx, ny, nz
	return p
}

// add sets p = a + b.
func (p *jacPoint) add(a, b *jacPoint) *jacPoint {
	if a.isInf() {
		*p = *b
		return p
	}
	if b.isInf() {
		*p = *a
		return p
	}
	var z1z1, z2z2, u1, u2, s1, s2, h, r, t fp.Element
	z1z1.Square(&a.z)
	z2z2.Square(&b.z)
	u1.Mul(&a.x, &z2z2)
	u2.Mul(&b.x, &z1z1)
	s1.Mul(&a.y, &b.z).Mul(&s1, &z2z2)
	s2.Mul(&b.y, &a.z).Mul(&s2, &z1z1)
	h.Sub(&u2, &u1)
	r.Sub(&s2, &s1)
	if h.IsZero() {
		if r.IsZero() {
			return p.double(a)
		}
		*p = jacPoint{}
		return p
	}
	var hh, hhh, v, nx, ny, nz fp.Element
	hh.Square(&h)
	hhh.Mul(&hh, &h)
	v.Mul(&u1, &hh)
	nx.Square(&r)
	nx.Sub(&nx, &hhh)
	t.Double(&v)
	nx.Sub(&nx, &t)
	ny.Sub(&v, &nx)
	ny.Mul(&ny, &r)
	t.Mul(&s1, &hhh)
	ny.Sub(&ny, &t)
	nz.Mul(&a.z, &b.z)
	nz.Mul(&nz, &h)
	p.x, p.y, p.z = nx, ny, nz
	return p
}

// mul sets p = k*q (double and add).
func (p *jacPoint) mul(q *jacPoint, k *big.Int) *jacPoint {
	var acc jacPoint
	base := *q
	for i := k.BitLen() - 1; i >= 0; i-- {
		acc.double(&acc)
		if k.Bit(i) == 1 {
			acc.add(&acc, &base)
		}
	}
	*p = acc
	return p
}

// toAffine returns the affine coordinates (ok is false for the point at infinity).
func (p *jacPoint) toAffine() (x, y *big.Int, ok bool) {
	if p.isInf() {
		return nil, nil, false
	}
	var zi, zi2, zi3, ax, ay fp.Element
	zi.Inverse(&p.z)
	zi2.Square(&zi)
	zi3.Mul(&zi2, &zi)
	ax.Mul(&p.x, &zi2)
	ay.Mul(&p.y, &zi3)
	return ax.BigInt(new(big.Int)), ay.BigInt(new(big.Int)), true
}

func (p *jacPoint) neg() *jacPoint {
	r := *p
	r.y.Neg(&r.y)
	return &r
}

// recoverY returns a y with y^2 = x^3 + x + beta, or false when x is not on the curve.
func recoverY(x *big.Int) (*big.Int, bool) {
	var fx, rhs, y, chk fp.Element
	fx.SetBigInt(x)
	rhs.Square(&fx).Mul(&rhs, &fx).Add(&rhs, &fx).Add(&rhs, &curveBeta)
	if y.Sqrt(&rhs) == nil {
		return nil, false
	}
	chk.Square(&y)
	if !chk.Equal(&rhs) {
		return nil, false
	}
	return y.BigInt(new(big.Int)), true
}
