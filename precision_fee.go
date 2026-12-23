package banexg

import (
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

func (e *Exchange) SetFees(fees map[string]map[string]float64) {
	if len(fees) == 0 {
		return
	}
	if e.Fees == nil {
		e.Fees = &ExgFee{}
	}
	for market, feeMap := range fees {
		var target *TradeFee
		if market == "linear" {
			if e.Fees.Linear == nil {
				e.Fees.Linear = &TradeFee{}
			}
			target = e.Fees.Linear
		} else if market == "inverse" {
			if e.Fees.Inverse == nil {
				e.Fees.Inverse = &TradeFee{}
			}
			target = e.Fees.Inverse
		} else if market == "option" {
			if e.Fees.Option == nil {
				e.Fees.Option = &TradeFee{}
			}
			target = e.Fees.Option
		} else {
			if e.Fees.Main == nil {
				e.Fees.Main = &TradeFee{}
			}
			target = e.Fees.Main
		}
		for field, rate := range feeMap {
			field = strings.ToLower(field)
			if field == "taker" {
				target.Taker = rate
			} else if field == "maker" {
				target.Maker = rate
			} else {
				log.Warn("unknown fee Field, expect: maker/taker", zap.String("val", field))
			}
		}
	}
}

func (e *Exchange) CalculateFee(symbol, odType, side string, amount float64, price float64, isMaker bool,
	params map[string]interface{}) (*Fee, *errs.Error) {
	if odType == OdTypeMarket && isMaker {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "maker only is invalid for market order")
	}
	market, err := e.GetMarket(symbol)
	if err != nil {
		return nil, errs.NewFull(errs.CodeParamInvalid, err, "get market fail")
	}
	feeSide := market.FeeSide
	if feeSide == "" {
		if fee := e.Fees.of(market); fee != nil {
			feeSide = fee.FeeSide
		}
		if feeSide == "" {
			feeSide = "quote"
		}
	}
	useQuote := false
	if feeSide == "get" {
		useQuote = side == OdSideSell
	} else if feeSide == "give" {
		useQuote = side == OdSideBuy
	} else {
		useQuote = feeSide == "quote"
	}
	amountDc := decimal.NewFromFloat(amount)
	cost := amountDc
	priceDc := decimal.NewFromFloat(price)
	costQuote := amountDc.Mul(priceDc)
	currency := ""
	if useQuote {
		cost = costQuote
		currency = market.Quote
	} else {
		currency = market.Base
	}
	if !market.Spot {
		currency = market.Settle
	}
	if e.CalcFee != nil {
		return e.CalcFee(market, currency, isMaker, amountDc, priceDc, params)
	}
	feeRate := 0.0
	if isMaker {
		feeRate = market.Maker
	} else {
		feeRate = market.Taker
	}
	cost = cost.Mul(decimal.NewFromFloat(feeRate))
	costQuote = costQuote.Mul(decimal.NewFromFloat(feeRate))
	costVal, _ := cost.Float64()
	costQuoteVal, _ := costQuote.Float64()
	return &Fee{
		isMaker, currency, costVal, costQuoteVal, feeRate,
	}, nil
}

// of returns the fee schedule of a market, nil when none is configured.
func (f *ExgFee) of(m *Market) *TradeFee {
	switch {
	case f == nil:
		return nil
	case m.Option:
		return f.Option
	case m.Spot || m.Margin:
		return f.Main
	case m.Linear:
		return f.Linear
	case m.Inverse:
		return f.Inverse
	}
	return nil
}

/*
PriceOnePip
Get's the "1 pip" value for this pair.

	Used in PriceFilter to calculate the 1pip movements.
*/
func (e *Exchange) PriceOnePip(symbol string) (float64, *errs.Error) {
	market, err := e.GetMarket(symbol)
	if err != nil {
		return 0, err
	}
	prec := market.Precision.Price
	if market.Precision.ModePrice == PrecModeTickSize {
		return prec, nil
	}
	return 1 / math.Pow(10.0, prec), nil
}

func (e *Exchange) PrecAmount(m *Market, amount float64) (float64, *errs.Error) {
	return precWith(amount, m.Precision.Amount, m.Precision.ModeAmount, false)
}

func precWith(value, prec float64, mode int, round bool) (float64, *errs.Error) {
	text, err := utils.PrecFloat64Str(value, prec, round, mode)
	if err != nil {
		return 0, errs.New(errs.CodePrecDecFail, err)
	}
	res, err2 := strconv.ParseFloat(text, 64)
	if err2 != nil {
		return 0, errs.New(errs.CodePrecDecFail, err2)
	}
	return res, nil
}

// PrecPrice rounds price to the market's price step: the band of Market.Ticks the price falls in, else Precision.
func (e *Exchange) PrecPrice(m *Market, price float64) (float64, *errs.Error) {
	if len(m.Ticks) > 0 {
		return precWith(price, m.TickAt(price), PrecModeTickSize, true)
	}
	return precWith(price, m.Precision.Price, m.Precision.ModePrice, true)
}

func (e *Exchange) PrecCost(m *Market, cost float64) (float64, *errs.Error) {
	return precWith(cost, m.Precision.Price, m.Precision.ModePrice, false)
}

func (e *Exchange) PrecFee(m *Market, fee float64) (float64, *errs.Error) {
	return precWith(fee, m.Precision.Price, m.Precision.ModePrice, true)
}

type ExgFee struct {
	Main    *TradeFee //默认
	Linear  *TradeFee //U本位合约
	Inverse *TradeFee // 币本位合约
	Option  *TradeFee
}

type TradeFee struct {
	FeeSide    string
	TierBased  bool
	Percentage bool
	Taker      float64
	Maker      float64
	Tiers      *FeeTiers
}

type FeeTiers struct {
	Taker []*FeeTierItem
	Maker []*FeeTierItem
}

type FeeTierItem struct {
	Amount float64
	Rate   float64
}

// faceValued reports an inverse future or swap: its amounts count contracts whose ContractSize is a face value in the
// quote currency. Options are never face valued, coin-settled ones included: their amounts are base units.
func faceValued(m *Market) bool {
	return m != nil && m.Inverse && !m.Option
}

// SizeMul converts contracts to base units: the contract size for contract markets and lot-quoted instruments
// (Asset set, e.g. an IG CFD whose amounts are contracts of ContractSize underlying units), 1 otherwise (inverse
// futures and swaps keep counting contracts, their ContractSize is a quote-currency face value, see FillCost).
func SizeMul(m *Market) float64 {
	if m != nil && (m.Contract || m.Asset != "") && !faceValued(m) && m.ContractSize > 0 {
		return m.ContractSize
	}
	return 1
}

// FillCost is the Cost of a fill of amount at price: amount x price (for an option the premium), or for an inverse
// future or swap (amount counts contracts) the quote-currency face value amount x ContractSize, which does not
// depend on the price.
func FillCost(m *Market, amount, price float64) float64 {
	if faceValued(m) && m.ContractSize > 0 {
		return amount * m.ContractSize
	}
	return amount * price
}

// EstBaseVolume estimates the base volume of an inverse bar from its quote turnover (the face value), for venues
// that serve no coin volume: quote / the typical price (high+low+close)/3.
func EstBaseVolume(quote, high, low, close float64) float64 {
	if price := (high + low + close) / 3; price > 0 {
		return quote / price
	}
	return 0
}
