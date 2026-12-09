package webull

import (
	"math"
	"strings"
	"time"

	"github.com/banbox/banexg"
)

// parseTime parses the timestamps of Webull responses: RFC 3339 ("...Z") or with a zone like +0000 (bars).
func parseTime(s string) int64 {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05Z0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

// stdSymbol builds the standard symbol of a Webull symbol: AAPL -> AAPL.US, 00700 -> 0700.HK, 600519 -> 600519.SH.
func stdSymbol(category, sym string) string {
	switch {
	case strings.HasPrefix(category, "HK_"):
		return banexg.StdHKCode(sym) + ".HK"
	case strings.HasPrefix(category, "CN_"):
		if strings.HasPrefix(sym, "6") || strings.HasPrefix(sym, "5") || strings.HasPrefix(sym, "9") {
			return sym + ".SH"
		}
		return sym + ".SZ"
	}
	return sym + ".US"
}

// marketCode is the Webull `market` field of orders for a standard symbol.
func marketCode(symbol string) string {
	i := strings.LastIndexByte(symbol, '.')
	switch symbol[i+1:] {
	case "HK":
		return "HK"
	case "SH", "SZ":
		return "CN"
	}
	return "US"
}

// categoryOf returns the Webull category of a market (set when the market was built).
func categoryOf(m *banexg.Market) string {
	if c, ok := m.Info.Map()["category"].(string); ok {
		return c
	}
	return CatUSStock
}

// round8 removes float noise of ratio conversions (percent / 100).
func round8(v float64) float64 { return math.Round(v*1e8) / 1e8 }
