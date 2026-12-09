package dydx

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// Hand written protobuf encoding of the few Cosmos / dYdX messages a trade needs (no cosmos-sdk dependency).
// Field numbers follow dydxprotocol/v4-chain proto/dydxprotocol/{clob,subaccounts} and cosmos-sdk proto/cosmos/tx/v1beta1;
// proto3 omits zero values, and the bytes are checked against the official client in txenc_test.go.

const (
	typeMsgPlaceOrder  = "/dydxprotocol.clob.MsgPlaceOrder"
	typeMsgCancelOrder = "/dydxprotocol.clob.MsgCancelOrder"
	typePubKey         = "/cosmos.crypto.secp256k1.PubKey"
	signModeDirect     = 1
	gasLimit           = 1000000 // clob messages are free of fees, the official clients use this fixed gas limit
)

// Order flags in OrderId.order_flags.
const (
	flagShortTerm = 0
	flagLongTerm  = 64
)

// Order.Side, Order.TimeInForce enums.
const (
	sideBuy  = 1
	sideSell = 2

	tifUnspecified = 0 // GTC for short-term, GTT for long-term
	tifIOC         = 1
	tifPostOnly    = 2
	tifFOK         = 3
)

type enc []byte

func (b enc) varint(num protowire.Number, v uint64) enc {
	if v == 0 {
		return b
	}
	b = protowire.AppendTag(b, num, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func (b enc) fixed32(num protowire.Number, v uint32) enc {
	b = protowire.AppendTag(b, num, protowire.Fixed32Type)
	return protowire.AppendFixed32(b, v)
}

func (b enc) bytes(num protowire.Number, v []byte) enc {
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendBytes(b, v)
}

func (b enc) str(num protowire.Number, v string) enc {
	if v == "" {
		return b
	}
	return b.bytes(num, []byte(v))
}

// orderID is OrderId{subaccount_id=1, client_id=2 (fixed32), order_flags=3, clob_pair_id=4}.
type orderID struct {
	Owner      string
	Subaccount uint32
	ClientID   uint32
	Flags      uint32
	ClobPairID uint32
}

func (o *orderID) encode() []byte {
	sub := enc(nil).str(1, o.Owner).varint(2, uint64(o.Subaccount)) // SubaccountId{owner=1, number=2}
	b := enc(nil).bytes(1, sub)
	if o.ClientID != 0 {
		b = b.fixed32(2, o.ClientID)
	}
	return b.varint(3, uint64(o.Flags)).varint(4, uint64(o.ClobPairID))
}

// placeOrder is Order{order_id=1, side=2, quantums=3, subticks=4, good_til_block=5 | good_til_block_time=6 (fixed32),
// time_in_force=7, reduce_only=8, client_metadata=9, condition_type=10, conditional_order_trigger_subticks=11}.
type placeOrder struct {
	ID             orderID
	Side           uint32
	Quantums       uint64
	Subticks       uint64
	GoodTilBlock   uint32 // short-term orders
	GoodTilTime    uint32 // long-term orders, unix seconds
	TimeInForce    uint32
	ReduceOnly     bool
	ClientMetadata uint32
}

func (o *placeOrder) encode() []byte {
	b := enc(nil).bytes(1, o.ID.encode()).varint(2, uint64(o.Side)).varint(3, o.Quantums).varint(4, o.Subticks)
	if o.ID.Flags == flagShortTerm {
		b = b.varint(5, uint64(o.GoodTilBlock))
	} else {
		b = b.fixed32(6, o.GoodTilTime)
	}
	b = b.varint(7, uint64(o.TimeInForce))
	if o.ReduceOnly {
		b = b.varint(8, 1)
	}
	return b.varint(9, uint64(o.ClientMetadata))
}

// msgPlaceOrder wraps the order into the Any of MsgPlaceOrder{order=1}.
func (o *placeOrder) msg() []byte {
	return anyOf(typeMsgPlaceOrder, enc(nil).bytes(1, o.encode()))
}

// cancelOrder is MsgCancelOrder{order_id=1, good_til_block=2 | good_til_block_time=3 (fixed32)}.
type cancelOrder struct {
	ID           orderID
	GoodTilBlock uint32
	GoodTilTime  uint32
}

func (c *cancelOrder) msg() []byte {
	b := enc(nil).bytes(1, c.ID.encode())
	if c.ID.Flags == flagShortTerm {
		b = b.varint(2, uint64(c.GoodTilBlock))
	} else {
		b = b.fixed32(3, c.GoodTilTime)
	}
	return anyOf(typeMsgCancelOrder, b)
}

// anyOf is google.protobuf.Any{type_url=1, value=2}.
func anyOf(typeURL string, value []byte) []byte {
	return enc(nil).str(1, typeURL).bytes(2, value)
}

// txParams are the chain values a transaction is signed against.
type txParams struct {
	ChainID       string
	AccountNumber uint64
	Sequence      uint64
	Memo          string
}

// buildTx signs one message with SIGN_MODE_DIRECT and returns the encoded TxRaw ready for broadcast.
func buildTx(k *key, p *txParams, msg []byte) []byte {
	body := enc(nil).bytes(1, msg).str(2, p.Memo)
	pubKey := anyOf(typePubKey, enc(nil).bytes(1, k.pub))
	modeInfo := enc(nil).bytes(1, enc(nil).varint(1, signModeDirect)) // ModeInfo{single=1{mode=1}}
	signer := enc(nil).bytes(1, pubKey).bytes(2, modeInfo).varint(3, p.Sequence)
	fee := enc(nil).varint(2, gasLimit) // Fee{amount=1, gas_limit=2}: no amount
	authInfo := enc(nil).bytes(1, signer).bytes(2, fee)
	signDoc := enc(nil).bytes(1, body).bytes(2, authInfo).str(3, p.ChainID).varint(4, p.AccountNumber)
	sig := k.sign(signDoc)
	return enc(nil).bytes(1, body).bytes(2, authInfo).bytes(3, sig)
}
