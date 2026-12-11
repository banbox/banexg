package kis

import (
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

const (
	calendarSpan = 30 * dayMS // days returned when the caller gives no end
)

// krxSessions is the KRX day as minutes after midnight: opening auction 08:30, regular trading from 09:00, closing
// auction 15:20 to 15:30. Unlike the root MIC table (regular 09:00-15:30) the regular session excludes the auctions,
// so Market.Sessions and the calendar are the same template.
var krxSessions = []banexg.SessionSpec{
	{Kind: banexg.SessionOpenAuc, Start: 8*60 + 30, End: 9 * 60},
	{Kind: banexg.SessionRegular, Start: 9 * 60, End: 15*60 + 20},
	{Kind: banexg.SessionCloseAuc, Start: 15*60 + 20, End: 15*60 + 30},
}

// krxDay expands krxSessions for a date.
var krxDay = &banexg.Market{TimeZone: banexg.MicOf("XKRX").TimeZone, Sessions: krxSessions}

// calendarMarket checks the market argument of FetchCalendar: KIS serves the one KRX calendar, so a KRX symbol
// (.KS / .KQ), the MICs XKRX / XKOS, "KRX" or "" are accepted and anything else is an error.
func (e *Kis) calendarMarket(market string) *errs.Error {
	switch strings.ToUpper(market) {
	case "", "KRX", "XKRX", "XKOS":
		return nil
	}
	if strings.HasSuffix(market, ".KS") || strings.HasSuffix(market, ".KQ") {
		return nil
	}
	return errs.NewMsg(errs.CodeUnsupportMarket, "kis calendar only knows the KRX, not %q", market)
}

// FetchCalendar returns the KRX trading days between startMS and endMS (inclusive Seoul dates) with their auctions
// and the continuous session, ascending. KIS publishes only which days are open (chk-holiday, production only, and it
// asks for about one call a day); late opening days such as the college entrance exam day are not reported as half
// days. Only the days KIS answers are returned. market: see calendarMarket.
func (e *Kis) FetchCalendar(market string, startMS, endMS int64, params map[string]interface{}) ([]*banexg.TradingDay, *errs.Error) {
	if err := e.calendarMarket(market); err != nil {
		return nil, err
	}
	if e.Hosts.TestNet {
		return nil, errs.NewMsg(errs.CodeSandboxNotSupport, "kis holiday calendar is not served by the paper trading environment")
	}
	if startMS <= 0 {
		startMS = e.MilliSeconds()
	}
	if endMS <= 0 {
		endMS = startMS + calendarSpan
	}
	cursor, last := seoulDate(startMS), seoulDate(endMS)
	seen := map[string]bool{}
	var res []*banexg.TradingDay
	for cursor <= last {
		rsp, _, err := e.call("FetchCalendar", MethodHoliday, trHoliday, banexg.AccParams(params,
			"BASS_DT", cursor, "CTX_AREA_FK", "", "CTX_AREA_NK", ""))
		if err != nil {
			return nil, err
		}
		rows, _, err := utils.DecodeList[holidayRow](rsp.Output)
		if err != nil {
			return nil, err
		}
		newest := cursor
		for _, r := range rows {
			if r.Date == "" || seen[r.Date] {
				continue
			}
			seen[r.Date] = true
			newest = max(newest, r.Date)
			if r.Date >= cursor && r.Date <= last && r.Open == "Y" {
				res = append(res, tradingDay(r.Date))
			}
		}
		if newest == cursor && len(rows) == 0 || len(rows) > 0 && newest < cursor {
			break
		}
		next := time.UnixMilli(seoulMS(newest, "")).In(seoul).AddDate(0, 0, 1).Format("20060102")
		if next <= cursor {
			break
		}
		cursor = next
	}
	return banexg.NormCalendar(res, seoul)
}

func tradingDay(date string) *banexg.TradingDay {
	day := date[:4] + "-" + date[4:6] + "-" + date[6:]
	return &banexg.TradingDay{Date: day, Sessions: krxDay.SessionsOn(day)}
}
