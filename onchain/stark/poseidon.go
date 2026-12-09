package stark

import (
	"crypto/sha256"
	"math/big"
	"strconv"
	"sync"
)

// Starknet Poseidon (Hades permutation, state width 3, rate 2, x^3 s-box, 8 full and 83 partial rounds),
// used by SNIP-12 revision 1 typed data. The round constants are sha256("Hades" + index) mod Prime, as in
// starknet-crypto and the scure-starknet reference.
const (
	poseidonWidth   = 3
	poseidonRate    = 2
	poseidonFull    = 8
	poseidonPartial = 83
)

var (
	poseidonOnce  sync.Once
	poseidonConst [poseidonFull + poseidonPartial][poseidonWidth]*big.Int
	poseidonMds   = [poseidonWidth][poseidonWidth]int64{{3, 1, 1}, {1, -1, 1}, {1, 1, -2}}
)

func initPoseidon() {
	for i := range poseidonConst {
		for j := range poseidonConst[i] {
			d := sha256.Sum256([]byte("Hades" + strconv.Itoa(poseidonWidth*i+j)))
			poseidonConst[i][j] = new(big.Int).Mod(new(big.Int).SetBytes(d[:]), Prime)
		}
	}
}

func poseidonPermute(s *[poseidonWidth]*big.Int) {
	poseidonOnce.Do(initPoseidon)
	cube := func(v *big.Int) *big.Int {
		sq := new(big.Int).Mul(v, v)
		return sq.Mul(sq, v).Mod(sq, Prime)
	}
	for r := 0; r < poseidonFull+poseidonPartial; r++ {
		full := r < poseidonFull/2 || r >= poseidonFull/2+poseidonPartial
		for i := range s {
			s[i] = new(big.Int).Add(s[i], poseidonConst[r][i])
			s[i].Mod(s[i], Prime)
		}
		if full {
			for i := range s {
				s[i] = cube(s[i])
			}
		} else {
			s[poseidonWidth-1] = cube(s[poseidonWidth-1])
		}
		var next [poseidonWidth]*big.Int
		for i := range next {
			acc := new(big.Int)
			for j := range s {
				acc.Add(acc, new(big.Int).Mul(big.NewInt(poseidonMds[i][j]), s[j]))
			}
			next[i] = acc.Mod(acc, Prime) // Mod of a negative number is non-negative for big.Int
		}
		*s = next
	}
}

// PoseidonMany is the Starknet poseidon_hash_many sponge: the inputs are padded with 1 and then zeros to a
// multiple of the rate.
func PoseidonMany(elems ...*big.Int) *big.Int {
	padded := make([]*big.Int, 0, len(elems)+2)
	for _, e := range elems {
		padded = append(padded, new(big.Int).Mod(e, Prime))
	}
	padded = append(padded, big.NewInt(1))
	for len(padded)%poseidonRate != 0 {
		padded = append(padded, new(big.Int))
	}
	state := [poseidonWidth]*big.Int{new(big.Int), new(big.Int), new(big.Int)}
	for i := 0; i < len(padded); i += poseidonRate {
		for j := 0; j < poseidonRate; j++ {
			state[j] = new(big.Int).Add(state[j], padded[i+j])
			state[j].Mod(state[j], Prime)
		}
		poseidonPermute(&state)
	}
	return state[0]
}
