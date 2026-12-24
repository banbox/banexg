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
// persist it and compare it across processes (a bot and its hub), so it must not depend on market order, on which
// markets exist today or were loaded, or (in practice) on whether the process holds an API key. The rule:
//
//	MinCurrencyDecimals, or the decimals of the venue's own currency list when that is finer
//	(at most MaxCurrencyDecimals)
//
// Market precisions are order rules of one pair (price tick, amount step, quote step: Bybit declares up to 13
// decimals for USDT on some pairs) and are not used.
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
	codes := make(map[string]bool)
	ids := make(map[string]string) // venue currency id -> code
	codeID := make(map[string]string)
	add := func(code, id string) {
		if code == "" {
			return
		}
		codes[code] = true
		if id == "" {
			return
		}
		if old, ok := ids[id]; !ok || code < old {
			ids[id] = code
		}
		if old := codeID[code]; old == "" || id < old {
			codeID[code] = id
		}
	}
	for _, market := range markets {
		add(market.Base, market.BaseID)
		add(market.Quote, market.QuoteID)
		add(market.Settle, market.SettleID)
	}
	for code, curr := range currencies {
		add(code, curr.ID)
	}

	e.CurrByCodeLock.Lock()
	currByCode := maps.Clone(e.CurrenciesByCode)
	e.CurrByCodeLock.Unlock()
	if currByCode == nil {
		currByCode = make(CurrencyMap, len(codes))
	}
	for code := range codes {
		var curr Currency
		if src := currencies[code]; src != nil {
			curr = *src
		} else {
			if old := currByCode[code]; old != nil {
				curr = *old
			}
			curr.Code = code
			curr.ID = codeID[code]
		}
		if curr.ID == "" {
			curr.ID = code
		}
		num := MinCurrencyDecimals
		if src := currencies[code]; src != nil {
			num = max(num, currencyDecimals(src.Precision, src.PrecMode))
		}
		curr.Precision, curr.PrecMode = float64(num), PrecModeDecimalPlace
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
