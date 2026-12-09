package alpaca

import (
	"encoding/json"
	"math"
	"strconv"
	"time"

	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// timeFrames is every banexg timeframe Alpaca serves with its own name: it restricts the multiples per unit.
func timeFrames() map[string]string {
	res := map[string]string{"1d": "1Day", "1w": "1Week"}
	add := func(unit, native string, counts ...int) {
		for _, n := range counts {
			res[strconv.Itoa(n)+unit] = strconv.Itoa(n) + native
		}
	}
	for n := 1; n <= 59; n++ {
		add("m", "Min", n)
		if n <= 23 {
			add("h", "Hour", n)
		}
	}
	add("M", "Month", 1, 2, 3, 4, 6, 12)
	return res
}

// decodeMap decodes a JSON object of typed values keyed by symbol.
func decodeMap[T any](raw json.RawMessage) (map[string]*T, map[string]*banexg.Info, *errs.Error) {
	var rows map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	items := make(map[string]*T, len(rows))
	infos := make(map[string]*banexg.Info, len(rows))
	for k, row := range rows {
		item, info, err := utils.DecodeItem[T](row)
		if err != nil {
			return nil, nil, err
		}
		items[k], infos[k] = item, info
	}
	return items, infos, nil
}

func marketIDs(markets []*banexg.Market) []string {
	ids := make([]string, len(markets))
	for i, m := range markets {
		ids[i] = m.ID
	}
	return ids
}

// isoMS formats unix milliseconds as RFC 3339 with millisecond precision (UTC).
func isoMS(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")
}

// roundPrice rounds a price to what Alpaca accepts: 4 decimals below $1, otherwise whole cents.
func roundPrice(p float64) float64 {
	if p < 1 {
		return math.Round(p*1e4) / 1e4
	}
	return math.Round(p*100) / 100
}
