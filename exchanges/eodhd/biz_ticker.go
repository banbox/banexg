package eodhd

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// FetchTicker returns the real-time (15 minutes delayed for most exchanges) quote: OHLC and volume of the current
// session, the previous close and the change. EODHD has no bid/ask or last trade in this feed, so Last equals Close.
func (e *EODHD) FetchTicker(symbol string, params map[string]interface{}) (*banexg.Ticker, *errs.Error) {
	tickers, err := e.FetchTickers([]string{symbol}, params)
	if err != nil {
		return nil, err
	}
	if len(tickers) == 0 {
		return nil, errs.NewMsg(errs.CodeDataNotFound, "no quote for %s", symbol)
	}
	return tickers[0], nil
}

// FetchTickers quotes the symbols, 50 per request (each symbol costs one API call); symbols are required since
// EODHD has no whole-market live endpoint.
func (e *EODHD) FetchTickers(symbols []string, params map[string]interface{}) ([]*banexg.Ticker, *errs.Error) {
	if len(symbols) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "eodhd needs the symbols to quote")
	}
	var res []*banexg.Ticker
	for chunk := range slices.Chunk(symbols, quoteChunk) {
		ids := make([]string, len(chunk))
		for i, sym := range chunk {
			ids[i] = idOf(sym)
		}
		extra := []interface{}{}
		if len(ids) > 1 {
			extra = append(extra, "s", strings.Join(ids[1:], ","))
		}
		content, err := e.get("FetchTickers", MethodRealtime, ids[0], params, extra...)
		if err != nil {
			return nil, err
		}
		raw := json.RawMessage(content)
		if strings.HasPrefix(strings.TrimSpace(content), "{") { // a single symbol comes back as an object
			raw = json.RawMessage("[" + content + "]")
		}
		quotes, infos, err := utils.DecodeList[quote](raw)
		if err != nil {
			return nil, err
		}
		for i, qt := range quotes {
			res = append(res, parseQuote(qt, infos[i]))
		}
	}
	return res, nil
}

func parseQuote(q *quote, info *banexg.Info) *banexg.Ticker {
	return &banexg.Ticker{Symbol: symbolOf(q.Code), TimeStamp: int64(q.Timestamp) * 1000, Info: info,
		Open: float64(q.Open), High: float64(q.High), Low: float64(q.Low), Close: float64(q.Close), Last: float64(q.Close),
		BaseVolume: float64(q.Volume), PreviousClose: float64(q.PreviousClose), Change: float64(q.Change),
		Percentage: float64(q.ChangeP)}
}
