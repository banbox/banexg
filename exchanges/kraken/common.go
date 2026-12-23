package kraken

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// codeOf maps a Kraken asset id (XXBT, ZUSD, XBT.M, ETH2.S ...) to the standard currency code.
// Staking/reward suffixes after "." are dropped.
func codeOf(id string) string {
	id = strings.ToUpper(id)
	if i := strings.IndexByte(id, '.'); i > 0 {
		id = id[:i]
	}
	if code, ok := legacyCodes[id]; ok {
		return code
	}
	return id
}

// signSpot builds API-Sign: base64(HMAC-SHA512(path + SHA256(nonce + postdata), base64decode(secret))).
// postdata is the full urlencoded body including the nonce field.
func signSpot(secret, path, nonce, postdata string) (string, *errs.Error) {
	sum := sha256.Sum256([]byte(nonce + postdata))
	return hmacB64(secret, []byte(path), sum[:])
}

// signFutures builds Authent: base64(HMAC-SHA512(SHA256(postData + nonce + endpointPath), base64decode(secret))).
// endpointPath starts at /api/ (without the /derivatives prefix).
func signFutures(secret, endpoint, nonce, postData string) (string, *errs.Error) {
	sum := sha256.Sum256([]byte(postData + nonce + strings.TrimPrefix(endpoint, "/derivatives")))
	return hmacB64(secret, sum[:])
}

func hmacB64(secret string, parts ...[]byte) (string, *errs.Error) {
	key, err := base64.StdEncoding.DecodeString(secret)
	if err != nil {
		return "", errs.NewMsg(errs.CodeSignFail, "kraken api secret must be base64: %v", err)
	}
	mac := hmac.New(sha512.New, key)
	for _, p := range parts {
		mac.Write(p)
	}
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// nextNonce returns a strictly increasing millisecond nonce of the venue clock, for both APIs.
func (e *Kraken) nextNonce() int64 {
	for {
		last := atomic.LoadInt64(&e.nonce)
		n := max(e.VenueMilliSeconds(), last+1)
		if atomic.CompareAndSwapInt64(&e.nonce, last, n) {
			return n
		}
	}
}

// withDefaultAccount lets a futures-only caller pass just FuturesApiKey/FuturesApiSecret: the base
// exchange only creates an account when ApiKey is set, so the futures key doubles as the account placeholder.
func withDefaultAccount(options map[string]interface{}) map[string]interface{} {
	opts := maps.Clone(options)
	if opts == nil {
		opts = map[string]interface{}{}
	}
	_, hasCreds := opts[banexg.OptAccCreds]
	if hasCreds || opts[banexg.OptApiKey] != nil || opts[OptFuturesApiKey] == nil {
		return opts
	}
	opts[banexg.OptApiKey], opts[banexg.OptApiSecret] = opts[OptFuturesApiKey], opts[OptFuturesSecret]
	return opts
}

// futCreds returns the Futures API key and secret of an account: the account's own FuturesApiKey /
// FuturesApiSecret fields (OptAccCreds entries), falling back to the top level options.
func (e *Kraken) futCreds(accID string) (string, string, string, *errs.Error) {
	acc, err := e.GetAccount(accID)
	if err != nil {
		return accID, "", "", err
	}
	// an account's own key of the wrong type must not fall back to the top level (another account's) key
	src := acc.Data
	if src[OptFuturesApiKey] == nil {
		src = e.Options
	}
	key, err := utils.StrictMapVal(src, OptFuturesApiKey, "")
	if err != nil {
		return acc.Name, "", "", err
	}
	secret, err := utils.StrictMapVal(src, OptFuturesSecret, "")
	if err != nil {
		return acc.Name, "", "", err
	}
	if key == "" || secret == "" {
		return acc.Name, "", "", errs.NewMsg(errs.CodeCredsRequired, "kraken futures needs %s and %s (separate from the spot ApiKey/ApiSecret)", OptFuturesApiKey, OptFuturesSecret)
	}
	return acc.Name, key, secret, nil
}

// encodeParams urlencodes params with sorted keys; []string values repeat the key.
func encodeParams(params map[string]interface{}) string {
	keys := slices.Sorted(maps.Keys(params))
	vals := url.Values{}
	for _, k := range keys {
		switch v := params[k].(type) {
		case []string:
			vals[k] = append(vals[k], v...)
		case float64:
			vals.Set(k, utils.FmtFloat(v))
		default:
			vals.Set(k, fmt.Sprint(v))
		}
	}
	return vals.Encode()
}

func secToMs(v utils.Num) int64 {
	return int64(float64(v)*1000 + 0.5)
}

// decodeMap decodes a JSON object of typed values and keeps each raw item as its Info.
func decodeMap[T any](raw json.RawMessage) (map[string]*T, map[string]*banexg.Info, *errs.Error) {
	var rows map[string]json.RawMessage
	if err := utils.UnmarshalTo(raw, &rows); err != nil {
		return nil, nil, err
	}
	items := make(map[string]*T, len(rows))
	infos := make(map[string]*banexg.Info, len(rows))
	for k, row := range rows {
		var item T
		if err := utils.UnmarshalTo(row, &item); err != nil {
			return nil, nil, err
		}
		items[k], infos[k] = &item, banexg.NewInfo(row)
	}
	return items, infos, nil
}

// symbolOfID returns the standard symbol of a Kraken pair/contract id, or the id itself when unknown.
func (e *Kraken) symbolOfID(id, marketType string) string {
	if m := e.marketByID(id, marketType); m != nil {
		return m.Symbol
	}
	return id
}

// marketByID resolves a spot pair key/altname/wsname or a futures symbol (any case).
func (e *Kraken) marketByID(id, marketType string) *banexg.Market {
	if marketType == banexg.MarketSpot || marketType == "" {
		if m := e.MarketByID(id, banexg.MarketSpot); m != nil {
			return m
		}
		for _, m := range e.GetMarkets() {
			if m.Spot && (m.Info.Map()["altname"] == id || m.Info.Map()["wsname"] == id) {
				return m
			}
		}
		if marketType == banexg.MarketSpot {
			return nil
		}
	}
	return e.MarketByID(strings.ToUpper(id), banexg.MarketLinear)
}
