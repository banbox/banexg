package massive

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var tfPattern = regexp.MustCompile(`^(\d+)([mhdwMy])$`)

var tfSpans = map[string]string{"m": "minute", "h": "hour", "d": "day", "w": "week", "M": "month", "y": "year"}

// tfToSpan converts a banexg timeframe (5m, 1h, 1d, 1w, 1M, 1y) to the aggregates multiplier and timespan.
// Multiples of the base unit are built by Massive from 1 minute / 1 day bars. intraday tells minute and hour bars.
func tfToSpan(tf string) (mult int, span string, intraday bool, err *errs.Error) {
	m := tfPattern.FindStringSubmatch(tf)
	if m != nil {
		if n, _ := strconv.Atoi(m[1]); n > 0 {
			return n, tfSpans[m[2]], m[2] == "m" || m[2] == "h", nil
		}
	}
	return 0, "", false, errs.NewMsg(errs.CodeInvalidTimeFrame, "massive does not support timeframe %q", tf)
}

// tradeDayStart is when the trade date of a New York calendar date begins: 9:00 PM ET on the evening before from
// overnightFrom on (the overnight session opens), 00:00 ET before.
func tradeDayStart(date string) int64 {
	if date >= overnightFrom {
		return banexg.ClockMS(date, banexg.NYLoc, overnightMin-24*60)
	}
	return banexg.DateMS(date, banexg.NYLoc)
}

// dayBarTime normalizes the stamp of a day or longer bar to 00:00 ET of its trade date. Bars of trade dates from
// overnightFrom on are stamped 9:00 PM ET of the evening before, older bars already at 00:00 ET.
func dayBarTime(ms int64) int64 {
	t := time.UnixMilli(ms).In(banexg.NYLoc)
	if t.Hour() >= 21 {
		t = t.AddDate(0, 0, 1)
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, banexg.NYLoc).UnixMilli()
}

// symbolOf maps a Massive ticker to the banexg symbol.
func symbolOf(id string) string {
	return id + symbolSuffix
}

// idOf maps a banexg symbol (AAPL.US) to the Massive ticker; a bare ticker is accepted too. No market catalog is
// needed, so data calls work on plans whose rate limit makes loading all tickers slow.
func idOf(symbol string) string {
	return strings.TrimSuffix(symbol, symbolSuffix)
}

// requestURL builds the url of a followed next_url: the path and query of the link on the configured REST host,
// so the key never goes to another host.
func (e *Massive) requestURL(next string) (string, *errs.Error) {
	u, err := url.Parse(next)
	if err != nil || u.Path == "" {
		return "", errs.NewMsg(errs.CodeInvalidResponse, "bad next_url %q", next)
	}
	res := strings.TrimRight(e.GetHost(HostRest), "/") + u.EscapedPath()
	if u.RawQuery != "" {
		res += "?" + u.RawQuery
	}
	return res, nil
}

// numItems collects the numeric fields of a raw record as float items.
func numItems(info *banexg.Info) map[string]float64 {
	items := make(map[string]float64, len(info.Map()))
	for k, v := range info.Map() {
		if f, ok := v.(float64); ok {
			items[k] = f
		}
	}
	return items
}
