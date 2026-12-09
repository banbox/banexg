package hyperliquid

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/banbox/banexg/onchain"
)

const (
	signatureChainID = "0x66eee" // chain used by the wallet for user-signed actions; any chain works
	zeroAddress      = "0x0000000000000000000000000000000000000000"
)

var eip712Domain = []onchain.Field{
	{Name: "name", Type: "string"}, {Name: "version", Type: "string"},
	{Name: "chainId", Type: "uint256"}, {Name: "verifyingContract", Type: "address"},
}

// actionHash is keccak256(msgpack(action) || nonce || vault || expiresAfter), the connectionId of an L1 action.
func actionHash(action interface{}, vault string, nonce uint64, expiresAfter uint64) ([]byte, error) {
	data, err := packMsg(nil, action)
	if err != nil {
		return nil, err
	}
	data = binary.BigEndian.AppendUint64(data, nonce)
	if vault == "" {
		data = append(data, 0)
	} else {
		raw, err := hex.DecodeString(strings.TrimPrefix(vault, "0x"))
		if err != nil || len(raw) != 20 {
			return nil, fmt.Errorf("invalid vault address %q", vault)
		}
		data = append(append(data, 1), raw...)
	}
	if expiresAfter > 0 {
		data = binary.BigEndian.AppendUint64(append(data, 0), expiresAfter)
	}
	return onchain.Keccak256(data), nil
}

// signL1 signs a trading action (order/cancel/leverage...) with the phantom agent scheme.
func signL1(w *onchain.Wallet, action interface{}, vault string, nonce, expiresAfter uint64, mainnet bool) (onchain.Signature, error) {
	hash, err := actionHash(action, vault, nonce, expiresAfter)
	if err != nil {
		return onchain.Signature{}, err
	}
	source := "b"
	if mainnet {
		source = "a"
	}
	return w.SignTypedData(&onchain.TypedData{
		Types: map[string][]onchain.Field{
			"EIP712Domain": eip712Domain,
			"Agent":        {{Name: "source", Type: "string"}, {Name: "connectionId", Type: "bytes32"}},
		},
		PrimaryType: "Agent",
		Domain: map[string]interface{}{"name": "Exchange", "version": "1", "chainId": 1337,
			"verifyingContract": zeroAddress},
		Message: map[string]interface{}{"source": source, "connectionId": hash},
	})
}

// userSigned describes the EIP-712 struct of a user-signed action (transfers, withdraw, approveAgent).
type userSigned struct {
	primary string
	fields  []onchain.Field
}

func fields(pairs ...string) []onchain.Field {
	res := make([]onchain.Field, 0, len(pairs)/2+1)
	res = append(res, onchain.Field{Name: "hyperliquidChain", Type: "string"})
	for i := 0; i+1 < len(pairs); i += 2 {
		res = append(res, onchain.Field{Name: pairs[i], Type: pairs[i+1]})
	}
	return res
}

// userSignedTypes maps action type to its signing struct, as defined by the official SDK.
var userSignedTypes = map[string]*userSigned{
	"usdSend":          {"HyperliquidTransaction:UsdSend", fields("destination", "string", "amount", "string", "time", "uint64")},
	"spotSend":         {"HyperliquidTransaction:SpotSend", fields("destination", "string", "token", "string", "amount", "string", "time", "uint64")},
	"withdraw3":        {"HyperliquidTransaction:Withdraw", fields("destination", "string", "amount", "string", "time", "uint64")},
	"usdClassTransfer": {"HyperliquidTransaction:UsdClassTransfer", fields("amount", "string", "toPerp", "bool", "nonce", "uint64")},
	"approveAgent": {"HyperliquidTransaction:ApproveAgent",
		fields("agentAddress", "address", "agentName", "string", "nonce", "uint64")},
}

// signUser signs a user-signed action. action must already contain hyperliquidChain and signatureChainId.
func signUser(w *onchain.Wallet, us *userSigned, action omap) (onchain.Signature, error) {
	return w.SignTypedData(&onchain.TypedData{
		Types:       map[string][]onchain.Field{"EIP712Domain": eip712Domain, us.primary: us.fields},
		PrimaryType: us.primary,
		Domain: map[string]interface{}{"name": "HyperliquidSignTransaction", "version": "1",
			"chainId": 0x66eee, "verifyingContract": zeroAddress},
		Message: action.toMap(),
	})
}
