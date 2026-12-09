package tiger

import (
	"cmp"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// stdSymbol builds the standard symbol of a Tiger symbol: AAPL -> AAPL.US, 00700 -> 0700.HK, 600519 -> 600519.SH,
// D05 -> D05.SG; indices keep their leading dot (.DJI -> .DJI.US).
func stdSymbol(market, sym string) string {
	switch market {
	case MktHK:
		return banexg.StdHKCode(sym) + ".HK"
	case MktCN:
		if strings.HasPrefix(sym, "6") || strings.HasPrefix(sym, "5") || strings.HasPrefix(sym, "9") {
			return sym + ".SH"
		}
		return sym + ".SZ"
	case MktSG:
		return sym + ".SG"
	}
	return sym + ".US"
}

// tigerID converts the code part of a standard symbol to the Tiger id: 0700 -> 00700 on HK.
func tigerID(market, code string) string {
	if market == MktHK {
		return utils.PadZero(code, 5)
	}
	return code
}

// marketOfSuffix is the Tiger market of a symbol suffix, "" for the others.
func marketOfSuffix(suffix string) string {
	switch suffix {
	case "US":
		return MktUS
	case "HK":
		return MktHK
	case "SH", "SZ":
		return MktCN
	case "SG":
		return MktSG
	}
	return ""
}

// marketOfSymbol is the Tiger market of a standard symbol.
func marketOfSymbol(symbol string) string {
	return cmp.Or(marketOfSuffix(symbol[strings.LastIndexByte(symbol, '.')+1:]), MktUS)
}

// marketOfMic is the Tiger market of an exchange MIC, "" when Tiger has none.
func marketOfMic(mic string) string {
	if info := banexg.MicOf(mic); info != nil {
		return marketOfSuffix(info.Suffix)
	}
	return ""
}

// marketOf returns the Tiger market of a loaded market.
func marketOf(m *banexg.Market) string {
	if s, ok := m.Info.Map()["market"].(string); ok && s != "" {
		return s
	}
	return marketOfSymbol(m.Symbol)
}

// splitQty splits a quantity into the integer and decimal scale the API takes: 0.5 -> (5, 1), 773 -> (773, 0).
func splitQty(amount float64) (int64, int, *errs.Error) {
	text := strconv.FormatFloat(amount, 'f', -1, 64)
	scale := 0
	if i := strings.IndexByte(text, '.'); i >= 0 {
		scale = len(text) - i - 1
	}
	if scale > 8 {
		return 0, 0, errs.NewMsg(errs.CodeParamInvalid, "quantity %v has too many decimals", amount)
	}
	return int64(math.Round(amount * math.Pow10(scale))), scale, nil
}

// joinQty is the inverse of splitQty: quantity / 10^scale.
func joinQty(v, scale utils.Num) float64 {
	return float64(v) / math.Pow10(int(scale))
}

// roundN removes float noise of ratio conversions.
func roundN(v float64) float64 { return math.Round(v*1e8) / 1e8 }

// unwrap checks the envelope and returns `data` (a JSON value, or a JSON text wrapped in a string).
func unwrap(api *banexg.Entry, content string) (string, *errs.Error) {
	if err := mapBodyError(api, 200, content); err != nil {
		return "", err
	}
	var env Envelope
	if err := utils.UnmarshalTo([]byte(content), &env); err != nil {
		return "", err
	}
	if len(env.Data) > 0 && env.Data[0] == '"' {
		var s string
		if json.Unmarshal(env.Data, &s) == nil {
			return s, nil
		}
	}
	return string(env.Data), nil
}

func requestTo[T any](e *Tiger, caller, method string, params map[string]interface{}) (*T, *errs.Error) {
	raw, err := e.RequestData(caller, method, params)
	if err != nil {
		return nil, err
	}
	var out T
	if len(raw) == 0 || string(raw) == "null" {
		return &out, nil
	}
	return &out, utils.UnmarshalTo(raw, &out)
}

// symbolOf maps a Tiger market + symbol to the standard symbol.
func (e *Tiger) symbolOf(market, id string) string {
	if market != "" {
		return stdSymbol(market, id)
	}
	if m := e.MarketByID(id, banexg.MarketSpot); m != nil {
		return m.Symbol
	}
	return id
}

// quoteParams returns request params with the market data access claimed first when OptGrabQuote is set.
func (e *Tiger) quoteParams(params map[string]interface{}) (map[string]interface{}, *errs.Error) {
	args := utils.SafeParams(params)
	if utils.GetMapVal(e.Options, OptGrabQuote, false) {
		e.grabLock.Lock()
		defer e.grabLock.Unlock()
		if !e.grabbedOk {
			if _, err := e.RequestData("grabQuote", MethodGrabQuote, banexg.AccParams(args)); err != nil {
				return nil, err
			}
			e.grabbedOk = true
		}
	}
	return args, nil
}
