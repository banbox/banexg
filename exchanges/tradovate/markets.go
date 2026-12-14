package tradovate

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const (
	maturityChunk = 40  // products per contractMaturity/ldeps call
	contractChunk = 100 // maturities per contract/ldeps call
)

// fetchMarkets loads the futures catalog: products, their maturities and the listed contracts. It needs a login
// (the contract library is not public). Products of other types (options, spreads, perpetuals, stocks) are skipped.
func (e *Tradovate) fetchMarkets(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
	if !slices.Contains(marketTypes, banexg.MarketLinear) {
		return banexg.MarketMap{}, nil
	}
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	var prods []Product
	var exgs []Exchange
	var curs []Currency
	for _, c := range []struct {
		method string
		out    interface{}
	}{{MethodProductList, &prods}, {MethodExchangeList, &exgs}, {MethodCurrencyList, &curs}} {
		if err = a.call(c.method, nil, c.out); err != nil {
			return nil, err
		}
	}
	want := e.products()
	var use []Product
	for _, p := range prods {
		if p.ProductType != "Futures" || len(want) > 0 && !slices.Contains(want, strings.ToUpper(p.Name)) {
			continue
		}
		use = append(use, p)
	}
	byProd := make(map[int64]*Product, len(use))
	prodIDs := make([]int64, len(use))
	for i := range use {
		byProd[use[i].ID], prodIDs[i] = &use[i], use[i].ID
	}
	var mats []Maturity
	for _, part := range chunk(prodIDs, maturityChunk) {
		var rows []Maturity
		if err = a.call(MethodMaturityLDeps, map[string]interface{}{"masterids": ids(part)}, &rows); err != nil {
			return nil, err
		}
		mats = append(mats, rows...)
	}
	byMat := make(map[int64]*Maturity, len(mats))
	matIDs := make([]int64, len(mats))
	for i := range mats {
		byMat[mats[i].ID], matIDs[i] = &mats[i], mats[i].ID
	}
	exgByID := make(map[int64]Exchange, len(exgs))
	for _, x := range exgs {
		exgByID[x.ID] = x
	}
	e.lock.Lock()
	for _, c := range curs {
		e.curs[c.ID] = strings.ToUpper(c.Name)
	}
	curOf := maps.Clone(e.curs)
	e.lock.Unlock()
	res := banexg.MarketMap{}
	for _, part := range chunk(matIDs, contractChunk) {
		var rows []Contract
		if err = a.call(MethodContractLDeps, map[string]interface{}{"masterids": ids(part)}, &rows); err != nil {
			return nil, err
		}
		for i := range rows {
			c := &rows[i]
			mat := byMat[c.ContractMaturityID]
			if mat == nil || byProd[mat.ProductID] == nil {
				continue
			}
			p := byProd[mat.ProductID]
			if m := buildMarket(c, mat, p, exgByID[p.ExchangeID], curOf[p.CurrencyID], e.MilliSeconds()); m != nil {
				res[m.Symbol] = m
			}
		}
	}
	e.lock.Lock()
	e.byCid = nil
	e.lock.Unlock()
	return res, nil
}

// futureSymbol is the standard symbol of a contract: the product code and the contract month as YYMM ("ES2612").
func futureSymbol(product string, month int, expiry int64) string {
	yymm := month % 10000 // YYYYMM
	if month < 100000 && expiry > 0 {
		t := time.UnixMilli(expiry).UTC()
		yymm = t.Year()%100*100 + int(t.Month())
	}
	return fmt.Sprintf("%s%04d", strings.ToUpper(product), yymm)
}

// buildMarket maps a contract. Amounts are whole contracts, ContractSize is the value of one price point in the
// settlement currency (valuePerPoint), the price step is the product tick size.
func buildMarket(c *Contract, mat *Maturity, p *Product, x Exchange, ccy string, nowMS int64) *banexg.Market {
	if p == nil || p.TickSize <= 0 {
		return nil
	}
	if ccy == "" {
		ccy = "USD"
	}
	expiry := ts(mat.ExpirationDate)
	mic := x.MicCode
	if mic == "" {
		mic = banexg.FutureExchangeOf(x.Name).MIC
	}
	sym := futureSymbol(p.Name, mat.ExpirationMonth, expiry)
	active := (p.Status == "ReadyToTrade" || p.Status == "Verified") && (expiry == 0 || expiry > nowMS)
	mk := &banexg.Market{
		ID:           c.Name,
		LowercaseID:  strings.ToLower(c.Name),
		Symbol:       sym,
		Base:         strings.ToUpper(p.Name),
		Quote:        ccy,
		Settle:       ccy,
		BaseID:       p.Name,
		QuoteID:      ccy,
		SettleID:     ccy,
		ExgReal:      mic,
		Type:         banexg.MarketLinear,
		Asset:        banexg.AssetFuture,
		Future:       true,
		Contract:     true,
		Linear:       true,
		Active:       active,
		ContractSize: p.ValuePerPoint,
		Underlying:   p.Name,
		Names:        banexg.NamesOf(banexg.LangEn, p.Description),
		Product:      p.Name, // the exchange's product code
		Expiry:       expiry,
		TimeZone:     banexg.FutureExchangeOf(mic).TimeZone,
		FeeSide:      "quote",
		Precision: &banexg.Precision{Amount: 1, Price: p.TickSize, Base: 1, Quote: p.TickSize,
			ModeAmount: banexg.PrecModeTickSize, ModePrice: banexg.PrecModeTickSize,
			ModeBase: banexg.PrecModeTickSize, ModeQuote: banexg.PrecModeTickSize},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: 1},
			Leverage: banexg.LimitRange{},
		},
		Info: banexg.InfoOf(map[string]interface{}{"id": c.ID, "name": c.Name, "productId": p.ID, "product": p.Name,
			"description": p.Description, "maturityId": mat.ID, "expirationMonth": mat.ExpirationMonth,
			"expirationDate": mat.ExpirationDate, "isFront": mat.IsFront, "exchange": x.Name,
			"valuePerPoint": p.ValuePerPoint, "tickSize": p.TickSize, "productStatus": p.Status}),
	}
	if mat.ExpirationMonth >= 100000 { // YYYYMM
		mk.Futures = &banexg.FutureSpec{DeliveryMonth: mat.ExpirationMonth}
	}
	if expiry > 0 {
		mk.ExpiryDatetime = time.UnixMilli(expiry).UTC().Format(time.RFC3339)
	}
	return mk
}

// MapMarket maps a Tradovate contract name ("ESZ6") or a standard symbol ("ES2612") to its market.
func (e *Tradovate) MapMarket(rawID string, year int) (*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	if m := e.MarketByID(strings.ToUpper(rawID), banexg.MarketLinear); m != nil {
		return m, nil
	}
	if m, ok := e.GetMarketBy(rawID); ok {
		return m, nil
	}
	return nil, errs.NewMsg(errs.CodeSymbolInvalid, "unknown contract %q", rawID)
}

// FetchContracts lists the listed contracts of a product ("ES"), ascending by expiry.
func (e *Tradovate) FetchContracts(product string, params map[string]interface{}) ([]*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var res []*banexg.Market
	for _, m := range e.GetMarkets() {
		if m.Active && strings.EqualFold(m.Base, product) {
			res = append(res, m)
		}
	}
	if len(res) == 0 {
		return nil, errs.NewMsg(errs.CodeSymbolInvalid, "no listed contract of product %q", product)
	}
	slices.SortFunc(res, func(a, b *banexg.Market) int { return int(a.Expiry - b.Expiry) })
	return res, nil
}

// FetchMainContract returns the dominant contract of a product: of the two nearest contracts the one with the
// higher open interest (volume breaks ties), read from live quotes; the front contract when no quotes arrive
// (no market data subscription, closed market).
func (e *Tradovate) FetchMainContract(product string, params map[string]interface{}) (*banexg.Market, *errs.Error) {
	list, err := e.FetchContracts(product, params)
	if err != nil {
		return nil, err
	}
	front := list[0]
	if len(list) < 2 {
		return front, nil
	}
	a, err := e.acctOf(params)
	if err != nil {
		return nil, err
	}
	quotes, err := a.getQuotes(list[:2])
	if err != nil {
		return front, nil
	}
	best, bestOI := front, -1.0
	for i, m := range list[:2] {
		q := quotes[contractID(m)]
		if q == nil {
			return front, nil
		}
		oi := q.entries["OpenInterest"].Size
		if i == 1 && oi <= bestOI && !(oi == bestOI && q.entries["TotalTradeVolume"].Size > quotes[contractID(front)].entries["TotalTradeVolume"].Size) {
			continue
		}
		best, bestOI = m, oi
	}
	return best, nil
}
