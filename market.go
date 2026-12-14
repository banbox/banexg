package banexg

import (
	"fmt"
	"strings"
	"time"
)

// LimitRange 零值表示无限制（Min/Max为0即未设置）
type LimitRange struct {
	Min float64
	Max float64
}

/*
**************************   Market   **************************
 */

// Market.Status values. A suspended market is not Active (derived for every adapter when the catalog loads); the
// other statuses keep Active as the adapter set it; the status is as of loading the catalog.
const (
	StatusCloseOnly = "close_only" // 只允许平仓/撤改单，不能开新仓；Active 仍为 true
	StatusSuspended = "suspended"  // 停牌、暂停上市
	StatusDelisting = "delisting"  // 退市整理期：仍可交易，Active 为 true
	StatusRisk      = "risk"       // 风险警示（A股ST/*ST、韩国管理종목）：涨跌幅限制等规则与普通股票不同
)

// Option types of Market.OptionType and exercise styles of Market.Exercise.
const (
	OptionCall       = "call"
	OptionPut        = "put"
	ExerciseEuropean = "european" // exercised at expiry only
	ExerciseAmerican = "american" // exercisable by the holder up to expiry
	ExerciseBermudan = "bermudan" // exercisable on a set of dates
)

type Market struct {
	ID             string  `json:"id"`
	LowercaseID    string  `json:"lowercaseId"`
	Symbol         string  `json:"symbol"`
	Base           string  `json:"base"`
	Quote          string  `json:"quote"`
	Settle         string  `json:"settle"`
	BaseID         string  `json:"baseId"`
	QuoteID        string  `json:"quoteId"`
	SettleID       string  `json:"settleId"`
	ExgReal        string  `json:"exgReal"`      // 上市交易所的 ISO 10383 MIC（所有适配器一致，读取用 ListingMIC()）；空=无上市交易所（场外外汇/CFD、数字货币、指数公司自编指数）
	Type           string  `json:"type"`         // spot/linear/inverse/option 无法区分margin 和ccxt的值不同
	Asset          string  `json:"asset"`        // 资产类别 AssetStock/AssetFuture/AssetForex/AssetBond...，空表示数字货币
	Combined       bool    `json:"combined"`     // 是否是二次组合的数据
	Spot           bool    `json:"spot"`         // 现货市场
	Margin         bool    `json:"margin"`       // 保证金杠杆市场
	Swap           bool    `json:"swap"`         // 期货永续合约市场
	Future         bool    `json:"future"`       // 期货市场
	Option         bool    `json:"option"`       // 期权市场
	Active         bool    `json:"active"`       // 是否可交易（停牌、已退市、已到期时为false；只平、退市整理期仍为true）
	Status         string  `json:"status"`       // 特殊状态，空为正常：StatusCloseOnly/StatusSuspended/StatusDelisting/StatusRisk，同时具备多个时取靠前者
	Contract       bool    `json:"contract"`     // 是否是合约
	Linear         bool    `json:"linear"`       // usd-based contract
	Inverse        bool    `json:"inverse"`      // coin-based contract
	Taker          float64 `json:"taker"`        // 吃单方费率；0=免费或未知，用 MakerTaker() 区分
	Maker          float64 `json:"maker"`        // 挂单方费率
	ContractSize   float64 `json:"contractSize"` // 一张合约=多少基础资产；反向合约为每张的计价币面值；手数计价的期货/CFD为合约乘数（见 Order 的数量约定）
	Expiry         int64   `json:"expiry"`       // 过期的13毫秒数
	ExpiryDatetime string  `json:"expiryDatetime"`
	Strike         float64 `json:"strike"`
	OptionType     string  `json:"optionType"`
	// Exercise is the exercise style of an option, ExerciseEuropean/ExerciseAmerican/ExerciseBermudan; "" = unknown (or
	// not an option). How it settles is Rules.Delivery (DeliveryCash/DeliveryPhysical).
	Exercise string `json:"exercise,omitempty"`
	TimeZone string `json:"timeZone"` // Sessions所在时区的IANA名（如America/New_York），空表示UTC
	// Sessions是周期性交易时段模板（TimeZone本地时刻，见SessionSpec）；空=未知或全天交易（看ExgInfo.FullDay）。
	// SessionNight归属下一个交易日（国内期货夜盘），其余归属开始当日；午休把常规时段切成多条SessionRegular。
	Sessions []SessionSpec `json:"sessions"`
	// Underlying is what a derivative is written on. Options: the venue's raw identifier of the underlying instrument
	// (contract, index or spot; venue specific). Exchange-listed futures (Asset set, not an option): the same string
	// as Product. Crypto contracts: the venue's underlying/index id when it reports one (okx uly), else empty.
	Underlying string      `json:"underlying"`
	MarginRate float64     `json:"marginRate"` // 初始保证金率（小数，0.05=5%），0=未知；有它的场所不再只给Limits.Leverage
	Ticks      []PriceTick `json:"ticks"`      // 分段价位表（港股、韩股、saxo等）；空则用Precision.Price
	Stock      *StockSpec  `json:"stock,omitempty"`
	Futures    *FutureSpec `json:"futures,omitempty"`
	Forex      *ForexSpec  `json:"forex,omitempty"`
	Bond       *BondInfo   `json:"bond,omitempty"`
	// Product is the product root of a derivative in the listing exchange's own spelling ("rb", "CF", "IF", "ES";
	// the base asset of crypto contracts): the same for every adapter of that exchange. For an option it is the
	// product root of the futures or index family it is written on. Empty: unknown. Key products by it.
	Product string `json:"product,omitempty"`
	// Calendar names the exchange calendar (holidays) the instrument follows when that is not its listing exchange:
	// an ISO 10383 MIC (a CSI index follows XSHG). Empty: the listing exchange (ListingMIC), or unknown when that is empty too.
	Calendar string `json:"calendar,omitempty"`
	// Names are the display names of the instrument by language tag (LangZh, LangEn, LangZhHK, ...): the name the
	// venue's own API reports, in the language it reports it. Empty (nil): the venue reports none (crypto markets are
	// identified by Base). Fill it with SetName, read it with NameIn.
	Names      map[string]string `json:"names,omitempty"`
	Rules      *TradeRules       `json:"rules,omitempty"`      // trading rules, nil = the adapter reports none (see market_rules.go)
	FeeSpec    *FeeSpec          `json:"feeSpec,omitempty"`    // structured fee schedule, nil = only Maker/Taker (zero = unknown)
	MarginSpec *MarginSpec       `json:"marginSpec,omitempty"` // margin requirement detail, nil = only MarginRate/Limits.Leverage
	Precision  *Precision        `json:"precision"`
	Limits     MarketLimits      `json:"limits"`
	Created    int64             `json:"created"`
	FeeSide    string            `json:"feeSide"` // get/give/base/quote/other
	Info       *Info             `json:"info"`
	Ext        any               `json:"-"` // adapter private typed data (shared with the market cache, not serialized)
	Fee        interface{}
}

// Language tags of Market.Names.
const (
	LangZh   = "zh"    // Simplified Chinese
	LangEn   = "en"    // English
	LangZhHK = "zh-HK" // Traditional Chinese (Hong Kong)
	LangKo   = "ko"    // Korean
)

// NamesOf builds Market.Names from (lang, name) pairs for struct literals; pairs with a blank part are dropped and
// nil is returned when nothing is left.
func NamesOf(pairs ...string) map[string]string {
	var m Market
	for i := 0; i+1 < len(pairs); i += 2 {
		m.SetName(pairs[i], pairs[i+1])
	}
	return m.Names
}

// SetName records the display name of m in lang. A blank name or language is ignored, so adapters can pass optional
// API fields unchecked.
func (m *Market) SetName(lang, name string) {
	lang, name = strings.TrimSpace(lang), strings.TrimSpace(name)
	if m == nil || lang == "" || name == "" {
		return
	}
	if m.Names == nil {
		m.Names = make(map[string]string, 2)
	}
	m.Names[lang] = name
}

// NameIn is the display name of m in lang, "" when the venue reports none in that language (there is no fallback to
// another language).
func (m *Market) NameIn(lang string) string {
	if m == nil {
		return ""
	}
	return m.Names[lang]
}

// SymbolOrEmpty is the symbol of m, "" for nil (e.g. an unknown id of MarketByID).
func (m *Market) SymbolOrEmpty() string {
	if m == nil {
		return ""
	}
	return m.Symbol
}

// PriceTick is one band of a tiered tick table (Market.Ticks).
type PriceTick struct { // 价格 < Upto 时的最小变动价位；按 Upto 升序，最后一档 Upto=0 表示无上界
	Upto float64 `json:"upto"`
	Tick float64 `json:"tick"`
}

// TickAt returns the minimum price step at price: the band of Ticks it falls in, else Precision.Price when that is a
// tick size (PrecModeTickSize), else 0 (decimal places and significant digits are not steps).
func (m *Market) TickAt(price float64) float64 {
	for _, t := range m.Ticks {
		if t.Upto == 0 || price < t.Upto {
			return t.Tick
		}
	}
	if m.Precision != nil && m.Precision.ModePrice == PrecModeTickSize {
		return m.Precision.Price
	}
	return 0
}

// Precision of amounts and prices. Amount is the step of every valid order and position quantity, in the unit of
// order amounts: for stocks it is the share step (1, or the fractional step), NOT the board lot. The board lot is
// StockSpec.LotSize, the minimum and increment of buy orders are TradeRules.MinBuyQty/BuyQtyStep, what may be done
// with a quantity that is not a whole lot is TradeRules.OddLot (see StockSpec).
type Precision struct {
	Amount     float64 `json:"amount"`
	Price      float64 `json:"price"`
	Base       float64 `json:"base"`
	Quote      float64 `json:"quote"`
	ModeAmount int     `json:"modeAmount"` // PrecModeTickSize/PrecModeSignifDigits/PrecModeDecimalPlace
	ModePrice  int     `json:"modePrice"`
	ModeBase   int     `json:"modeBase"`
	ModeQuote  int     `json:"modeQuote"`
}

type MarketLimits struct {
	Leverage LimitRange `json:"leverage"`
	// Amount.Min is the smallest quantity of a regular (opening) order: the board lot or the board minimum of
	// stocks (= TradeRules.MinBuyQty when that is known). Odd-lot reductions allowed by TradeRules.OddLot may be smaller.
	Amount LimitRange `json:"amount"`
	Price  LimitRange `json:"price"`
	Cost   LimitRange `json:"cost"`
	Market LimitRange `json:"market"`
}

type MarketMap = map[string]*Market

type MarketArrMap = map[string][]*Market

func (p *Precision) ToString() string {
	return fmt.Sprintf("%v-%v-%v-%v", p.Amount, p.Price, p.Base, p.Quote)
}

func (r *LimitRange) ToString() string {
	return fmt.Sprintf("[%v-%v]", r.Min, r.Max)
}

func (l MarketLimits) ToString() string {
	return limitsString("l", l.Leverage, "a", l.Amount, "p", l.Price, "c", l.Cost, "m", l.Market)
}

// limitsString joins the set (non-zero) ranges as "<key>:[min-max]".
func limitsString(parts ...interface{}) string {
	var b strings.Builder
	for i := 0; i < len(parts); i += 2 {
		if r := parts[i+1].(LimitRange); r != (LimitRange{}) {
			b.WriteString(parts[i].(string) + ":" + r.ToString())
		}
	}
	return b.String()
}

// Location returns the time zone Sessions are expressed in (UTC when TimeZone is empty or unknown).
func (m *Market) Location() *time.Location {
	if m.TimeZone != "" {
		if loc, err := time.LoadLocation(m.TimeZone); err == nil {
			return loc
		}
	}
	return time.UTC
}
