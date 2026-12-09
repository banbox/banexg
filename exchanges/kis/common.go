package kis

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var seoul = banexg.MicOf("XKRX").Loc()

// seoulMS converts a KIS date (YYYYMMDD) and time (HHMMSS, may be empty) to unix milliseconds, 0 when invalid.
func seoulMS(date, hhmmss string) int64 {
	if hhmmss == "" {
		hhmmss = "000000"
	}
	t, err := time.ParseInLocation("20060102150405", date+hhmmss, seoul)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// seoulDate formats unix milliseconds as the Seoul calendar date YYYYMMDD.
func seoulDate(ms int64) string {
	return time.UnixMilli(ms).In(seoul).Format("20060102")
}

// stdSymbol builds the standard symbol of a stock code and board.
func stdSymbol(code, board string) string {
	if board == boardKOSDQ {
		return code + suffixKQ
	}
	return code + suffixKS
}

// splitSymbol returns the stock code and board of a standard symbol such as 005930.KS.
func splitSymbol(symbol string) (string, string, bool) {
	code, suffix, ok := strings.Cut(symbol, ".")
	switch {
	case ok && strings.EqualFold(suffix, "KS"):
		return code, boardKOSPI, true
	case ok && strings.EqualFold(suffix, "KQ"):
		return code, boardKOSDQ, true
	}
	return code, "", false
}

// KRX price tick tables (in force since 2023-01-25): a price below Upto uses Tick. ETFs and ETNs have their own
// table; KOSDAQ stays at 100 from 50000 on. Every market of a kind shares one slice (Market.Ticks).
var (
	ticksKOSPI  = []banexg.PriceTick{{Upto: 2000, Tick: 1}, {Upto: 5000, Tick: 5}, {Upto: 20000, Tick: 10}, {Upto: 50000, Tick: 50}, {Upto: 200000, Tick: 100}, {Upto: 500000, Tick: 500}, {Tick: 1000}}
	ticksKOSDAQ = []banexg.PriceTick{{Upto: 2000, Tick: 1}, {Upto: 5000, Tick: 5}, {Upto: 20000, Tick: 10}, {Upto: 50000, Tick: 50}, {Tick: 100}}
	ticksETF    = []banexg.PriceTick{{Upto: 2000, Tick: 1}, {Tick: 5}}
)

func ticksOf(board string, etf bool) []banexg.PriceTick {
	switch {
	case etf:
		return ticksETF
	case board == boardKOSDQ:
		return ticksKOSDAQ
	}
	return ticksKOSPI
}

// exchangeOf resolves the trading venue (KRX, NXT, SOR) of a call: params[ParamExchange], else OptExchange, else KRX.
func (e *Kis) exchangeOf(args map[string]interface{}) (string, venue, *errs.Error) {
	name := strings.ToUpper(utils.PopMapVal(args, ParamExchange, utils.GetMapVal(e.Options, OptExchange, exgKRX)))
	v, ok := venues[name]
	if !ok {
		return "", v, errs.NewMsg(errs.CodeParamInvalid, "kis exchange must be KRX, NXT or SOR, got %q", name)
	}
	return name, v, nil
}

// signedChange applies the sign code of KIS (1 upper limit, 2 up, 3 flat, 4 lower limit, 5 down) to a change value
// that may arrive absolute or signed.
func signedChange(v float64, sign string) float64 {
	switch sign {
	case "4", "5":
		return -math.Abs(v)
	case "3":
		return 0
	case "1", "2":
		return math.Abs(v)
	}
	return v
}

// marketOf resolves one symbol to its market.
func (e *Kis) marketOf(symbol string) (*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	return e.GetMarket(symbol)
}

func fmtNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
