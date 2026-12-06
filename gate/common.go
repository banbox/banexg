package gate

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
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

// marketByID resolves a Gate id (pair or contract name) of the given market type.
func (e *Gate) marketByID(id, marketType string) *banexg.Market {
	return e.GetMarketById(id, marketType)
}

// symbolOf maps a Gate id to the banexg symbol, falling back to the raw id.
func (e *Gate) symbolOf(id, marketType string) string {
	if m := e.marketByID(id, marketType); m != nil {
		return m.Symbol
	}
	return id
}

// sizeMul converts contracts to base units (1 for spot and inverse contracts).
func sizeMul(m *banexg.Market) float64 {
	if m != nil && m.Contract && m.ContractSize > 0 {
		return m.ContractSize
	}
	return 1
}

func secToMs(n Num) int64 {
	return int64(math.Round(float64(n) * 1000))
}

func fmtFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// decodeItem decodes raw JSON into a typed value and a generic map (kept as Info).
func decodeItem[T any](raw json.RawMessage) (*T, map[string]interface{}, *errs.Error) {
	var item T
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	var info map[string]interface{}
	_ = json.Unmarshal(raw, &info)
	return &item, info, nil
}

func decodeList[T any](raw json.RawMessage) ([]*T, []map[string]interface{}, *errs.Error) {
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	items := make([]*T, 0, len(rows))
	infos := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		item, info, err := decodeItem[T](row)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, item)
		infos = append(infos, info)
	}
	return items, infos, nil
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

// spotAcct defaults the Gate spot `account` field (carried as ParamAccountType) to "unified" for unified accounts.
func (e *Gate) spotAcct(args map[string]interface{}) *errs.Error {
	if args[ParamAccountType] != nil {
		return nil
	}
	info, err := e.accInfo(e.GetAccName(args))
	if err != nil {
		return err
	}
	if info.Unified {
		args[ParamAccountType] = SpotAcctUnified
	}
	return nil
}

func unmarshalTo(raw json.RawMessage, out interface{}) *errs.Error {
	if err := json.Unmarshal(raw, out); err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	return nil
}

// symbolTypes returns the distinct market types of symbols in first-seen order.
func (e *Gate) symbolTypes(symbols []string) ([]string, *errs.Error) {
	var types []string
	seen := map[string]bool{}
	for _, sym := range symbols {
		m, err := e.GetMarket(sym)
		if err != nil {
			return nil, err
		}
		if !seen[m.Type] {
			seen[m.Type] = true
			types = append(types, m.Type)
		}
	}
	return types, nil
}

// argsMarketTypes returns the market types a multi-symbol query must cover: the explicit/default market
// type when no symbols are given or params pick one, otherwise the types of the symbols.
func (e *Gate) argsMarketTypes(args map[string]interface{}, symbols []string) ([]string, *errs.Error) {
	marketType, _, err := e.LoadArgsMarketType(args, symbols...)
	if err != nil {
		return nil, err
	}
	if len(symbols) == 0 {
		return []string{marketType}, nil
	}
	return e.symbolTypes(symbols)
}
