package stark

import "math/big"

var pedersenShift, pedersenP [4]jacPoint

func init() {
	// Constants of the reference implementation (starkware-libs/cairo-lang fast_pedersen_hash.py).
	pedersenShift[0] = affine("2089986280348253421170679821480865132823066470938446095505822317253594081284",
		"1713931329540660377023406109199410414810705867260802078187082345529207694986")
	pedersenP = [4]jacPoint{
		affine("996781205833008774514500082376783249102396023663454813447423147977397232763",
			"1668503676786377725805489344771023921079126552019160156920634619255970485781"),
		affine("2251563274489750535117886426533222435294046428347329203627021249169616184184",
			"1798716007562728905295480679789526322175868328062420237419143593021674992973"),
		affine("2138414695194151160943305727036575959195309218611738193261179310511854807447",
			"113410276730064486255102093846540133784865286929052426931474106396135072156"),
		affine("2379962749567351885752724891227938183011949129833673362440656643086021394946",
			"776496453633298175483985398648758586525933812536653089401905292063708816422"),
	}
}

var low248 = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 248), big.NewInt(1))

// Pedersen is the Starknet pedersen hash of two field elements.
func Pedersen(a, b *big.Int) *big.Int {
	acc := pedersenShift[0]
	var t jacPoint
	for i, v := range []*big.Int{a, b} {
		lo := new(big.Int).And(v, low248)
		hi := new(big.Int).Rsh(v, 248)
		acc.add(&acc, t.mul(&pedersenP[2*i], lo))
		acc.add(&acc, t.mul(&pedersenP[2*i+1], hi))
	}
	x, _, _ := acc.toAffine()
	return x
}

// HashOnElements is the Starknet hash chain h(h(h(0, e0), e1), ..., n).
func HashOnElements(elems ...*big.Int) *big.Int {
	d := new(big.Int)
	for _, e := range elems {
		d = Pedersen(d, e)
	}
	return Pedersen(d, big.NewInt(int64(len(elems))))
}
