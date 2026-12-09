package kucoin

import (
	"encoding/json"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func nsToMs(n utils.Num) int64 {
	return int64(float64(n) / 1e6)
}

// signRequest builds the KC-API-SIGN header: base64(HMAC-SHA256(secret, timestamp+method+path[?query]+body)).
func signRequest(secret, ts, method, requestPath, body string) (string, *errs.Error) {
	return utils.Signature(ts+method+requestPath+body, secret, "hmac", "sha256", "base64")
}

// signPassphrase builds the KC-API-PASSPHRASE header of API key version 2: base64(HMAC-SHA256(secret, passphrase)).
func signPassphrase(secret, passphrase string) (string, *errs.Error) {
	return utils.Signature(passphrase, secret, "hmac", "sha256", "base64")
}

// normClientId validates a client order id: KuCoin allows up to 40 chars of [0-9A-Za-z_-].
func normClientId(id string) (string, *errs.Error) {
	if id == "" || len(id) > 40 {
		return "", errs.NewMsg(errs.CodeParamInvalid, "kucoin clientOid must be 1-40 chars")
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r == '-') {
			return "", errs.NewMsg(errs.CodeParamInvalid, "kucoin clientOid allows only 0-9 A-Z a-z _ -")
		}
	}
	return id, nil
}

// futMarket resolves a futures contract id (linear or inverse) to its market.
func (e *KuCoin) futMarket(id string) *banexg.Market {
	if m := e.MarketByID(id, banexg.MarketLinear); m != nil {
		return m
	}
	return e.MarketByID(id, banexg.MarketInverse)
}

// rawField returns the raw JSON of a top-level object field (nil when absent).
func rawField(raw json.RawMessage, key string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m[key]
}
