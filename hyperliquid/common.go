package hyperliquid

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func pf(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func fmtNum(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func decode(content string, out interface{}) *errs.Error {
	if err := json.Unmarshal([]byte(content), out); err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	return nil
}

func sideOf(isBuy bool) string {
	if isBuy {
		return banexg.OdSideBuy
	}
	return banexg.OdSideSell
}

// sideFromWire maps the wire side letters: B = buy (bid), A = sell (ask).
func sideFromWire(s string) string {
	return sideOf(s == "B")
}

func marketAsset(m *banexg.Market) int {
	asset, _ := m.Info["asset"].(int)
	return asset
}

func marketSzDecimals(m *banexg.Market) int {
	n, _ := m.Info["szDecimals"].(int)
	return n
}

func roundTo(v float64, decimals int) float64 {
	pow := math.Pow10(decimals)
	return math.Round(v*pow) / pow
}

// roundPrice applies the Hyperliquid price rule: integers are always valid (so prices from 100000 up
// are rounded to integers), otherwise at most
// 5 significant figures and at most maxDecimals-szDecimals decimals.
func roundPrice(price float64, spot bool, szDecimals int) float64 {
	maxDec := maxDecimalsPerp
	if spot {
		maxDec = maxDecimalsSpot
	}
	p := roundTo(price, max(maxDec-szDecimals, 0))
	if p >= 1e5 {
		return math.Round(p) // above 5 integer digits only whole prices are valid
	}
	if p == math.Trunc(p) {
		return p
	}
	sig, _ := strconv.ParseFloat(strconv.FormatFloat(p, 'g', maxPriceSigFigs, 64), 64)
	return roundTo(sig, max(maxDec-szDecimals, 0))
}

// PrecPrice rounds to the exchange price rule (see roundPrice) instead of a fixed tick.
func (e *Hyperliquid) PrecPrice(m *banexg.Market, price float64) (float64, *errs.Error) {
	return roundPrice(price, m.Spot, marketSzDecimals(m)), nil
}

// validCloid checks the client order id format: 0x + 32 hex chars (128 bit).
func validCloid(s string) bool {
	if len(s) != 34 || !strings.HasPrefix(s, "0x") {
		return false
	}
	for _, c := range s[2:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// marketByCoin finds the market of an API coin name ("BTC", "@107", "PURR/USDC").
func (e *Hyperliquid) marketByCoin(coin string) *banexg.Market {
	e.MarketsByIdLock.Lock()
	defer e.MarketsByIdLock.Unlock()
	if list := e.MarketsById[coin]; len(list) > 0 {
		return list[0]
	}
	return nil
}

func (e *Hyperliquid) symbolOf(coin string) string {
	if m := e.marketByCoin(coin); m != nil {
		return m.Symbol
	}
	return coin
}
