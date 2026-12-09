package ctrader

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// px converts a protocol price (1/100000 units) to a float without accumulating float error.
func px(v int64) float64 { return float64(v) / priceScale }

// vol converts a protocol volume (0.01 units) to base units.
func vol(v int64) float64 { return float64(v) / volScale }

// toVol converts base units to a protocol volume.
func toVol(amount float64) int64 { return int64(math.Round(amount * volScale)) }

// tfMillis returns the milliseconds of a timeframe such as "15m" (months count 30 days).
func tfMillis(tf string) int64 {
	n, _ := strconv.Atoi(tf[:len(tf)-1])
	unit := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour,
		'M': 30 * 24 * time.Hour}[tf[len(tf)-1]]
	return int64(time.Duration(n) * unit / time.Millisecond)
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// numericKeys are the payload fields decoded as numbers. A protobuf JSON printer writes 64-bit integers as
// strings ("positionId":"4084654"), which encoding/json cannot read into integers: normalizeNums turns them back.
var numericKeys = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`ctidTraderAccountId assetId digits symbolId pipPosition swapLong swapShort maxVolume
		minVolume stepVolume startSecond endSecond lotSize leverageId swapPeriod holidayDate volume openTimestamp orderId
		expirationTimestamp executionPrice executedVolume utcLastUpdateTimestamp limitPrice stopPrice stopLoss takeProfit
		positionId price swap commission usedMargin moneyDigits dealId filledVolume executionTimestamp balance
		depositAssetId leverageInCents low deltaOpen deltaClose deltaHigh utcTimestampInMinutes bid ask sessionClose
		timestamp id size assetClassId baseAssetId quoteAssetId symbolCategoryId grossUnrealizedPnL netUnrealizedPnL
		traderLogin retryAfter entryPrice grossProfit closedVolume deletedQuotes ctidTraderAccountIds expiresIn`) {
		numericKeys[k] = true
	}
}

var quotedNum = regexp.MustCompile(`"-?\d+(\.\d+)?"`)

// normalizeNums rewrites quoted numbers of numericKeys fields (and of arrays under such a key) to JSON numbers.
// Payloads without any quoted number are returned as is.
func normalizeNums(raw []byte) []byte {
	if !quotedNum.Match(raw) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v interface{}
	if dec.Decode(&v) != nil {
		return raw
	}
	out, err := json.Marshal(fixNums("", v))
	if err != nil {
		return raw
	}
	return out
}

func fixNums(key string, v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, c := range t {
			t[k] = fixNums(k, c)
		}
	case []interface{}:
		for i, c := range t {
			t[i] = fixNums(key, c)
		}
	case string:
		if numericKeys[key] && quotedNum.MatchString(`"`+t+`"`) {
			return json.Number(t)
		}
	}
	return v
}
