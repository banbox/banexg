package backpack

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// signValues renders a request value for the signing string and the wire: booleans as true/false, numbers in
// plain decimal, repeated values for []string. Null values, objects and other arrays are left out (nil).
func signValues(v interface{}) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return []string{x}
	case []string:
		return x
	case bool:
		return []string{strconv.FormatBool(x)}
	case float64:
		return []string{utils.FmtFloat(x)}
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return []string{fmt.Sprint(x)}
	case fmt.Stringer:
		return []string{x.String()}
	}
	return nil
}

// signFields returns the `key=value` parts of params in alphabetical order of the key.
func signFields(params map[string]interface{}) []string {
	keys := slices.Sorted(maps.Keys(params))
	var parts []string
	for _, k := range keys {
		for _, s := range signValues(params[k]) {
			parts = append(parts, k+"="+s)
		}
	}
	return parts
}

// signPayload builds the string that is signed:
// instruction=<instruction>&<sorted params>&timestamp=<ms>&window=<ms>.
func signPayload(instruction string, params map[string]interface{}, ts, window int64) string {
	parts := append([]string{"instruction=" + instruction}, signFields(params)...)
	parts = append(parts, "timestamp="+strconv.FormatInt(ts, 10), "window="+strconv.FormatInt(window, 10))
	return strings.Join(parts, "&")
}

// privateKey decodes the base64 Ed25519 seed (32 bytes); a 64 byte seed+public key is accepted too.
func privateKey(secret string) (ed25519.PrivateKey, *errs.Error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(secret))
	if err != nil || len(raw) != ed25519.SeedSize && len(raw) != ed25519.PrivateKeySize {
		return nil, errs.NewMsg(errs.CodeAccKeyError, "backpack Secret must be the base64 encoded 32 byte Ed25519 seed")
	}
	return ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize]), nil
}

// signMessage returns the base64 Ed25519 signature of msg.
func signMessage(secret, msg string) (string, *errs.Error) {
	key, err := privateKey(secret)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(msg))), nil
}

// window returns the X-Window (ms) of signed requests: option RecvWindow, at most 600000, default 5000.
func (e *Backpack) window() int64 {
	if w := utils.GetMapVal(e.Options, banexg.OptRecvWindow, int64(defWindow)); w > 0 && w <= 600000 {
		return w
	}
	return defWindow
}

// subscribeAuth builds the `signature` field of a private stream SUBSCRIBE: [key, signature, timestamp, window].
func (e *Backpack) subscribeAuth(accName string) ([]string, *errs.Error) {
	_, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return nil, err
	}
	ts, window := e.VenueMilliSeconds(), e.window()
	sig, err := signMessage(creds.Secret, signPayload(instrSubscribe, nil, ts, window))
	if err != nil {
		return nil, err
	}
	return []string{creds.ApiKey, sig, strconv.FormatInt(ts, 10), strconv.FormatInt(window, 10)}, nil
}

// marketTypeOf returns the market type of a Backpack symbol id.
func marketTypeOf(id string) string {
	if strings.HasSuffix(id, perpSuffix) {
		return banexg.MarketLinear
	}
	return banexg.MarketSpot
}

// posSideOf is the position side of orders and fills of a market id: perpetuals are net positions, spot has none.
func posSideOf(id string) string {
	if marketTypeOf(id) == banexg.MarketLinear {
		return banexg.PosSideBoth
	}
	return ""
}

// apiMarketType is the `marketType` query value of a banexg market type.
func apiMarketType(marketType string) (string, *errs.Error) {
	switch marketType {
	case banexg.MarketSpot:
		return TypeSpot, nil
	case banexg.MarketLinear:
		return TypePerp, nil
	}
	return "", errs.NewMsg(errs.CodeUnsupportMarket, "backpack supports spot and linear (perpetual) markets, got: %s", marketType)
}

// symbolOf maps a Backpack id to the banexg symbol, falling back to the raw id.
func (e *Backpack) symbolOf(id string) string {
	if m := e.MarketByID(id, marketTypeOf(id)); m != nil {
		return m.Symbol
	}
	return id
}

// parseTime parses Backpack's UTC timestamps: RFC3339, "2006-01-02T15:04:05[.fff]" and "2006-01-02 15:04:05".
func parseTime(s string) int64 {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

// sideOf maps the banexg order side to Backpack's Bid/Ask.
func sideOf(side string) (string, *errs.Error) {
	switch strings.ToLower(side) {
	case banexg.OdSideBuy:
		return SideBid, nil
	case banexg.OdSideSell:
		return SideAsk, nil
	}
	return "", errs.NewMsg(errs.CodeParamInvalid, "invalid order side: %s", side)
}

func fromSide(side string) string {
	if side == SideBid {
		return banexg.OdSideBuy
	}
	return banexg.OdSideSell
}

// clientIdOf converts a banexg client order id to Backpack's uint32 clientId.
func clientIdOf(id string) (uint32, *errs.Error) {
	n, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		return 0, errs.NewMsg(errs.CodeParamInvalid, "backpack client order id must be a decimal uint32, got %q", id)
	}
	return uint32(n), nil
}
