package paradex

import (
	"fmt"
	"math/big"

	"github.com/banbox/banexg/onchain/stark"
	"github.com/shopspring/decimal"
)

// Orders and auth requests are signed as SNIP-12 revision 0 typed data (paradex-py message/auth.py and
// message/order.py): the domain is {name: Paradex, chainId: <starknet_chain_id of /system/config>, version: 1}.

// signSeed is the extra RFC6979 entropy paradex-py mixes into its nonces; the server accepts any valid signature.
var signSeed = big.NewInt(32)

var (
	domainFields = []stark.Field{{Name: "name", Type: "felt"}, {Name: "chainId", Type: "felt"}, {Name: "version", Type: "felt"}}
	authFields   = []stark.Field{{Name: "method", Type: "felt"}, {Name: "path", Type: "felt"}, {Name: "body", Type: "felt"},
		{Name: "timestamp", Type: "felt"}, {Name: "expiration", Type: "felt"}}
	orderFields = []stark.Field{{Name: "timestamp", Type: "felt"}, {Name: "market", Type: "felt"}, {Name: "side", Type: "felt"},
		{Name: "orderType", Type: "felt"}, {Name: "size", Type: "felt"}, {Name: "price", Type: "felt"}}
	modifyFields = append(append([]stark.Field{}, orderFields...), stark.Field{Name: "id", Type: "felt"})
)

func typedData(chainID, primary string, fields []stark.Field, msg map[string]interface{}) *stark.TypedData {
	return &stark.TypedData{
		Types:       map[string][]stark.Field{"StarkNetDomain": domainFields, primary: fields},
		PrimaryType: primary,
		Domain:      map[string]interface{}{"name": "Paradex", "chainId": stark.ShortString(chainID), "version": 1},
		Message:     msg,
	}
}

// authTypedData is the message signed to obtain a JWT: POST /v1/auth with an empty body.
func authTypedData(chainID string, ts, exp int64) *stark.TypedData {
	return typedData(chainID, "Request", authFields, map[string]interface{}{
		"method": "POST", "path": "/v1/auth", "body": "", "timestamp": ts, "expiration": exp})
}

// orderSign is what an order signature covers; Size and Price are decimal strings as sent to the API.
type orderSign struct {
	Market, Side, Type string // Side is BUY or SELL
	Size, Price        string
	Timestamp          int64
	ModifyID           string // set when modifying
}

// chainValue converts a decimal string to the signed integer with 8 decimals ("98.12345678" -> "9812345678").
func chainValue(s string) (string, error) {
	d, err := decimal.NewFromString(s)
	if err != nil {
		return "", fmt.Errorf("invalid number %q", s)
	}
	d = d.Shift(priceScale)
	if d.Sign() < 0 || !d.Equal(d.Truncate(0)) {
		return "", fmt.Errorf("%s needs more than %d decimals or is negative", s, priceScale)
	}
	return d.StringFixed(0), nil
}

func orderTypedData(chainID string, o *orderSign) (*stark.TypedData, error) {
	size, err := chainValue(o.Size)
	if err != nil {
		return nil, err
	}
	price := "0" // market orders (any *_MARKET type) sign price 0
	if o.Price != "" {
		if price, err = chainValue(o.Price); err != nil {
			return nil, err
		}
	}
	side := "2"
	if o.Side == "BUY" {
		side = "1"
	}
	msg := map[string]interface{}{"timestamp": o.Timestamp, "market": o.Market, "side": side,
		"orderType": o.Type, "size": size, "price": price}
	if o.ModifyID == "" {
		return typedData(chainID, "Order", orderFields, msg), nil
	}
	msg["id"] = o.ModifyID
	return typedData(chainID, "ModifyOrder", modifyFields, msg), nil
}

// signTyped signs typed data and returns the API string form ["r","s"] (decimal integers).
func signTyped(td *stark.TypedData, account, priv *big.Int) (string, error) {
	r, s, err := stark.SignTypedData(td, account, priv, signSeed)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`["%s","%s"]`, r.String(), s.String()), nil
}
