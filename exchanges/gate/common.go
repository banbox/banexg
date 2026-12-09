package gate

import (
	"crypto/sha512"
	"encoding/hex"
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// settleOfType returns the futures settle path segment of a banexg market type.
func settleOfType(marketType string) (string, *errs.Error) {
	switch marketType {
	case banexg.MarketLinear:
		return SettleUSDT, nil
	case banexg.MarketInverse:
		return SettleBTC, nil
	}
	return "", errs.NewMsg(errs.CodeUnsupportMarket, "gate futures only supports linear/inverse, got: %s", marketType)
}

func settleOf(market *banexg.Market) (string, *errs.Error) {
	return settleOfType(market.Type)
}

func secToMs(n utils.Num) int64 {
	return int64(math.Round(float64(n) * 1000))
}

// normClientId turns a caller client id into Gate's `text` ("t-" prefix, <=28 bytes after it, [0-9A-Za-z_.-]).
func normClientId(id string) (string, *errs.Error) {
	id = strings.TrimPrefix(id, "t-")
	if id == "" || len(id) > 28 {
		return "", errs.NewMsg(errs.CodeParamInvalid, "gate client order id must be 1-28 bytes after the t- prefix")
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r == '-' || r == '.') {
			return "", errs.NewMsg(errs.CodeParamInvalid, "gate client order id allows only 0-9 A-Z a-z _ - .")
		}
	}
	return "t-" + id, nil
}

// signRequest builds the APIv4 signature: HMAC-SHA512 over
// "method\n/api/v4/path\nquery\nhex(sha512(body))\ntimestamp(seconds)".
func signRequest(secret, method, path, query, body string, ts int64) (string, *errs.Error) {
	bodyHash := sha512.Sum512([]byte(body))
	payload := method + "\n" + path + "\n" + query + "\n" + hex.EncodeToString(bodyHash[:]) + "\n" + strconv.FormatInt(ts, 10)
	return utils.Signature(payload, secret, "hmac", "sha512", "hex")
}

// wsSignature signs a websocket subscribe request: HMAC-SHA512 hex of "channel=..&event=..&time=..".
func wsSignature(secret, channel, event string, ts int64) (string, *errs.Error) {
	return utils.Signature("channel="+channel+"&event="+event+"&time="+strconv.FormatInt(ts, 10), secret, "hmac", "sha512", "hex")
}

// splitOrderID reports whether id is a price-triggered order id ("algo:<n>") and returns the bare id.
func splitOrderID(id string) (string, bool) {
	if strings.HasPrefix(id, AlgoIdPrefix) {
		return strings.TrimPrefix(id, AlgoIdPrefix), true
	}
	return id, false
}

// isTrigOrder reports whether the order id or ParamAlgoOrder asks for a price-triggered order.
func isTrigOrder(id string, args map[string]interface{}) (string, bool) {
	algo := utils.PopMapVal(args, banexg.ParamAlgoOrder, false)
	bare, prefixed := splitOrderID(id)
	return bare, algo || prefixed
}

// spotAcct defaults the Gate spot `account` field (carried as banexg.ParamAccountType) to "unified" for unified accounts.
func (e *Gate) spotAcct(args map[string]interface{}) *errs.Error {
	if err := banexg.RejectRenamed(args, "acctType", banexg.ParamAccountType); err != nil {
		return err
	}
	if args[banexg.ParamAccountType] != nil {
		return nil
	}
	info, err := e.accInfo(e.GetAccName(args))
	if err != nil {
		return err
	}
	if info.Unified {
		args[banexg.ParamAccountType] = SpotAcctUnified
	}
	return nil
}
