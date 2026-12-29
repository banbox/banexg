package banexg

import (
	"maps"
	"slices"
	"strings"

	"github.com/shopspring/decimal"
)

/****************************  Business Functions  *******************************/

func (e *Exchange) SafeCurrency(currId string) *Currency {
	if currId == "" {
		return &Currency{}
	}
	if e.CurrenciesById != nil {
		e.CurrByIdLock.Lock()
		curr, ok := e.CurrenciesById[currId]
		e.CurrByIdLock.Unlock()
		if ok {
			return curr
		}
	}
	code := currId
	if mapped, ok := e.CurrCodeMap[strings.ToUpper(currId)]; ok {
		code = mapped
	}
	return &Currency{
		ID:   currId,
		Code: code,
	}
}

func (e *Exchange) SafeCurrencyCode(currId string) string {
	return e.SafeCurrency(currId).Code
}

// A currency's precision is the number of decimals its amounts are kept with (PrecModeDecimalPlace). Callers
// persist it and compare it across processes (a bot and its hub), so it must not depend on market order or (in
// practice) on whether the process holds an API key. The rule:
//
//	the decimals of the venue's own currency list when it has the currency, else of the finest step the markets
//	state for it; never fewer than MinCurrencyDecimals and at most MaxCurrencyDecimals
//
// A scale already stored by a ledger stays in force: see Currency.LedgerDecimals.
const (
	MinCurrencyDecimals = 8
	MaxCurrencyDecimals = 18
)

// currencyDecimals is the number of decimals a precision value stands for, 0 when it says nothing.
func currencyDecimals(precision float64, mode int) int {
	if !(precision > 0) {
		return 0
	}
	res := 0
	switch mode {
	case PrecModeDecimalPlace:
		res = int(precision)
	case PrecModeTickSize:
		res = int(-decimal.NewFromFloat(precision).Exponent())
	}
	return min(res, MaxCurrencyDecimals)
}

// Decimals is the number of decimals Precision stands for, 0 when it says nothing.
func (c *Currency) Decimals() int {
	if c == nil {
		return 0
	}
	return currencyDecimals(c.Precision, c.PrecMode)
}

// LedgerDecimals is the number of decimals a ledger keeps amounts of this currency in. persisted is the scale the
// ledger already stores for the currency, negative when it has none. A stored scale stays in force: earlier
// releases derived it from market precisions, so it may be finer than Precision today (Bybit USDT 13, rounding it
// would lose money) or coarser. Only a ledger without one takes Decimals. Safe on a nil currency (not listed any
// more).
func (c *Currency) LedgerDecimals(persisted int) int {
	if persisted >= 0 && persisted <= MaxCurrencyDecimals {
		return persisted
	}
	return c.Decimals()
}

// setCurrencies builds the currency catalogue from the venue's currency list (may be nil) and the markets. The
// inputs can come from the process-wide cache and are not modified.
func (e *Exchange) setCurrencies(currencies CurrencyMap, markets MarketMap) {
	var currs = make([]*Currency, 0)
	var defCurrPrec, defCurrPrecMode = float64(8), PrecModeDecimalPlace
	ids := make(map[string]string) // venue currency id -> code
	add := func(curr Currency) {
		if curr.ID == "" {
			curr.ID = curr.Code
		}
		if old, ok := ids[curr.ID]; !ok || curr.Code < old {
			ids[curr.ID] = curr.Code
		}
		currs = append(currs, &curr)
	}
	for _, market := range markets {
		prec := market.Precision
		if prec == nil {
			prec = &Precision{}
		}
		if market.Base != "" {
			curr := Currency{
				ID:        market.BaseID,
				Code:      market.Base,
				Precision: prec.Base,
				PrecMode:  prec.ModeBase,
			}
			if curr.Precision == 0 {
				if prec.Amount > 0 {
					curr.Precision = prec.Amount
					curr.PrecMode = prec.ModeAmount
				} else {
					curr.Precision = defCurrPrec
					curr.PrecMode = defCurrPrecMode
				}
			}
			add(curr)
		}
		if market.Quote != "" {
			curr := Currency{
				ID:        market.QuoteID,
				Code:      market.Quote,
				Precision: prec.Quote,
				PrecMode:  prec.ModeQuote,
			}
			if curr.Precision == 0 {
				if prec.Price > 0 {
					curr.Precision = prec.Price
					curr.PrecMode = prec.ModePrice
				} else {
					curr.Precision = defCurrPrec
					curr.PrecMode = defCurrPrecMode
				}
			}
			add(curr)
		}
		// contracts may settle in neither side of the pair (BTC/USD:USDC): it is a currency of the venue too
		if market.Settle != "" && market.Settle != market.Base && market.Settle != market.Quote {
			add(Currency{ID: market.SettleID, Code: market.Settle, Precision: defCurrPrec, PrecMode: defCurrPrecMode})
		}
	}
	var highPrecs = make(map[string]*Currency)
	for _, curr := range currs {
		if old, ok := highPrecs[curr.Code]; !ok || finerCurrency(curr, old) {
			highPrecs[curr.Code] = curr
		}
	}
	e.CurrByCodeLock.Lock()
	currByCode := maps.Clone(e.CurrenciesByCode)
	e.CurrByCodeLock.Unlock()
	if currByCode == nil {
		currByCode = make(CurrencyMap, len(highPrecs))
	}
	for code, v := range highPrecs {
		if old, ok := currByCode[code]; ok {
			curr := *old
			curr.ID, curr.Precision, curr.PrecMode = v.ID, v.Precision, v.PrecMode
			v = &curr
		}
		currByCode[code] = v
	}
	// the venue's own list overrides what the markets suggest
	for code, v := range currencies {
		currByCode[code] = v
		ids[v.ID] = code
	}
	// money is never kept coarser than MinCurrencyDecimals
	for code, v := range currByCode {
		curr := *v
		curr.Precision, curr.PrecMode = float64(max(MinCurrencyDecimals, v.Decimals())), PrecModeDecimalPlace
		currByCode[code] = &curr
	}
	currById := make(CurrencyMap, len(currByCode))
	for _, code := range slices.Sorted(maps.Keys(currByCode)) {
		currById[currByCode[code].ID] = currByCode[code]
	}
	for id, code := range ids { // every id the markets use for a currency resolves to it
		if _, ok := currById[id]; !ok {
			currById[id] = currByCode[code]
		}
	}
	// 按固定顺序获取锁，防止死锁
	e.CurrByCodeLock.Lock()
	e.CurrByIdLock.Lock()
	e.CurrenciesByCode = currByCode
	e.CurrenciesById = currById
	e.CurrByIdLock.Unlock()
	e.CurrByCodeLock.Unlock()
}

// finerCurrency reports whether a describes a finer money step than b. Markets state precision either as a tick
// size or as a number of decimals, so both are compared as decimals; ties are broken on mode and id, which keeps
// the result independent of the order the markets are visited in.
func finerCurrency(a, b *Currency) bool {
	qa, qb := a.Decimals(), b.Decimals()
	if qa != qb {
		return qa > qb
	}
	if a.PrecMode != b.PrecMode {
		return a.PrecMode < b.PrecMode
	}
	return a.ID < b.ID
}

/*
**************************   Currency   **************************
 */
type CurrencyMap = map[string]*Currency

type Currency struct {
	ID        string
	Name      string
	Code      string
	Type      string
	NumericID int
	Precision float64
	PrecMode  int // 保留精度的模式：PrecModeDecimalPlace/PrecModeSignifDigits/PrecModeTickSize
	Active    bool
	Deposit   bool
	Withdraw  bool
	Networks  []*ChainNetwork
	Fee       float64
	Fees      map[string]float64
	Limits    CodeLimits
	Info      *Info
}

type ChainNetwork struct {
	ID        string
	Network   string
	Name      string
	Active    bool
	Fee       float64
	Precision float64
	Deposit   bool
	Withdraw  bool
	Limits    CodeLimits
	Info      *Info
}

type CodeLimits struct {
	Amount   LimitRange
	Withdraw LimitRange
	Deposit  LimitRange
}

func (l CodeLimits) ToString() string {
	return limitsString("a", l.Amount, "w", l.Withdraw, "d", l.Deposit)
}
