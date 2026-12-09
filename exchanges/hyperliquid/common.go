package hyperliquid

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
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

// marketExt is the adapter private data kept in Market.Ext.
type marketExt struct {
	asset, szDecimals int
	onlyIsolated      bool
	marginTiers       []marginTier
	canonical         bool
	tokenID           string
}

// extOf returns the market's private data (a zero value when unset).
func extOf(m *banexg.Market) *marketExt {
	if x, ok := m.Ext.(*marketExt); ok {
		return x
	}
	return &marketExt{}
}

func marketAsset(m *banexg.Market) int {
	return extOf(m).asset
}

func marketSzDecimals(m *banexg.Market) int {
	return extOf(m).szDecimals
}

// roundPrice applies the Hyperliquid price rule: integers are always valid (so prices from 100000 up
// are rounded to integers), otherwise at most
// 5 significant figures and at most maxDecimals-szDecimals decimals.
func roundPrice(price float64, spot bool, szDecimals int) float64 {
	maxDec := maxDecimalsPerp
	if spot {
		maxDec = maxDecimalsSpot
	}
	p := utils.RoundTo(price, max(maxDec-szDecimals, 0))
	if p >= 1e5 {
		return math.Round(p) // above 5 integer digits only whole prices are valid
	}
	if p == math.Trunc(p) {
		return p
	}
	sig, _ := strconv.ParseFloat(strconv.FormatFloat(p, 'g', maxPriceSigFigs, 64), 64)
	return utils.RoundTo(sig, max(maxDec-szDecimals, 0))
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
