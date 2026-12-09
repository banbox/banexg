package mexc

import (
	"encoding/json"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// hmacHex signs data with HMAC-SHA256 and returns lower case hex (spot: over the query string; futures:
// over apiKey + timestamp + query/body).
func hmacHex(secret, data string) (string, *errs.Error) {
	return utils.Signature(data, secret, "hmac", "sha256", "hex")
}

// decimals counts the decimal places of a step such as 0.0001.
func decimals(step float64) int {
	_, frac, ok := strings.Cut(utils.FmtFloat(step), ".")
	if !ok {
		return 0
	}
	return len(frac)
}

// unwrapList returns the row array of a response that is either the array itself or an object
// holding it under resultList (paged futures listings).
func unwrapList(raw json.RawMessage) json.RawMessage {
	var page struct {
		ResultList json.RawMessage `json:"resultList"`
	}
	if len(raw) > 0 && raw[0] == '{' && json.Unmarshal(raw, &page) == nil && page.ResultList != nil {
		return page.ResultList
	}
	return raw
}

func isFuturesType(marketType string) bool {
	return marketType == banexg.MarketLinear || marketType == banexg.MarketInverse
}

// futAmountCost converts a contract count at price to the base amount and the quote cost (inverse contracts:
// the USD value of the contracts).
func futAmountCost(m *banexg.Market, vol, price float64) (amount, cost float64) {
	amount = mulFloat(vol, banexg.SizeMul(m))
	return amount, banexg.FillCost(m, amount, price)
}
