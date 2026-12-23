package binance

import (
	"strconv"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/shopspring/decimal"
)

// Binance trades options in contracts of Market.ContractSize underlying units (DOGE 1000, XRP 100) and quotes
// every premium per contract. banexg states option quantities in base units and premiums per base unit like
// every other venue, so both are converted here, in each direction: quantity x unit, premium / unit. The quote
// turnover of fills and klines is unit free, and strikes and index prices are already per base unit.

// optUnit is the underlying quantity of one contract of an option market, 1 for every other market.
func optUnit(m *banexg.Market) float64 {
	if m != nil && m.Option && m.ContractSize > 0 {
		return m.ContractSize
	}
	return 1
}

// optQty converts an option's contracts to base units.
func optQty(contracts, unit float64) float64 {
	if unit == 1 {
		return contracts
	}
	return decimal.NewFromFloat(contracts).Mul(decimal.NewFromFloat(unit)).InexactFloat64()
}

// optDiv divides a per-contract premium to the premium per base unit, or a base quantity to contracts.
func optDiv(value, unit float64) float64 {
	if unit == 1 {
		return value
	}
	return decimal.NewFromFloat(value).Div(decimal.NewFromFloat(unit)).InexactFloat64()
}

// scaleOptionMarket turns the contract-based steps and limits of an option market into base units and base prices.
func scaleOptionMarket(m *banexg.Market) {
	unit := optUnit(m)
	if unit == 1 {
		return
	}
	if p := m.Precision; p != nil {
		p.Amount, p.ModeAmount = scaleStep(p.Amount, p.ModeAmount, unit, optQty)
		p.Price, p.ModePrice = scaleStep(p.Price, p.ModePrice, unit, optDiv)
	}
	for _, r := range []*banexg.LimitRange{&m.Limits.Amount, &m.Limits.Market} {
		r.Min, r.Max = optQty(r.Min, unit), optQty(r.Max, unit)
	}
	m.Limits.Price.Min, m.Limits.Price.Max = optDiv(m.Limits.Price.Min, unit), optDiv(m.Limits.Price.Max, unit)
}

// scaleStep scales a price or amount step; a count of decimal places becomes the tick it stands for.
func scaleStep(step float64, mode int, unit float64, scale func(float64, float64) float64) (float64, int) {
	if mode == banexg.PrecModeDecimalPlace {
		step = decimal.New(1, -int32(step)).InexactFloat64()
	} else if mode != banexg.PrecModeTickSize {
		return step, mode
	}
	return scale(step, unit), banexg.PrecModeTickSize
}

// scaleOptionOrder converts an order parsed from the option endpoints and fills Cost, the premium in quote currency.
func (e *Binance) scaleOptionOrder(od *banexg.Order, m *banexg.Market) *banexg.Order {
	unit := optUnit(m)
	od.Amount, od.Filled, od.Remaining = optQty(od.Amount, unit), optQty(od.Filled, unit), optQty(od.Remaining, unit)
	od.Price, od.Average = optDiv(od.Price, unit), optDiv(od.Average, unit)
	od.TriggerPrice = optDiv(od.TriggerPrice, unit)
	od.Cost = banexg.FillCost(m, od.Filled, od.Average)
	return od
}

func (e *Binance) parseOptionOrder(mapSymbol func(string) string, rsp *banexg.HttpRes) (*banexg.Order, *errs.Error) {
	od, err := parseOrder[*OptionOrder](mapSymbol, rsp)
	if err != nil {
		return nil, err
	}
	return e.scaleOptionOrderBySymbol(od), nil
}

func (e *Binance) parseOptionOrders(mapSymbol func(string) string, rsp *banexg.HttpRes) ([]*banexg.Order, *errs.Error) {
	ods, err := parseOrders[*OptionOrder](mapSymbol, rsp)
	for _, od := range ods {
		e.scaleOptionOrderBySymbol(od)
	}
	return ods, err
}

func (e *Binance) scaleOptionOrderBySymbol(od *banexg.Order) *banexg.Order {
	market, _ := e.GetMarket(od.Symbol)
	return e.scaleOptionOrder(od, market)
}

// scaleOptionKlines converts option klines in place; Quote is the premium turnover and stays.
func scaleOptionKlines(m *banexg.Market, klines ...*banexg.Kline) {
	unit := optUnit(m)
	if unit == 1 {
		return
	}
	for _, k := range klines {
		k.Open, k.High, k.Low, k.Close = optDiv(k.Open, unit), optDiv(k.High, unit), optDiv(k.Low, unit), optDiv(k.Close, unit)
		k.Volume, k.BuyVolume = optQty(k.Volume, unit), optQty(k.BuyVolume, unit)
	}
}

// scaleOptionBookSide rewrites the [[price, size], ...] text of a depth message into base prices and quantities.
func scaleOptionBookSide(text string, unit float64) (string, error) {
	var levels [][]string
	if err := utils.UnmarshalString(text, &levels, utils.JsonNumStr); err != nil {
		return "", err
	}
	for _, lvl := range levels {
		if len(lvl) < 2 {
			continue
		}
		price, err := strconv.ParseFloat(lvl[0], 64)
		if err != nil {
			return "", err
		}
		size, err := strconv.ParseFloat(lvl[1], 64)
		if err != nil {
			return "", err
		}
		lvl[0], lvl[1] = utils.FmtFloat(optDiv(price, unit)), utils.FmtFloat(optQty(size, unit))
	}
	return utils.MarshalString(levels)
}
