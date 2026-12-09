package extended

import (
	"math/big"

	"github.com/banbox/banexg/onchain/stark"
	"github.com/shopspring/decimal"
)

// Orders are signed as SNIP-12 revision 1 typed data (Poseidon hashing) over the StarkEx style "Order" struct, as in
// the official python SDK (x10 signing/order_object_settlement.py, hashed by fast_stark_crypto get_order_msg_hash).
// The signing domain {Perpetuals, v0, SN_MAIN | SN_SEPOLIA, revision 1} is served by GET /info/starknet.

const (
	domainType = `"StarknetDomain"("name":"shortstring","version":"shortstring","chainId":"shortstring","revision":"shortstring")`
	orderType  = `"Order"("position_id":"felt","base_asset_id":"AssetId","base_amount":"i64","quote_asset_id":"AssetId",` +
		`"quote_amount":"i64","fee_asset_id":"AssetId","fee_amount":"u64","expiration":"Timestamp","salt":"felt")` +
		`"PositionId"("value":"u32")"AssetId"("value":"felt")"Timestamp"("seconds":"u64")`
)

var (
	domainTypeHash = stark.Selector(domainType)
	orderTypeHash  = stark.Selector(orderType)
	messagePrefix  = stark.ShortString("StarkNet Message")
)

// Domain is the signing domain of the environment.
type Domain struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	ChainID  string `json:"chainId"`
	Revision int64  `json:"revision"`
}

func (d *Domain) hash() *big.Int {
	return stark.PoseidonMany(domainTypeHash, stark.ShortString(d.Name), stark.ShortString(d.Version),
		stark.ShortString(d.ChainID), big.NewInt(d.Revision))
}

// settlement is the signed content of an order. Amounts are StarkEx integers: positive synthetic amount and
// negative collateral amount for a buy, the reverse for a sell.
type settlement struct {
	PositionID  int64
	BaseAsset   *big.Int
	BaseAmount  *big.Int
	QuoteAsset  *big.Int
	QuoteAmount *big.Int
	FeeAsset    *big.Int
	FeeAmount   *big.Int
	Expiration  int64 // seconds
	Salt        int64
}

// orderHash is the hash an account with the given Stark public key signs.
func orderHash(d *Domain, pub *big.Int, s *settlement) *big.Int {
	order := stark.PoseidonMany(orderTypeHash, big.NewInt(s.PositionID), s.BaseAsset, s.BaseAmount, s.QuoteAsset,
		s.QuoteAmount, s.FeeAsset, s.FeeAmount, big.NewInt(s.Expiration), big.NewInt(s.Salt))
	return stark.PoseidonMany(messagePrefix, d.hash(), pub, order) // negative amounts are reduced mod the field prime
}

// starkAmount converts a human amount to the integer of the asset resolution, rounding up or down.
func starkAmount(v decimal.Decimal, resolution int64, up bool) *big.Int {
	x := v.Mul(decimal.NewFromInt(resolution))
	if up {
		x = x.Ceil()
	} else {
		x = x.Floor()
	}
	return x.BigInt()
}

// settleAmounts derives the signed amounts. A buy rounds both amounts up (the buyer pays at most what is
// signed), a sell rounds down; the fee always rounds up. feeRate is the highest accepted fee rate.
func settleAmounts(isBuy bool, qty, price, feeRate decimal.Decimal, synRes, colRes int64) (base, quote, fee *big.Int) {
	cost := qty.Mul(price)
	base = starkAmount(qty, synRes, isBuy)
	quote = starkAmount(cost, colRes, isBuy)
	fee = starkAmount(cost.Mul(feeRate), colRes, true)
	if isBuy {
		quote.Neg(quote)
	} else {
		base.Neg(base)
	}
	return
}

// signHash signs a message hash with the Stark key. The nonce is the plain RFC6979 one, like fast_stark_crypto.
func signHash(h, priv *big.Int) (r, s *big.Int, err error) {
	return stark.Sign(h, priv, nil)
}
