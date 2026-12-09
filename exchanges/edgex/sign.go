package edgex

import (
	"crypto/sha256"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/banbox/banexg/onchain"
	"github.com/shopspring/decimal"
)

// L2 order signature (EIP-712 "LimitOrderParams", domain EdgeX/1/<nativeChainId>/<contractAddress>), see
// https://edgex-1.gitbook.io/edgex-documentation/api-v2/sign and the official SDKs (edgex-golang-sdk,
// edgex-python-sdk), which produce identical bytes.

var (
	typeDomain = []onchain.Field{{Name: "name", Type: "string"}, {Name: "version", Type: "string"},
		{Name: "chainId", Type: "uint256"}, {Name: "verifyingContract", Type: "address"}}
	typeOrderBase = []onchain.Field{{Name: "nonce", Type: "uint256"}, {Name: "signer", Type: "address"},
		{Name: "accountId", Type: "uint64"}, {Name: "expirationTimestamp", Type: "uint256"}}
	typeLimitOrder = []onchain.Field{{Name: "base", Type: "OrderBase"}, {Name: "amountSynthetic", Type: "int256"},
		{Name: "amountCollateral", Type: "int256"}, {Name: "amountFee", Type: "uint256"},
		{Name: "assetIdSynthetic", Type: "uint64"}, {Name: "assetIdCollateral", Type: "uint64"},
		{Name: "isBuyingSynthetic", Type: "bool"}, {Name: "parentOrderHash", Type: "bytes32"},
		{Name: "subOrderIndex", Type: "uint256"}}
)

const zeroHash = "0x0000000000000000000000000000000000000000000000000000000000000000"

// l2Order holds the signed amounts of an order and the request fields derived from them.
type l2Order struct {
	Nonce       int64
	ExpireMs    int64 // expireTime of the request; its seconds are signed
	L2ExpireMs  int64
	L2Value     decimal.Decimal // price * size
	L2LimitFee  decimal.Decimal // max fee, rounded up to a whole quote unit like the SDKs
	AmountSynth *big.Int
	AmountColl  *big.Int
	AmountFee   *big.Int
}

// parseResolution reads a resolution ("0xf4240" hex or decimal); the field name was "starkExResolution".
func parseResolution(res, legacy string) (decimal.Decimal, error) {
	for _, s := range []string{res, legacy} {
		s = strings.TrimSpace(s)
		if s == "" || s == "null" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(s), "0x") {
			n, ok := new(big.Int).SetString(s[2:], 16)
			if !ok {
				return decimal.Zero, fmt.Errorf("invalid resolution %q", s)
			}
			return decimal.NewFromBigInt(n, 0), nil
		}
		return decimal.NewFromString(s)
	}
	return decimal.Zero, fmt.Errorf("resolution is empty")
}

// maxFeeRate is the larger of the default maker and taker fee rates (0.1% when unset).
func maxFeeRate(c *Contract) (decimal.Decimal, error) {
	rate := decimal.RequireFromString("0.001")
	taker := rate
	if s := strings.TrimSpace(c.DefaultTakerFeeRate); s != "" {
		v, err := decimal.NewFromString(s)
		if err != nil {
			return rate, fmt.Errorf("invalid taker fee rate %q", s)
		}
		taker = v
	}
	maker := taker
	if s := strings.TrimSpace(c.DefaultMakerFeeRate); s != "" {
		v, err := decimal.NewFromString(s)
		if err != nil {
			return rate, fmt.Errorf("invalid maker fee rate %q", s)
		}
		maker = v
	}
	return decimal.Max(taker, maker), nil
}

// calcNonce is the first 32 bits of sha256(clientOrderId) as the API documents (the l2 signature page of the
// docs shows a different formula, but the order API and both SDKs use this one).
func calcNonce(clientID string) int64 {
	sum := sha256.Sum256([]byte(clientID))
	return int64(uint32(sum[0])<<24 | uint32(sum[1])<<16 | uint32(sum[2])<<8 | uint32(sum[3]))
}

// calcL2Order derives the signed amounts. l2Price is the limit price, or the worst acceptable price of a market
// order. expireMs is the request expireTime; the l2 expiry is 8 days later.
func calcL2Order(c *Contract, quote *Coin, size, l2Price decimal.Decimal, clientID string, expireMs int64) (*l2Order, error) {
	contractRes, err := parseResolution(c.Resolution, c.StarkExResolution)
	if err != nil {
		return nil, fmt.Errorf("contract %s: %w", c.ContractID, err)
	}
	quoteRes, err := parseResolution(quote.Resolution, quote.StarkExResolution)
	if err != nil {
		return nil, fmt.Errorf("coin %s: %w", quote.CoinID, err)
	}
	rate, err := maxFeeRate(c)
	if err != nil {
		return nil, err
	}
	value := l2Price.Mul(size)
	fee := value.Mul(rate).Ceil()
	return &l2Order{
		Nonce: calcNonce(clientID), ExpireMs: expireMs, L2ExpireMs: expireMs + l1OffsetMs,
		L2Value: value, L2LimitFee: fee,
		AmountSynth: size.Mul(contractRes).BigInt(),
		AmountColl:  value.Mul(quoteRes).BigInt(),
		AmountFee:   fee.Mul(quoteRes).BigInt(),
	}, nil
}

// orderTypedData builds the EIP-712 payload of an order.
func orderTypedData(g *Global, signer, accountID string, c *Contract, quote *Coin, isBuy bool, o *l2Order) (*onchain.TypedData, error) {
	chainID := strings.TrimSpace(g.NativeChainID)
	if chainID == "" {
		chainID = strings.TrimSpace(g.ChainID)
	}
	if chainID == "" || strings.TrimSpace(g.ContractAddress) == "" {
		return nil, fmt.Errorf("metadata.global chainId/contractAddress missing")
	}
	chain, ok := new(big.Int).SetString(chainID, 0)
	if !ok {
		return nil, fmt.Errorf("invalid chain id %q", chainID)
	}
	collID := quote.CoinID
	if collID == "" {
		collID = c.QuoteCoinID
	}
	return &onchain.TypedData{
		Types:       map[string][]onchain.Field{"EIP712Domain": typeDomain, "OrderBase": typeOrderBase, "LimitOrderParams": typeLimitOrder},
		PrimaryType: "LimitOrderParams",
		Domain: map[string]interface{}{"name": "EdgeX", "version": "1", "chainId": chain,
			"verifyingContract": strings.TrimSpace(g.ContractAddress)},
		Message: map[string]interface{}{
			"base": map[string]interface{}{"nonce": strconv.FormatInt(o.Nonce, 10), "signer": signer,
				"accountId": accountID, "expirationTimestamp": strconv.FormatInt(o.ExpireMs/1000, 10)},
			"amountSynthetic": o.AmountSynth, "amountCollateral": o.AmountColl, "amountFee": o.AmountFee,
			"assetIdSynthetic": c.ContractID, "assetIdCollateral": collID,
			"isBuyingSynthetic": isBuy, "parentOrderHash": zeroHash, "subOrderIndex": "0",
		},
	}, nil
}

// signOrder returns the 0x-prefixed r||s||v signature (v = 27/28) of the order.
func signOrder(w *onchain.Wallet, td *onchain.TypedData) (string, error) {
	sig, err := w.SignTypedData(td)
	if err != nil {
		return "", err
	}
	return sig.Hex(), nil
}
