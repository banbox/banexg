package zerodha

import (
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

var kolkata = banexg.MicOf(micNSE).Loc() // India Standard Time

const (
	layoutIST    = "2006-01-02 15:04:05"
	layoutCandle = "2006-01-02T15:04:05-0700"
)

// parseIST parses a Kite timestamp "2006-01-02 15:04:05" (India Standard Time) into unix ms, 0 when empty or invalid.
func parseIST(s string) int64 {
	t, err := time.ParseInLocation(layoutIST, s, kolkata)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// fmtIST formats unix ms as a Kite request timestamp.
func fmtIST(ms int64) string { return time.UnixMilli(ms).In(kolkata).Format(layoutIST) }

func fmtNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// marketID is the Kite instrument key "EXCHANGE:TRADINGSYMBOL" used by the quote API and as Market.ID.
func marketID(exchange, tradingSymbol string) string { return exchange + ":" + tradingSymbol }

// underlyingOf returns the underlying of a derivative: its name, or the leading letters of the trading symbol
// (older dumps have no name for options).
func underlyingOf(name, tradingSymbol string) string {
	if name != "" {
		return name
	}
	if i := strings.IndexAny(tradingSymbol, "0123456789"); i > 0 {
		return tradingSymbol[:i]
	}
	return tradingSymbol
}

// symbolOf maps a Kite exchange and trading symbol to the standard symbol of a loaded market, falling back to the
// stock symbol form for stocks that are not loaded.
func (e *Zerodha) symbolOf(exchange, tradingSymbol string) string {
	if m := e.marketByKey(exchange, tradingSymbol); m != nil {
		return m.Symbol
	}
	return tradingSymbol + exchanges[exchange].suffix
}

// marketByKey finds a loaded market (stock, future or option) by its Kite exchange and trading symbol.
func (e *Zerodha) marketByKey(exchange, tradingSymbol string) *banexg.Market {
	id := marketID(exchange, tradingSymbol)
	for _, typ := range []string{banexg.MarketSpot, banexg.MarketLinear, banexg.MarketOption} {
		if m := e.MarketByID(id, typ); m != nil {
			return m
		}
	}
	return nil
}

// marketOf resolves a standard symbol to its market.
func (e *Zerodha) marketOf(symbol string) (*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	return e.GetMarket(symbol)
}

// lotOf is the number of shares per contract: the lot size of derivatives, 1 for stocks.
func lotOf(m *banexg.Market) float64 {
	if m != nil && m.Contract && m.ContractSize > 0 {
		return m.ContractSize
	}
	return 1
}

// token returns the instrument token of a market used by the historical API and the stream.
func token(m *banexg.Market) uint32 {
	switch v := m.Info.Map()["instrument_token"].(type) {
	case uint32:
		return v
	case float64:
		return uint32(v)
	case string:
		n, _ := strconv.ParseUint(v, 10, 32)
		return uint32(n)
	}
	return 0
}
