package databento

import (
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// fetchMarkets loads the outright futures of the Products option from the definition schema.
func (e *Databento) fetchMarkets(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
	res := banexg.MarketMap{}
	if !slices.Contains(marketTypes, banexg.MarketLinear) {
		return res, nil
	}
	if len(e.products) == 0 {
		return nil, errs.NewMsg(errs.CodeParamRequired, "databento LoadMarkets needs the %s option, e.g. [\"ES\",\"NQ\"]", banexg.OptProducts)
	}
	mars, err := e.fetchDefinitions("FetchMarkets", e.products, params)
	if err != nil {
		return nil, err
	}
	for _, m := range mars {
		res[m.Symbol] = m
	}
	return res, nil
}

// fetchDefinitions reads the last days of the definition schema of the products' parent symbols (ES.FUT) and keeps
// the latest record of each outright future. Spreads, options and other classes are skipped.
func (e *Databento) fetchDefinitions(caller string, products []string, params map[string]interface{}) ([]*banexg.Market, *errs.Error) {
	args := utils.SafeParams(params)
	dataset := e.dataset(args)
	dataStart, end, err := e.availRange("definition", banexg.AccParams(args, banexg.ParamFeed, dataset))
	if err != nil {
		return nil, err
	}
	start := max(end-defDefDays*dayMS, dataStart)
	latest := map[string]*defRec{}
	infos := map[string]*banexg.Info{}
	for part := range slices.Chunk(products, symbolsMax) {
		parents := make([]string, len(part))
		for i, p := range part {
			parents[i] = p + ".FUT"
		}
		content, err := e.call(caller, MethodGetRange, args, "dataset", dataset, "schema", "definition", "encoding", "json",
			"stype_in", "parent", "stype_out", "instrument_id", "symbols", strings.Join(parents, ","),
			"start", ms2ns(start), "end", ms2ns(end))
		if err != nil {
			return nil, err
		}
		rows, rawInfos, err := utils.DecodeRows[defRec](splitLines(content))
		if err != nil {
			return nil, err
		}
		for i, r := range rows { // records are ordered by time: later definitions replace earlier ones
			id := string(r.Hd.InstrumentID)
			latest[id], infos[id] = r, rawInfos[i]
		}
	}
	now := e.MilliSeconds()
	var res []*banexg.Market
	for id, r := range latest {
		if m := buildMarket(r, infos[id], now); m != nil {
			res = append(res, m)
		}
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].Expiry != res[j].Expiry {
			return res[i].Expiry < res[j].Expiry
		}
		return res[i].Symbol < res[j].Symbol
	})
	return res, nil
}

// buildMarket maps a definition record of an outright future (nil for other instruments or unusable records).
// Amounts are whole contracts; ContractSize is the value of one price point in the contract currency
// (min_price_increment_amount / min_price_increment, e.g. 12.5 / 0.25 = 50 for ES); Precision.Price is the tick.
func buildMarket(r *defRec, info *banexg.Info, nowMS int64) *banexg.Market {
	tick, ok := px(r.MinPriceIncrement)
	if string(r.InstrumentClass) != classFuture || !ok || tick <= 0 || r.Asset == "" {
		return nil
	}
	product := strings.ToUpper(string(r.Asset))
	expiry := tsMS(r.Expiration)
	year, month := int(r.MaturityYear), int(r.MaturityMonth)
	if (year == 0 || month == 0) && expiry > 0 {
		t := time.UnixMilli(expiry).UTC()
		year, month = t.Year(), int(t.Month())
	}
	sym := string(r.RawSymbol)
	if year > 0 && month > 0 {
		sym = stdSymbol(product, year, month)
	}
	// the ratio of the two integers is exact where the quotient of the floats (12.5/0.00005) is not
	pointValue := 0.0
	if amt, tk := i64(r.MinPriceIncrementAmt), i64(r.MinPriceIncrement); amt > 0 && amt != math.MaxInt64 {
		pointValue = float64(amt) / float64(tk)
	} else if q, ok := px(r.UnitOfMeasureQty); ok {
		pointValue = q
	}
	ccy := strings.ToUpper(string(r.Currency))
	if ccy == "" {
		ccy = "USD"
	}
	mic := string(r.Exchange)
	if raw := info.Map(); raw != nil {
		merged := make(map[string]interface{}, len(raw)+1)
		for k, v := range raw {
			merged[k] = v
		}
		merged["instrumentId"] = string(r.Hd.InstrumentID)
		info = banexg.InfoOf(merged)
	}
	m := &banexg.Market{
		ID:           string(r.RawSymbol),
		LowercaseID:  strings.ToLower(string(r.RawSymbol)),
		Symbol:       sym,
		Base:         product,
		Quote:        ccy,
		Settle:       ccy,
		BaseID:       product,
		QuoteID:      ccy,
		SettleID:     ccy,
		ExgReal:      mic,
		Type:         banexg.MarketLinear,
		Asset:        banexg.AssetFuture,
		Future:       true,
		Contract:     true,
		Linear:       true,
		Active:       (expiry == 0 || expiry > nowMS) && string(r.SecurityUpdateAction) != "D",
		ContractSize: pointValue,
		Underlying:   string(r.Asset), // futures: the same as Product
		Product:      string(r.Asset), // the exchange's product code as the definition spells it
		Expiry:       expiry,
		TimeZone:     banexg.FutureExchangeOf(mic).TimeZone,
		FeeSide:      "quote",
		Precision: &banexg.Precision{Amount: 1, Price: tick, Base: 1, Quote: tick,
			ModeAmount: banexg.PrecModeTickSize, ModePrice: banexg.PrecModeTickSize,
			ModeBase: banexg.PrecModeTickSize, ModeQuote: banexg.PrecModeTickSize},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: 1},
			Leverage: banexg.LimitRange{},
		},
		Info: info,
	}
	if lot := int64(r.MinLotSize); lot > 1 && lot != undefQty { // the minimum order quantity in contracts; unset reads 0 or the DBN null
		m.Limits.Amount.Min = float64(lot)
	}
	if r.MaturityYear > 0 && r.MaturityMonth > 0 {
		m.Futures = &banexg.FutureSpec{DeliveryMonth: int(r.MaturityYear)*100 + int(r.MaturityMonth)}
	}
	if hi, ok := px(r.HighLimitPrice); ok && hi > 0 {
		m.Limits.Price.Max = hi
	}
	if lo, ok := px(r.LowLimitPrice); ok && lo > 0 {
		m.Limits.Price.Min = lo
	}
	if m.Limits.Price.Max > 0 || m.Limits.Price.Min > 0 { // the definition carries the day's limit prices
		m.Rules = &banexg.TradeRules{PriceLimit: banexg.TriYes}
	}
	if expiry > 0 {
		m.ExpiryDatetime = time.UnixMilli(expiry).UTC().Format(time.RFC3339)
	}
	return m
}

// FetchContracts lists the listed contracts of a product ("ES"), ascending by expiry, from the latest definitions
// (it does not need LoadMarkets or the Products option).
func (e *Databento) FetchContracts(product string, params map[string]interface{}) ([]*banexg.Market, *errs.Error) {
	product = strings.ToUpper(product)
	mars, err := e.fetchDefinitions("FetchContracts", []string{product}, params)
	if err != nil {
		return nil, err
	}
	res := slices.DeleteFunc(mars, func(m *banexg.Market) bool { return !m.Active || m.Base != product })
	if len(res) == 0 {
		return nil, errs.NewMsg(errs.CodeSymbolInvalid, "no listed contract of product %q", product)
	}
	return res, nil
}

// FetchMainContract returns the dominant contract of a product: the one the continuous symbol PRODUCT.v.0
// (params[ParamRule]: RuleVolume by default, RuleOpenInterest, RuleCalendar) resolved to on the last day of data.
func (e *Databento) FetchMainContract(product string, params map[string]interface{}) (*banexg.Market, *errs.Error) {
	product = strings.ToUpper(product)
	contracts, err := e.FetchContracts(product, params)
	if err != nil {
		return nil, err
	}
	args := utils.SafeParams(params)
	rule := utils.PopMapVal(args, ParamRule, RuleVolume)
	dataset := e.dataset(args)
	_, end, err := e.availRange("definition", banexg.AccParams(args, banexg.ParamFeed, dataset))
	if err != nil {
		return nil, err
	}
	sym := product + "." + rule + ".0"
	content, err := e.call("FetchMainContract", MethodResolve, args, "dataset", dataset, "symbols", sym, "stype_in", "continuous",
		"stype_out", "instrument_id", "start_date", dateStr(end-defDefDays*dayMS), "end_date", dateStr(end))
	if err != nil {
		return nil, err
	}
	var rsp resolveRsp
	if err = utils.UnmarshalTo([]byte(content), &rsp); err != nil {
		return nil, err
	}
	ivs := rsp.Result[sym]
	if len(ivs) == 0 {
		return nil, errs.NewMsg(errs.CodeSymbolInvalid, "databento could not resolve %s", sym)
	}
	id := string(ivs[len(ivs)-1].S)
	for _, m := range contracts {
		if m.Info != nil && m.Info.Map()["instrumentId"] == id {
			return m, nil
		}
	}
	return nil, errs.NewMsg(errs.CodeSymbolInvalid, "%s resolved to instrument %s, which is not a listed %s contract", sym, id, product)
}

// FetchSettlements returns the daily settlement price and open interest of a futures symbol (raw, standard or
// continuous) from the statistics schema, ascending by trading day (Time is the session date at 00:00 UTC, the
// source has date precision only). Without since the latest `limit` trading days (default 30) are returned.
// Several records may share a session date: the last one wins; a deleted statistic is dropped. A day with neither
// value is omitted; Price or OpenInterest is 0 when the day lacks that statistic (Databento publishes open interest
// and cleared volume the next UTC day). Statistics are filtered on arrival time (ts_recv).
func (e *Databento) FetchSettlements(symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.Settlement, *errs.Error) {
	args := utils.SafeParams(params)
	until := utils.PopMapVal(args, banexg.ParamUntil, int64(0))
	dataset := e.dataset(args)
	stype, symbols := e.querySyms(symbol)
	dataStart, end, err := e.availRange("statistics", banexg.AccParams(args, banexg.ParamFeed, dataset))
	if err != nil {
		return nil, err
	}
	if until > 0 && until+1 < end {
		end = until + 1
	}
	fetch := func(start int64) ([]*banexg.Settlement, *errs.Error) {
		recs, err := fetchRows[statRec](e, "FetchSettlements", dataset, "statistics", stype, symbols, start, end, 0, args)
		if err != nil {
			return nil, err
		}
		return foldSettlements(symbol, recs), nil
	}
	var res []*banexg.Settlement
	if since > 0 {
		start := max(since, dataStart)
		if start >= end {
			return nil, nil
		}
		if res, err = fetch(start); err != nil {
			return nil, err
		}
		day := since - since%dayMS
		res = res[sort.Search(len(res), func(i int) bool { return res[i].Time >= day }):]
		if limit > 0 && len(res) > limit {
			res = res[:limit]
		}
		return res, nil
	}
	if limit <= 0 {
		limit = defSettles
	}
	if res, err = backfill(dataStart, end, int64(limit)*dayMS*3/2+3*dayMS, limit, fetch); err != nil {
		return nil, err
	}
	if len(res) > limit {
		res = res[len(res)-limit:]
	}
	return res, nil
}

// foldSettlements joins the settlement price (stat 3) and open interest (stat 9) records by session date.
func foldSettlements(symbol string, recs []*statRec) []*banexg.Settlement {
	days := map[int64]*banexg.Settlement{}
	for _, r := range recs {
		typ := int(r.StatType)
		if typ != statSettlement && typ != statOpenInt {
			continue
		}
		t := tsMS(r.TsRef)
		if t <= 0 {
			continue
		}
		d := days[t]
		if d == nil {
			d = &banexg.Settlement{Symbol: symbol, Time: t}
			days[t] = d
		}
		del := int(r.UpdateAction) == 2
		if typ == statSettlement {
			d.Price = 0
			if v, ok := px(r.Price); ok && !del {
				d.Price = v
			}
		} else {
			d.OpenInterest = 0
			if v, ok := qty(r.Quantity); ok && !del {
				d.OpenInterest = v
			}
		}
	}
	res := make([]*banexg.Settlement, 0, len(days))
	for _, d := range days {
		if d.Price != 0 || d.OpenInterest != 0 {
			res = append(res, d)
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Time < res[j].Time })
	return res
}
