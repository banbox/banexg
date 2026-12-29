package banexg

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

/*
**************************   Business Types   **************************
 */

// BaseLvgBracket holds leverage tier information shared across exchanges.
type BaseLvgBracket struct {
	Bracket          int     `json:"bracket"`          // tier level
	InitialLeverage  int     `json:"initialLeverage"`  // max initial leverage for this tier
	MaintMarginRatio float64 `json:"maintMarginRatio"` // maintenance margin ratio
	Cum              float64 `json:"cum"`              // cumulative maintenance margin
}

// LvgBracket is a normalized leverage bracket with floor/capacity.
type LvgBracket struct {
	BaseLvgBracket
	Capacity float64
	Floor    float64
}

// SymbolLvgBrackets holds all leverage brackets for a symbol or family.
type SymbolLvgBrackets struct {
	Symbol       string  `json:"symbol"`
	NotionalCoef float64 `json:"notionalCoef"`
	Brackets     []*LvgBracket
}

// BracketAt returns the tier covering notional: the last one whose floor it reaches, the lower one on a shared
// boundary. nil below the first floor or without tiers (s may be nil).
func (s *SymbolLvgBrackets) BracketAt(notional float64) *LvgBracket {
	var res *LvgBracket
	if s != nil {
		for _, row := range s.Brackets {
			if notional < row.Floor {
				break
			}
			res = row
			if row.Capacity > 0 && notional <= row.Capacity {
				break
			}
		}
	}
	return res
}

// MaintMargin is rate * cost - cum of the tier covering cost (s may be nil).
func (s *SymbolLvgBrackets) MaintMargin(cost float64) (float64, *errs.Error) {
	if s == nil || len(s.Brackets) == 0 {
		return 0, errs.NewMsg(errs.CodeDataNotFound, "leverage bracket not found")
	}
	if row := s.BracketAt(cost); row != nil {
		if res := row.MaintMarginRatio*cost - row.Cum; res >= 0 {
			return res, nil
		}
	}
	return 0, errs.NewMsg(errs.CodeParamInvalid, "cost invalid")
}

// LeverageTiers is the embeddable cache of an adapter's leverage tiers; the key (symbol, market id, family) is the
// adapter's choice.
type LeverageTiers struct {
	LeverageBrackets     map[string]*SymbolLvgBrackets
	LeverageBracketsLock sync.Mutex
}

// CachedBrackets returns the tiers of key, nil when not loaded.
func (t *LeverageTiers) CachedBrackets(key string) *SymbolLvgBrackets {
	t.LeverageBracketsLock.Lock()
	defer t.LeverageBracketsLock.Unlock()
	return t.LeverageBrackets[key]
}

// HasBrackets reports whether any tiers are cached.
func (t *LeverageTiers) HasBrackets() bool {
	t.LeverageBracketsLock.Lock()
	defer t.LeverageBracketsLock.Unlock()
	return len(t.LeverageBrackets) > 0
}

// MergeBrackets adds or replaces the tiers of the keys of items.
func (t *LeverageTiers) MergeBrackets(items map[string]*SymbolLvgBrackets) {
	t.LeverageBracketsLock.Lock()
	defer t.LeverageBracketsLock.Unlock()
	if t.LeverageBrackets == nil {
		t.LeverageBrackets = make(map[string]*SymbolLvgBrackets, len(items))
	}
	maps.Copy(t.LeverageBrackets, items)
}

// ISymbolLvgBracket converts exchange-specific brackets to normalized brackets.
type ISymbolLvgBracket interface {
	ToStdBracket() *SymbolLvgBrackets
	GetSymbol() string
}

type Position struct {
	ID               string  `json:"id"`
	Symbol           string  `json:"symbol"`
	TimeStamp        int64   `json:"timestamp"`
	Isolated         bool    `json:"isolated"`                    // 隔离
	Hedged           bool    `json:"hedged"`                      // 对冲
	Side             string  `json:"side"`                        // long or short：净持仓模式也给实际方向（由数量正负得出），是否双向看Hedged
	Currency         string  `json:"currency"`                    // 持仓计价币种（多币种账户用；空=该市场的Quote/Settle）
	Contracts        float64 `json:"contracts"`                   // 持仓数量，单位同Order.Amount（基础资产单位；反向合约为张数；手数计价的品种为手/股/份），恒为正
	Frozen           float64 `json:"frozen"`                      // 不可平/不可卖的数量（T+1在途、挂单占用等），可卖数量=Contracts-Frozen；场所不提供时为0（视为全部可卖）
	OpenTime         int64   `json:"openTime"`                    // 开仓时间（逐笔持仓的场所），0=未知
	StopLossPrice    float64 `json:"stopLossPrice"`               // 附在持仓上的止损价
	TakeProfitPrice  float64 `json:"takeProfitPrice"`             // 附在持仓上的止盈价
	Today            float64 `json:"today"`                       // 其中今仓数量（上期所/能源中心平仓需区分今昨仓），昨仓=Contracts-Today
	ContractSize     float64 `json:"contractSize"`                // 单份合约价值
	EntryPrice       float64 `json:"entryPrice"`                  // 入场价格
	MarkPrice        float64 `json:"markPrice"`                   // 标记价格
	Notional         float64 `json:"notional"`                    // 名义价值
	Leverage         int     `json:"leverage"`                    // 杠杆倍数
	Collateral       float64 `json:"collateral"`                  // 当前保证金：初始保证金+未实现盈亏
	InitialMargin    float64 `json:"initialMargin"`               // 初始保证金额
	MaintMargin      float64 `json:"maintenanceMargin"`           // 维持保证金额
	InitialMarginPct float64 `json:"initialMarginPercentage"`     // 初始保证金率
	MaintMarginPct   float64 `json:"maintenanceMarginPercentage"` // 维持保证金率
	UnrealizedPnl    float64 `json:"unrealizedPnl"`               // 未实现盈亏
	LiquidationPrice float64 `json:"liquidationPrice"`            // 清算价格
	MarginMode       string  `json:"marginMode"`                  // cross/isolated
	MarginRatio      float64 `json:"marginRatio"`
	Percentage       float64 `json:"percentage"` // 未实现盈亏百分比
	Info             *Info   `json:"info"`
}

type Income struct {
	Symbol     string  `json:"symbol"`
	IncomeType string  `json:"incomeType"`
	Income     float64 `json:"income"`
	Asset      string  `json:"asset"`
	Info       string  `json:"info"`
	Time       int64   `json:"time"`
	TranID     string  `json:"tranId"`
	TradeID    string  `json:"tradeId"`
}

// PageIncomes applies the IncomeFetcher paging convention: rows ascending by time, the first limit of them from since,
// or the latest limit when since <= 0. rows must hold every row of the range up to that cut.
func PageIncomes(rows []*Income, since int64, limit int) []*Income {
	slices.SortStableFunc(rows, func(a, b *Income) int { return cmp.Compare(a.Time, b.Time) })
	return utils.Clip(rows, since <= 0, limit)
}

type FundingRate struct {
	Symbol      string  `json:"symbol"`
	FundingRate float64 `json:"fundingRate"`
	Timestamp   int64   `json:"timestamp"`
	Info        *Info   `json:"info"`
}

type FundingRateCur struct {
	Symbol               string  `json:"symbol"`
	FundingRate          float64 `json:"fundingRate"`
	Timestamp            int64   `json:"timestamp"`
	MarkPrice            float64 `json:"markPrice,omitempty"`
	IndexPrice           float64 `json:"indexPrice,omitempty"`
	InterestRate         float64 `json:"interestRate,omitempty"`
	EstimatedSettlePrice float64 `json:"estimatedSettlePrice,omitempty"`
	FundingTimestamp     int64   `json:"fundingTimestamp,omitempty"`
	NextFundingRate      float64 `json:"nextFundingRate,omitempty"`
	NextFundingTimestamp int64   `json:"nextFundingTimestamp,omitempty"`
	PrevFundingRate      float64 `json:"prevFundingRate,omitempty"`
	PrevFundingTimestamp int64   `json:"prevFundingTimestamp,omitempty"`
	Interval             string  `json:"interval,omitempty"`
	Info                 *Info   `json:"info"`
}

// DerivativesMetric represents a point-in-time derivatives open interest and
// long/short ratio snapshot measured at Timestamp (UTC milliseconds).
// Missing or unsupported metrics MUST be set to math.NaN() (see NewDerivativesMetric)
// so downstream stores can persist explicit SQL NULLs rather than synthetic zeros.
type DerivativesMetric struct {
	Symbol                         string  `json:"symbol"`
	Timestamp                      int64   `json:"timestamp"`
	OpenInterest                   float64 `json:"openInterest"`                   // total open interest in base asset (linear) or contracts (inverse)
	OpenInterestValue              float64 `json:"openInterestValue"`              // notional open interest value in quote/base currency
	TopTraderLongShortAccountRatio float64 `json:"topTraderLongShortAccountRatio"` // top trader long/short account count ratio
	TopTraderLongShortPosRatio     float64 `json:"topTraderLongShortPosRatio"`     // top trader long/short position ratio
	GlobalLongShortAccountRatio    float64 `json:"globalLongShortAccountRatio"`    // global long/short account count ratio
	TakerLongShortVolRatio         float64 `json:"takerLongShortVolRatio"`         // taker buy/sell volume ratio
	Info                           *Info   `json:"info,omitempty"`
}

// NewDerivativesMetric initializes all numeric metric fields to math.NaN() so
// partial endpoints only populate available metrics and preserve NULL semantics.
func NewDerivativesMetric(symbol string, timestamp int64) *DerivativesMetric {
	nan := math.NaN()
	return &DerivativesMetric{
		Symbol:                         symbol,
		Timestamp:                      timestamp,
		OpenInterest:                   nan,
		OpenInterestValue:              nan,
		TopTraderLongShortAccountRatio: nan,
		TopTraderLongShortPosRatio:     nan,
		GlobalLongShortAccountRatio:    nan,
		TakerLongShortVolRatio:         nan,
	}
}
