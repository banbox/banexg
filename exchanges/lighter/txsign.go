package lighter

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/banbox/banexg/onchain"
)

// Transaction signing. A Lighter transaction is a JSON object (tx_info) holding the order fields, the nonce
// and a signature over the transaction hash: Poseidon2 (Goldilocks) over the field list of the transaction,
// 40 bytes. The hash is then signed by the API key:
//   - ECDSA keys (32 byte secp256k1 private key, the default for new keys): personal_sign over the 40 hash bytes
//     (keccak256("\x19Ethereum Signed Message:\n40" || hash)), 64 byte r||s signature. Implemented here.
//   - Schnorr keys (40 byte private key on the ecgfp5 curve, deprecated but still the only type accepted on
//     mainnet at the time of writing): see schnorr_ext.go, which needs github.com/elliottech/poseidon_crypto.
//
// Layout follows github.com/elliottech/lighter-go (Apache-2.0) types/txtypes; tx attributes (integrator fees,
// skip nonce, self-trade modes) are not supported, so the attribute list is always empty.

// Transaction types.
const (
	txTypeCreateOrder    = 14
	txTypeCancelOrder    = 15
	txTypeCancelAll      = 16
	txTypeModifyOrder    = 17
	txTypeUpdateLeverage = 20
)

// Order types and time in force of CreateOrder.
const (
	orderTypeLimit     = 0
	orderTypeMarket    = 1
	orderTypeStopLoss  = 2
	orderTypeStopLossL = 3
	orderTypeTakeProf  = 4
	orderTypeTakeProfL = 5

	tifIOC      = 0
	tifGTT      = 1
	tifPostOnly = 2
)

// keySigner signs with an API key.
type keySigner interface {
	// SignTx signs the 40 byte transaction hash.
	SignTx(hash []byte) ([]byte, error)
	// SignAuth signs the auth token message "{deadline}:{account}:{apiKeyIndex}".
	SignAuth(msg []byte) ([]byte, error)
}

// newSchnorrSigner builds a signer for a 40 byte Schnorr private key; set by schnorr_ext.go when compiled in.
var newSchnorrSigner func(priv []byte) (keySigner, error)

// newKeySigner picks the key type by the private key length (32: ECDSA, 40: Schnorr).
func newKeySigner(secret string) (keySigner, error) {
	raw, err := hex.DecodeString(strings.TrimPrefix(strings.TrimSpace(secret), "0x"))
	if err != nil {
		return nil, fmt.Errorf("api private key is not hex: %w", err)
	}
	switch len(raw) {
	case 32:
		w, err := onchain.NewWallet(hex.EncodeToString(raw))
		if err != nil {
			return nil, err
		}
		return ecdsaSigner{w}, nil
	case 40:
		if newSchnorrSigner == nil {
			return nil, fmt.Errorf("schnorr signer is not available")
		}
		return newSchnorrSigner(raw)
	}
	return nil, fmt.Errorf("api private key must be 32 (ECDSA) or 40 (Schnorr) bytes, got %d", len(raw))
}

type ecdsaSigner struct{ w *onchain.Wallet }

// personalDigest is the EIP-191 digest of msg.
func personalDigest(msg []byte) []byte {
	return onchain.Keccak256([]byte("\x19Ethereum Signed Message:\n"+strconv.Itoa(len(msg))), msg)
}

func (s ecdsaSigner) sign(msg []byte) ([]byte, error) {
	sig := s.w.SignHash(personalDigest(msg))
	rs, err := hex.DecodeString(sig.R[2:] + sig.S[2:]) // r||s, the recovery id is dropped
	return rs, err
}

func (s ecdsaSigner) SignTx(hash []byte) ([]byte, error)  { return s.sign(hash) }
func (s ecdsaSigner) SignAuth(msg []byte) ([]byte, error) { return s.sign(msg) }

// authToken builds "{deadline}:{account}:{apiKeyIndex}:{signature hex}"; deadline is in unix seconds.
func authToken(ks keySigner, deadline, account int64, keyIdx int) (string, error) {
	msg := fmt.Sprintf("%d:%d:%d", deadline, account, keyIdx)
	sig, err := ks.SignAuth([]byte(msg))
	if err != nil {
		return "", err
	}
	return msg + ":" + hex.EncodeToString(sig), nil
}

// signedTx is a signed transaction ready for sendTx.
type signedTx struct {
	Type uint8
	Info string // tx_info JSON
	Hash string // hex of the 40 byte transaction hash (the tx_hash returned by sendTx)
}

// signTx hashes the field list and attaches the signature, returning the signed transaction.
func signTx(ks keySigner, txType uint8, fields []uint64, fill func(sig []byte) interface{}) (*signedTx, error) {
	hash := hashToFp5(fields)
	sig, err := ks.SignTx(hash)
	if err != nil {
		return nil, err
	}
	info, err := json.Marshal(fill(sig))
	if err != nil {
		return nil, err
	}
	return &signedTx{Type: txType, Info: string(info), Hash: hex.EncodeToString(hash)}, nil
}

// txCommon are the per-transaction fields shared by all transaction types.
type txCommon struct {
	AccountIndex int64
	ApiKeyIndex  uint8
	ExpiredAt    int64
	Nonce        int64
	chainID      uint32
}

// head returns the hashed fields every transaction starts with.
func (c *txCommon) head(txType uint8) []uint64 {
	return []uint64{uint64(c.chainID), uint64(txType), uint64(c.Nonce), uint64(c.ExpiredAt), uint64(c.AccountIndex), uint64(c.ApiKeyIndex)}
}

// createOrderReq are the fields of a CreateOrder transaction; Price is the scaled integer price (the worst
// acceptable price for taker orders), BaseAmount the scaled size.
type createOrderReq struct {
	MarketIndex      int64
	ClientOrderIndex int64
	BaseAmount       int64
	Price            uint32
	IsAsk            uint8
	Type             uint8
	TimeInForce      uint8
	ReduceOnly       uint8
	TriggerPrice     uint32
	OrderExpiry      int64
}

func signCreateOrder(ks keySigner, c txCommon, o *createOrderReq) (*signedTx, error) {
	fields := append(c.head(txTypeCreateOrder), uint64(o.MarketIndex), uint64(o.ClientOrderIndex), uint64(o.BaseAmount),
		uint64(o.Price), uint64(o.IsAsk), uint64(o.Type), uint64(o.TimeInForce), uint64(o.ReduceOnly), uint64(o.TriggerPrice), uint64(o.OrderExpiry))
	return signTx(ks, txTypeCreateOrder, fields, func(sig []byte) interface{} {
		return &struct {
			AccountIndex int64
			ApiKeyIndex  uint8
			createOrderReq
			ExpiredAt      int64
			Nonce          int64
			Sig            []byte
			L2TxAttributes map[uint8]int64
		}{c.AccountIndex, c.ApiKeyIndex, *o, c.ExpiredAt, c.Nonce, sig, nil}
	})
}

// signCancelOrder cancels by exchange order index or client order index.
func signCancelOrder(ks keySigner, c txCommon, market, index int64) (*signedTx, error) {
	fields := append(c.head(txTypeCancelOrder), uint64(market), uint64(index))
	return signTx(ks, txTypeCancelOrder, fields, func(sig []byte) interface{} {
		return &struct {
			AccountIndex   int64
			ApiKeyIndex    uint8
			MarketIndex    int64
			Index          int64
			ExpiredAt      int64
			Nonce          int64
			Sig            []byte
			L2TxAttributes map[uint8]int64
		}{c.AccountIndex, c.ApiKeyIndex, market, index, c.ExpiredAt, c.Nonce, sig, nil}
	})
}

// signModifyOrder changes size and price of a resting order (by order index or client order index).
func signModifyOrder(ks keySigner, c txCommon, market, index, baseAmount int64, price, trigger uint32) (*signedTx, error) {
	fields := append(c.head(txTypeModifyOrder), uint64(market), uint64(index), uint64(baseAmount), uint64(price), uint64(trigger))
	return signTx(ks, txTypeModifyOrder, fields, func(sig []byte) interface{} {
		return &struct {
			AccountIndex   int64
			ApiKeyIndex    uint8
			MarketIndex    int64
			Index          int64
			BaseAmount     int64
			Price          uint32
			TriggerPrice   uint32
			ExpiredAt      int64
			Nonce          int64
			Sig            []byte
			L2TxAttributes map[uint8]int64
		}{c.AccountIndex, c.ApiKeyIndex, market, index, baseAmount, price, trigger, c.ExpiredAt, c.Nonce, sig, nil}
	})
}

// signCancelAll cancels all orders now (tif 0) or schedules the cancel at timeMs (tif 1) / aborts it (tif 2).
func signCancelAll(ks keySigner, c txCommon, tif uint8, timeMs int64) (*signedTx, error) {
	fields := append(c.head(txTypeCancelAll), uint64(tif), uint64(timeMs))
	return signTx(ks, txTypeCancelAll, fields, func(sig []byte) interface{} {
		return &struct {
			AccountIndex   int64
			ApiKeyIndex    uint8
			TimeInForce    uint8
			Time           int64
			ExpiredAt      int64
			Nonce          int64
			Sig            []byte
			L2TxAttributes map[uint8]int64
		}{c.AccountIndex, c.ApiKeyIndex, tif, timeMs, c.ExpiredAt, c.Nonce, sig, nil}
	})
}

// signUpdateLeverage sets the initial margin fraction (10000 / leverage) and margin mode (0 cross, 1 isolated).
func signUpdateLeverage(ks keySigner, c txCommon, market int64, imf uint16, mode uint8) (*signedTx, error) {
	fields := append(c.head(txTypeUpdateLeverage), uint64(market), uint64(imf), uint64(mode))
	return signTx(ks, txTypeUpdateLeverage, fields, func(sig []byte) interface{} {
		return &struct {
			AccountIndex          int64
			ApiKeyIndex           uint8
			MarketIndex           int64
			InitialMarginFraction uint16
			MarginMode            uint8
			ExpiredAt             int64
			Nonce                 int64
			Sig                   []byte
			L2TxAttributes        map[uint8]int64
		}{c.AccountIndex, c.ApiKeyIndex, market, imf, mode, c.ExpiredAt, c.Nonce, sig, nil}
	})
}
