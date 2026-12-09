package grvt

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/banbox/banexg/onchain"
	"github.com/shopspring/decimal"
)

// The EIP-712 structs below follow grvt-pysdk (grvt_raw_signing.py) and the perpetual-trading skill of grvt-skills.

var domainFields = []onchain.Field{
	{Name: "name", Type: "string"}, {Name: "version", Type: "string"}, {Name: "chainId", Type: "uint256"},
}

var orderLegFields = []onchain.Field{
	{Name: "assetID", Type: "uint256"}, {Name: "contractSize", Type: "uint64"},
	{Name: "limitPrice", Type: "uint64"}, {Name: "isBuyingContract", Type: "bool"},
}

var orderFields = []onchain.Field{
	{Name: "subAccountID", Type: "uint64"}, {Name: "isMarket", Type: "bool"}, {Name: "timeInForce", Type: "uint8"},
	{Name: "postOnly", Type: "bool"}, {Name: "reduceOnly", Type: "bool"}, {Name: "legs", Type: "OrderLeg[]"},
	{Name: "nonce", Type: "uint32"}, {Name: "expiration", Type: "int64"},
}

var orderBuilderFields = []onchain.Field{
	{Name: "subAccountID", Type: "uint64"}, {Name: "isMarket", Type: "bool"}, {Name: "timeInForce", Type: "uint8"},
	{Name: "postOnly", Type: "bool"}, {Name: "reduceOnly", Type: "bool"}, {Name: "legs", Type: "OrderLeg[]"},
	{Name: "builder", Type: "address"}, {Name: "builderFee", Type: "uint32"},
	{Name: "nonce", Type: "uint32"}, {Name: "expiration", Type: "int64"},
}

// signTif maps GRVT time_in_force names to the signed uint8.
var signTif = map[string]int{
	"GOOD_TILL_TIME": 1, "ALL_OR_NONE": 2, "IMMEDIATE_OR_CANCEL": 3, "FILL_OR_KILL": 4,
}

// OrderSignInput is everything the order signature covers.
type OrderSignInput struct {
	SubAccountID string
	IsMarket     bool
	TimeInForce  string // GRVT name, eg GOOD_TILL_TIME
	PostOnly     bool
	ReduceOnly   bool
	Legs         []OrderLeg
	Hashes       map[string]string // instrument -> instrument_hash
	Decimals     map[string]int    // instrument -> base_decimals
	Nonce        uint32
	Expiration   int64 // unix ns
	Builder      string
	BuilderFee   string // percent, eg "0.001"
}

// scaleInt converts a decimal string to an integer by multiplying with mul, truncating the remainder
// (decimal arithmetic: float math would turn 1.013*1e9 into 1012999999).
func scaleInt(text string, mul int64) (*big.Int, error) {
	d, err := decimal.NewFromString(text)
	if err != nil {
		return nil, fmt.Errorf("invalid number %q", text)
	}
	return d.Mul(decimal.NewFromInt(mul)).Truncate(0).BigInt(), nil
}

func (in *OrderSignInput) typedData(chainID int) (*onchain.TypedData, error) {
	tif, ok := signTif[in.TimeInForce]
	if !ok {
		return nil, fmt.Errorf("unsupported time_in_force %q", in.TimeInForce)
	}
	legs := make([]interface{}, 0, len(in.Legs))
	for _, leg := range in.Legs {
		hash, ok := in.Hashes[leg.Instrument]
		if !ok {
			return nil, fmt.Errorf("unknown instrument %q", leg.Instrument)
		}
		size, err := scaleInt(leg.Size, pow10(in.Decimals[leg.Instrument]))
		if err != nil {
			return nil, err
		}
		price, err := scaleInt(leg.LimitPrice, priceMul)
		if err != nil {
			return nil, err
		}
		legs = append(legs, map[string]interface{}{
			"assetID": hash, "contractSize": size, "limitPrice": price, "isBuyingContract": leg.IsBuyingAsset,
		})
	}
	subID, ok := new(big.Int).SetString(in.SubAccountID, 10)
	if !ok {
		return nil, fmt.Errorf("invalid sub account id %q", in.SubAccountID)
	}
	msg := map[string]interface{}{
		"subAccountID": subID, "isMarket": in.IsMarket, "timeInForce": tif, "postOnly": in.PostOnly,
		"reduceOnly": in.ReduceOnly, "legs": legs, "nonce": uint64(in.Nonce), "expiration": in.Expiration,
	}
	primary, fields := "Order", orderFields
	if hasBuilder(in.Builder) {
		fee, err := scaleInt(in.BuilderFee, 10_000)
		if err != nil {
			return nil, err
		}
		msg["builder"], msg["builderFee"] = in.Builder, fee
		primary, fields = "OrderWithBuilderFee", orderBuilderFields
	}
	return &onchain.TypedData{
		Types: map[string][]onchain.Field{
			"EIP712Domain": domainFields, primary: fields, "OrderLeg": orderLegFields,
		},
		PrimaryType: primary,
		Domain:      domainMap(chainID),
		Message:     msg,
	}, nil
}

func hasBuilder(b string) bool {
	b = strings.TrimSpace(b)
	return b != "" && b != "0" && strings.Trim(strings.ToLower(strings.TrimPrefix(b, "0x")), "0") != ""
}

func domainMap(chainID int) map[string]interface{} {
	return map[string]interface{}{"name": "GRVT Exchange", "version": "0", "chainId": chainID}
}

func pow10(n int) int64 {
	v := int64(1)
	for i := 0; i < n; i++ {
		v *= 10
	}
	return v
}

// SignOrder signs the order and returns the signature.
func SignOrder(w *onchain.Wallet, in *OrderSignInput, chainID int) (onchain.Signature, error) {
	td, err := in.typedData(chainID)
	if err != nil {
		return onchain.Signature{}, err
	}
	return w.SignTypedData(td)
}
