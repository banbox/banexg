package banexg

import (
	"math"
	"strings"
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

func (e *Exchange) setCurrencies(currencies CurrencyMap, markets MarketMap) {
	var currByCode CurrencyMap
	var currById CurrencyMap
	if currencies == nil {
		var currs = make([]*Currency, 0)
		var defCurrPrec, defCurrPrecMode = float64(8), PrecModeDecimalPlace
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
				if curr.ID == "" {
					curr.ID = market.Base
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
				currs = append(currs, &curr)
			}
			if market.Quote != "" {
				curr := Currency{
					ID:        market.QuoteID,
					Code:      market.Quote,
					Precision: prec.Quote,
					PrecMode:  prec.ModeQuote,
				}
				if curr.ID == "" {
					curr.ID = market.Quote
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
				currs = append(currs, &curr)
			}
			// contracts may settle in neither side of the pair (BTC/USD:USDC): it is a currency of the venue too
			if market.Settle != "" && market.Settle != market.Base && market.Settle != market.Quote {
				curr := Currency{ID: market.SettleID, Code: market.Settle, Precision: defCurrPrec, PrecMode: defCurrPrecMode}
				if curr.ID == "" {
					curr.ID = market.Settle
				}
				currs = append(currs, &curr)
			}
		}
		var highPrecs = make(map[string]*Currency)
		for _, curr := range currs {
			if old, ok := highPrecs[curr.Code]; !ok || finerCurrency(curr, old) {
				highPrecs[curr.Code] = curr
			}
		}
		// 先复制现有的 CurrenciesByCode
		e.CurrByCodeLock.Lock()
		currByCode = make(CurrencyMap, len(e.CurrenciesByCode)+len(highPrecs))
		for k, v := range e.CurrenciesByCode {
			currByCode[k] = v
		}
		e.CurrByCodeLock.Unlock()
		for _, v := range highPrecs {
			if old, ok := currByCode[v.Code]; ok {
				old.ID = v.ID
				old.Precision = v.Precision
				old.PrecMode = v.PrecMode
			} else {
				currByCode[v.Code] = v
			}
		}
	} else {
		currByCode = currencies
	}
	currById = make(CurrencyMap, len(currByCode))
	for _, v := range currByCode {
		currById[v.ID] = v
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
// size or as a number of decimals, so both are compared as steps; ties are broken on mode and id, which keeps
// the result independent of the order the markets are visited in.
func finerCurrency(a, b *Currency) bool {
	qa, qb := precisionStep(a), precisionStep(b)
	if qa != qb {
		return qa < qb
	}
	if a.PrecMode != b.PrecMode {
		return a.PrecMode < b.PrecMode
	}
	return a.ID < b.ID
}

func precisionStep(c *Currency) float64 {
	if c.PrecMode == PrecModeTickSize {
		return c.Precision
	}
	return math.Pow(10, -c.Precision)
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
