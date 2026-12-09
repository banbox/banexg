package longbridge

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// splitSymbol splits "700.HK" / "BRK.B.US" at the last dot into code and market suffix.
func splitSymbol(sym string) (code, mkt string) {
	i := strings.LastIndexByte(sym, '.')
	if i <= 0 {
		return sym, ""
	}
	return sym[:i], strings.ToUpper(sym[i+1:])
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// toStd converts a Longbridge symbol (700.HK) to the standard one (0700.HK: HK codes padded to 4 digits).
func toStd(lb string) string {
	code, mkt := splitSymbol(lb)
	if mkt == "HK" && isDigits(code) && len(code) < 4 {
		code = utils.PadZero(code, 4)
	}
	return code + "." + mkt
}

// toLB converts a standard symbol (0700.HK) to the Longbridge one (700.HK).
func toLB(std string) string {
	code, mkt := splitSymbol(std)
	if mkt == "HK" && isDigits(code) {
		if code = strings.TrimLeft(code, "0"); code == "" {
			code = "0"
		}
	}
	return code + "." + mkt
}

func marketOf(sym string) string {
	_, mkt := splitSymbol(sym)
	return mkt
}

func marketLoc(mkt string) *time.Location {
	if m := banexg.MicOf(marketMIC[mkt]); m != nil {
		return m.Loc()
	}
	return time.UTC
}

func fmtNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func sha1Hex(b []byte) string {
	h := sha1.Sum(b)
	return hex.EncodeToString(h[:])
}

// signature builds the legacy API-key X-Api-Signature value
// (https://open.longbridge.com/docs/api, "Computing X-Api-Signature").
func signature(secret, method, path, query, token, appKey, ts string, body []byte) string {
	signed := "authorization:" + token + "\nx-api-key:" + appKey + "\nx-timestamp:" + ts + "\n"
	plain := method + "|" + path + "|" + query + "|" + signed + "|authorization;x-api-key;x-timestamp|"
	if len(body) > 0 {
		plain += sha1Hex(body)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("HMAC-SHA256|" + sha1Hex([]byte(plain))))
	return "HMAC-SHA256 SignedHeaders=authorization;x-api-key;x-timestamp, Signature=" + hex.EncodeToString(mac.Sum(nil))
}
