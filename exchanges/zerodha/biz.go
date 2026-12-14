package zerodha

import (
	"encoding/csv"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Zerodha) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot}
	}
	e.MapApiError = mapApiError
	return nil
}

// exchangesFor lists the Kite exchanges to download for the market types: spot stocks come from NSE and BSE,
// futures and options from NFO and BFO.
func exchangesFor(marketTypes []string) []string {
	var res []string
	for _, typ := range marketTypes {
		switch typ {
		case banexg.MarketSpot:
			res = append(res, exgNSE, exgBSE)
		case banexg.MarketLinear, banexg.MarketOption:
			res = append(res, exgNFO, exgBFO)
		}
	}
	return res
}

func makeFetchMarkets(e *Zerodha) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		want := map[string]bool{}
		for _, typ := range marketTypes {
			want[typ] = true
		}
		result := make(banexg.MarketMap)
		done := map[string]bool{}
		for _, exchange := range exchangesFor(marketTypes) {
			if done[exchange] {
				continue
			}
			done[exchange] = true
			text, err := e.CallApi("FetchMarkets", MethodInstruments, map[string]interface{}{"exchange": exchange})
			if err != nil {
				return nil, err
			}
			items, err := parseInstruments(text)
			if err != nil {
				return nil, err
			}
			for _, it := range items {
				if m := buildMarket(it, e.MilliSeconds()); m != nil && want[m.Type] {
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

// instrument is one row of the instruments dump.
type instrument struct {
	Token                                      uint32
	ExchangeToken                              string
	TradingSymbol, Name, Expiry, Type, Segment string
	Exchange                                   string
	Strike, Tick, Lot                          float64
}

// parseInstruments reads the CSV dump (header: instrument_token,exchange_token,tradingsymbol,name,last_price,expiry,
// strike,tick_size,lot_size,instrument_type,segment,exchange; names are quoted).
func parseInstruments(text string) ([]*instrument, *errs.Error) {
	rd := csv.NewReader(strings.NewReader(text))
	rd.FieldsPerRecord = -1
	rd.LazyQuotes = true
	rows, err := rd.ReadAll()
	if err != nil {
		return nil, errs.New(errs.CodeInvalidResponse, err)
	}
	if len(rows) == 0 {
		return nil, errs.NewMsg(errs.CodeInvalidResponse, "empty instruments dump")
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[h] = i
	}
	for _, h := range []string{"instrument_token", "tradingsymbol", "exchange", "segment", "instrument_type"} {
		if _, ok := col[h]; !ok {
			return nil, errs.NewMsg(errs.CodeInvalidResponse, "instruments dump has no %s column", h)
		}
	}
	res := make([]*instrument, 0, len(rows)-1)
	for _, r := range rows[1:] {
		get := func(name string) string {
			if i, ok := col[name]; ok && i < len(r) {
				return r[i]
			}
			return ""
		}
		tok, _ := strconv.ParseUint(get("instrument_token"), 10, 32)
		res = append(res, &instrument{
			Token: uint32(tok), ExchangeToken: get("exchange_token"), TradingSymbol: get("tradingsymbol"), Name: get("name"),
			Expiry: get("expiry"), Type: get("instrument_type"), Segment: get("segment"), Exchange: get("exchange"),
			Strike: utils.StrToFloat(get("strike")), Tick: utils.StrToFloat(get("tick_size")), Lot: utils.StrToFloat(get("lot_size")),
		})
	}
	return res, nil
}

// buildMarket maps an instrument to a market; nil for instruments that are not modelled (other exchanges, indices
// of other venues, unknown types).
func buildMarket(it *instrument, nowMS int64) *banexg.Market {
	info, ok := exchanges[it.Exchange]
	if !ok || it.TradingSymbol == "" {
		return nil
	}
	tick := it.Tick
	if tick <= 0 {
		tick = 0.01 // indices carry no tick
	}
	lot := it.Lot
	if lot <= 0 {
		lot = 1
	}
	m := &banexg.Market{
		ID: marketID(it.Exchange, it.TradingSymbol), Quote: inrCode, Settle: inrCode, QuoteID: inrCode, SettleID: inrCode,
		Active: true, FeeSide: "quote",
		Info: banexg.InfoOf(map[string]interface{}{
			"instrument_token": it.Token, "exchange_token": it.ExchangeToken, "tradingsymbol": it.TradingSymbol,
			"exchange": it.Exchange, "segment": it.Segment, "instrument_type": it.Type, "name": it.Name, "lot_size": lot,
		}),
		Precision: &banexg.Precision{Price: tick, ModePrice: banexg.PrecModeTickSize, Amount: 1, ModeAmount: banexg.PrecModeTickSize},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: 1},
			Market: banexg.LimitRange{},
		},
	}
	banexg.SetMic(m, info.mic)
	switch {
	case it.Exchange == exgNSE || it.Exchange == exgBSE:
		m.Base, m.BaseID = it.TradingSymbol, it.TradingSymbol
		m.Symbol = it.TradingSymbol + info.suffix
		m.Type, m.Spot, m.Asset = banexg.MarketSpot, true, banexg.AssetStock
		m.Limits.Amount.Min = lot // some series (SME, bonds) trade in lots of more than one share; amounts stay shares
		m.Stock = &banexg.StockSpec{LotSize: lot}
		m.SetName(banexg.LangEn, it.Name)
		if it.Segment == "INDICES" {
			m.Asset, m.Active = banexg.AssetIndex, false // quotes and candles only
		}
	case it.Type == "FUT" || it.Type == "CE" || it.Type == "PE":
		expiry, err := time.ParseInLocation("2006-01-02", it.Expiry, kolkata)
		if err != nil {
			return nil
		}
		base := underlyingOf(it.Name, it.TradingSymbol)
		m.Base, m.BaseID, m.Underlying, m.Product = base, base, base, base
		ym, _ := strconv.Atoi(expiry.Format("200601"))
		m.Futures = &banexg.FutureSpec{DeliveryMonth: ym}
		m.Expiry = expiry.Add(15*time.Hour + 30*time.Minute).UnixMilli() // expires at the 15:30 close
		m.ExpiryDatetime = utils.ISO8601(m.Expiry)
		m.Active = m.Expiry > nowMS // an expired contract no longer trades
		m.Asset, m.Contract, m.Linear, m.ContractSize = banexg.AssetFuture, true, true, lot
		m.Symbol = base + "/" + inrCode + ":" + inrCode + "-" + expiry.Format("060102")
		m.Type, m.Future = banexg.MarketLinear, true
		if it.Type != "FUT" {
			m.Type, m.Future, m.Option, m.Strike = banexg.MarketOption, false, true, it.Strike
			m.OptionType, m.Symbol = "call", m.Symbol+"-"+utils.FmtFloat(it.Strike)+"-C"
			if it.Type == "PE" {
				m.OptionType, m.Symbol = "put", m.Symbol[:len(m.Symbol)-1]+"P"
			}
		}
		m.Precision.Amount, m.Limits.Amount.Min = 1, 1 // amounts are lots; the lot size is ContractSize
	default:
		return nil
	}
	m.LowercaseID = strings.ToLower(m.ID)
	return m
}
