package china

import (
	_ "embed"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
	"github.com/banbox/bntp"
	"github.com/shopspring/decimal"
	"gopkg.in/yaml.v3"
)

func (e *China) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	e.ExgInfo.Min1mHole = 5
	return nil
}

var (
	bases     = make(map[string]*ItemMarket)
	ctMarkets = make(map[string]*ItemMarket) // 期货品种代码对应的品种描述
	ctExgs    = make(map[string]*Exchange)
	lockMars  = sync.Mutex{}
)

//go:embed markets.yml
var marketsData []byte

func loadRawMarkets() *errs.Error {
	lockMars.Lock()
	defer lockMars.Unlock()
	if len(ctMarkets) > 0 {
		return nil
	}
	cfg := CnMarkets{}
	err := yaml.Unmarshal(marketsData, &cfg)
	if err != nil {
		return errs.New(errs.CodeUnmarshalFail, err)
	}
	for _, item := range cfg.Contracts {
		item.Resolve(bases)
		if strings.HasPrefix(item.Code, "base") {
			bases[item.Code] = item
		} else {
			key := fmt.Sprintf("%s_%s", item.Market, strings.ToUpper(item.Code))
			if item.Multiplier == 0 {
				return errs.NewMsg(errs.CodeInvalidData, "`multiplier` required: %s", key)
			}
			if item.Market == banexg.MarketLinear {
				if item.PriceTick == 0 {
					return errs.NewMsg(errs.CodeInvalidData, "`price_tick` required: %s", key)
				}
			}
			if item.Fee != nil {
				item.Fee.ParseStd()
			}
			ctMarkets[key] = item
			if len(item.Alias) > 0 {
				for _, alias := range item.Alias {
					key = fmt.Sprintf("%s_%s", item.Market, strings.ToUpper(alias))
					ctMarkets[key] = item
				}
			}
		}
	}
	for exgName, exg := range cfg.Exchanges {
		exg.Code = exgName
	}
	ctExgs = cfg.Exchanges
	return nil
}

func (e *China) LoadMarkets(reload bool, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
	if cur := e.GetMarkets(); cur != nil && !reload {
		return cur, nil
	}
	err := loadRawMarkets()
	if err != nil {
		return nil, err
	}
	newMarkets := make(banexg.MarketMap)
	newMarketsById := make(banexg.MarketArrMap)
	// 期货期权代码需要传入
	var symbols []string
	if params != nil {
		val, _ := params[banexg.ParamSymbols]
		if val != nil {
			symbols, _ = val.([]string)
		}
	}
	if len(symbols) > 0 {
		for _, symbol := range symbols {
			if symbol == "" {
				continue
			}
			market, err := parseMarket(symbol, 0, false)
			if err != nil {
				return nil, err
			}
			newMarkets[symbol] = market
			newMarketsById[market.ID] = []*banexg.Market{market}
		}
	}
	// 按固定顺序获取锁，防止死锁
	e.MarketsLock.Lock()
	e.MarketsByIdLock.Lock()
	e.Markets = newMarkets
	e.MarketsById = newMarketsById
	e.MarketsByIdLock.Unlock()
	e.MarketsLock.Unlock()
	return newMarkets, nil
}

// LoadMarketsForSymbols implements the optional banexg capability used by
// callers that already own the canonical symbol catalog.
func (e *China) LoadMarketsForSymbols(reload bool, symbols []string) (banexg.MarketMap, *errs.Error) {
	return e.LoadMarkets(reload, map[string]interface{}{banexg.ParamSymbols: symbols})
}

func (e *China) MapMarket(exgSID string, year int) (*banexg.Market, *errs.Error) {
	_, err := e.LoadMarkets(false, nil)
	if err != nil {
		return nil, err
	}
	mar := e.MarketByID(exgSID, "")
	if mar != nil {
		return mar, nil
	}
	if exgSID == "" {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "exchange symbol id is empty")
	}
	if strings.Contains(exgSID, "&") {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "combine contract is invalid")
	}
	if exgSID[0] == 'S' || exgSID[0] == 'I' {
		parts := strings.Split(exgSID, " ")
		prefix := strings.ToUpper(parts[0])
		if prefix == "SPD" || prefix == "SPC" || prefix == "SP" || prefix == "IPS" {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "combine contract is invalid")
		}
	}
	mar, err = parseMarket(exgSID, year, true)
	if err != nil {
		return nil, err
	}
	e.AddMarkets(mar)
	return mar, nil
}

func parseMarket(symbol string, year int, isRaw bool) (*banexg.Market, *errs.Error) {
	parts := utils.SplitParts(symbol)
	if len(parts) == 0 || parts[0].Type != utils.StrStr {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "exchange symbol id must startsWith letters")
	}
	isActive, isFuture, isSwap := true, false, false
	expiry := int64(0) // 过期时间，13位毫秒
	deliveryMonth := 0 // 交割月YYYYMM，连续/指数合约为0
	if len(parts) > 1 && parts[1].Type == utils.StrInt {
		// 第二部分是数字，表示期货
		var curTime = bntp.Now()
		p1val := parts[1].Val
		if len(p1val) == 3 {
			// 至少两部分，第二部分是3个数字，改为4个数字
			p1num, _ := strconv.Atoi(p1val[1:])
			if p1num >= 1 && p1num <= 12 {
				if year == 0 {
					year = curTime.Year()
				}
				// 取到期年月的年个位
				yLast, _ := strconv.Atoi(p1val[:1])
				// 计算实际到期年
				dstYear := year/10*10 + yLast
				for dstYear < year {
					dstYear += 10
				}
				// 计算实际到期年的倒数第二个数字
				prefix := strconv.Itoa(dstYear % 100 / 10)
				parts[1].Val = prefix + p1val
				p1val = parts[1].Val
			}
		}
		if len(p1val) == 4 {
			isFuture = true
			inYearMon, _ := strconv.Atoi(p1val)
			curYear, curMon, _ := curTime.Date()
			curYearMon := curYear%100*100 + int(curMon)
			maxYearMon := curYearMon + 200 // 合约编号最长是2年，大部分1年
			monDiff := 0
			expYear := curTime.Year()/100*100 + inYearMon/100
			if inYearMon > maxYearMon {
				// 超过未来2年的期货合约ID，认为是100年前的
				monDiff = curYearMon + 10000 - inYearMon
				expYear -= 100
			} else {
				monDiff = curYearMon - inYearMon
			}
			if monDiff >= 0 {
				// 当前年月超过合约到期年月，已交割，不可交易
				isActive = false
			}
			// 计算过期时间
			expMon := time.Month(inYearMon%100 + 1)
			expDt := time.Date(expYear, expMon, 1, 0, 0, 0, 0, defTimeLoc)
			expiry = expDt.UnixMilli()
			deliveryMonth = expYear*100 + inYearMon%100
		} else if len(p1val) == 3 && (p1val == "000" || p1val == "888" || p1val == "999") {
			// 期货指数、主连
			isFuture = true
			isSwap = true
		}
	}
	market := banexg.MarketSpot
	if isFuture {
		market = banexg.MarketLinear
		if len(parts) >= 3 {
			last1, last2 := parts[len(parts)-1], parts[len(parts)-2]
			if last1.Type != utils.StrStr && (last2.Val == "P" || last2.Val == "C") {
				market = banexg.MarketOption
			}
		}
	}
	code := strings.ToUpper(parts[0].Val)
	key := fmt.Sprintf("%s_%s", market, code)
	rawMar, ok := ctMarkets[key]
	if !ok {
		return nil, errs.NewMsg(errs.CodeParamInvalid, "symbol invalid: %s", symbol)
	}
	var exgSID, stdSymbol string
	var err *errs.Error
	if parts[0].Type == utils.StrStr {
		parts[0].Val = rawMar.Code
	}
	if isRaw {
		stdSymbol, err = rawMar.ToStdSymbol(parts)
		exgSID = symbol
	} else {
		stdSymbol = symbol
		exgSID, err = rawMar.ToRawSymbol(parts)
	}
	if err != nil {
		return nil, err
	}
	isOption := market == banexg.MarketOption
	leverage := marginLeverage(rawMar.MarginPct)
	mar := &banexg.Market{
		ID:          exgSID,
		LowercaseID: strings.ToLower(exgSID),
		Symbol:      stdSymbol,
		Base:        rawMar.Code,
		Quote:       currency,
		Settle:      currency,
		QuoteID:     currency,
		SettleID:    currency,
		ExgReal:     exchangeMIC(rawMar.Exchange),
		Type:        market,
		Spot:        market == banexg.MarketSpot,
		Future:      isFuture,
		Swap:        isSwap,
		Combined:    isSwap,
		Option:      isOption,
		Contract:    isFuture,
		Active:      isActive,
		Linear:      isFuture && !isOption,
		Expiry:      expiry,
		FeeSide:     "quote",
		Precision: &banexg.Precision{
			Amount:     rawMar.Multiplier,
			Price:      rawMar.PriceTick,
			Base:       rawMar.Multiplier,
			Quote:      rawMar.PriceTick,
			ModeAmount: banexg.PrecModeTickSize,
			ModeBase:   banexg.PrecModeTickSize,
			ModePrice:  banexg.PrecModeTickSize,
			ModeQuote:  banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Leverage: banexg.LimitRange{
				Min: leverage,
				Max: leverage,
			},
			Amount: banexg.LimitRange{
				Min: rawMar.Multiplier,
			},
		},
		Fee: rawMar.Fee,
	}
	if isFuture { // futures and options trade in lots, the multiplier (units per lot) is the ContractSize
		mar.Asset, mar.ContractSize = banexg.AssetFuture, rawMar.Multiplier
		mar.Precision.Amount, mar.Precision.Base, mar.Limits.Amount.Min = 1, 1, 1
		if !isOption {
			mar.MarginRate = rawMar.MarginPct / 100
			if deliveryMonth > 0 {
				mar.Futures = &banexg.FutureSpec{DeliveryMonth: deliveryMonth}
			}
		}
	}
	fillRules(mar, rawMar, isFuture && !isOption)
	if isFuture && !isOption {
		mar.Underlying = mar.Product // futures: the product root in the exchange's spelling
	}
	var info map[string]interface{}
	err_ := utils.DecodeStructMap(rawMar, &info, "yaml")
	if err_ != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err_)
	}
	mar.Info = banexg.InfoOf(info)
	mar.TimeZone = tzChina
	if mar.Sessions, err = sessionSpecs(rawMar.DayRanges, rawMar.NightRanges); err != nil {
		return nil, err
	}
	return mar, nil
}

// currency every contract of the mainland futures exchanges is quoted, margined and settled in (fees included).
const currency = "CNY"

// exchangeMIC is the ISO 10383 MIC of an exchange code of the yml (SHFE -> XSGE); the code itself when it has none.
func exchangeMIC(code string) string {
	if x := banexg.FutureExchangeOf(code); x.MIC != "" {
		return x.MIC
	}
	return code
}

// fillRules sets the neutral metadata the yml knows: the product root in the exchange's spelling, the fee table, the
// margin rate and the daily price limit band, then the published rules of the exchange (banexg.ApplyExchangeRules).
// The yml is a broker-notice snapshot, so fees and margin are FeeSourceVenue / MarginSourceVenue, not an account's.
func fillRules(mar *banexg.Market, raw *ItemMarket, isFuture bool) {
	mar.Product = raw.Code
	if exg := ctExgs[raw.Exchange]; exg != nil && exg.CaseLower {
		mar.Product = strings.ToLower(raw.Code)
	}
	if f := raw.Fee; f != nil && f.Val >= 0 && (f.Unit == "wan" || f.Unit == "lot") {
		item := banexg.FeeItem{Type: banexg.FeeCommission, Basis: banexg.FeeBasisContract, Rate: f.Val}
		scale := 1.0
		if f.Unit == "wan" {
			item.Basis, scale = banexg.FeeBasisNotional, 1e-4
			item.Rate = f.Val * scale
		}
		if f.ValCT >= 0 {
			ct := f.ValCT * scale
			item.CloseToday = &ct
		}
		mar.FeeSpec = &banexg.FeeSpec{Currency: currency, Source: banexg.FeeSourceVenue, Items: []banexg.FeeItem{item}}
	}
	if !isFuture {
		return
	}
	if rate := raw.MarginPct / 100; rate > 0 {
		mar.MarginSpec = &banexg.MarginSpec{InitLong: rate, InitShort: rate, Currency: currency, Source: banexg.MarginSourceVenue}
	}
	if pct := raw.LimitChgPct / 100; pct > 0 {
		mar.Rules = &banexg.TradeRules{PriceLimit: banexg.TriYes, LimitUpPct: pct, LimitDownPct: pct}
	}
	banexg.ApplyExchangeRules(mar)
}

// The yml writes session times as UTC clock (01:00-02:15 is 09:00-10:15 CST); Market.Sessions are local minutes.
const (
	tzChina      = "Asia/Shanghai"
	utcOffsetMin = 8 * 60
)

// sessionSpecs converts the UTC day/night ranges of the yml to local-minute sessions: day ranges are regular sessions,
// night ranges are night sessions that end after midnight (End > 1440) when they cross it.
func sessionSpecs(day, night []string) ([]banexg.SessionSpec, *errs.Error) {
	var res []banexg.SessionSpec
	for _, g := range []struct {
		kind   string
		ranges []string
	}{{banexg.SessionRegular, day}, {banexg.SessionNight, night}} {
		times, err := utils.ParseTimeRanges(g.ranges, banexg.LocUTC)
		if err != nil {
			return nil, err
		}
		for _, t := range times {
			res = append(res, banexg.SessionSpec{Kind: g.kind, Start: int(t[0]/60000) + utcOffsetMin, End: int(t[1]/60000) + utcOffsetMin})
		}
	}
	return res, nil
}

func (e *China) LoadLeverageBrackets(reload bool, params map[string]interface{}) *errs.Error {
	return nil
}

func (e *China) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	mar, exist := e.GetMarketBy(symbol)
	if !exist {
		return 0, 0
	}
	if mar.Type == banexg.MarketSpot {
		return 1, 1
	}
	leverage := marginLeverage(utils.GetMapVal(mar.Info.Map(), "margin_pct", float64(0)))
	return leverage, leverage
}

// marginLeverage is the leverage of a margin ratio in percent, 0 when the product has none.
func marginLeverage(marginPct float64) float64 {
	if marginPct <= 0 {
		return 0
	}
	return 100 / marginPct
}

func (e *China) CalcMaintMargin(symbol string, cost float64) (float64, *errs.Error) {
	leverage, _ := e.GetLeverage(symbol, cost, "")
	if leverage <= 0 {
		return 0, errs.NewMsg(errs.CodeDataNotFound, "no margin rule for %s", symbol)
	}
	return cost / leverage, nil
}

func makeCalcFee(e *China) banexg.FuncCalcFee {
	return func(market *banexg.Market, curr string, maker bool, amount, price decimal.Decimal, params map[string]interface{}) (*banexg.Fee, *errs.Error) {
		rawFee, _ := market.Fee.(*Fee)
		if rawFee == nil {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "raw market invalid")
		}
		if _, ok := params["closeToday"]; ok {
			return nil, errs.NewMsg(errs.CodeParamInvalid, "params[closeToday] is now params[%s]=%s", banexg.ParamOffset, banexg.OffsetCloseToday)
		}
		closeToday := utils.GetMapVal(params, banexg.ParamOffset, "") == banexg.OffsetCloseToday
		if market.Contract && market.ContractSize > 0 { // amount is in lots, the rules work on units of the product
			amount = amount.Mul(decimal.NewFromFloat(market.ContractSize))
		}
		unit := rawFee.Unit
		feeVal := rawFee.Val
		if closeToday && rawFee.ValCT >= 0 { // 平今手续费；未单列（ParseStd 后为 -1）时与平仓相同
			feeVal = rawFee.ValCT
		}
		feeValDc := decimal.NewFromFloat(feeVal)
		var costVal float64
		if unit == "wan" {
			wanDc := decimal.NewFromInt(10000)
			costVal, _ = amount.Mul(price).Mul(feeValDc).Div(wanDc).Float64()
		} else if unit == "lot" {
			multiplier := utils.GetMapVal(market.Info.Map(), "multiplier", float64(0))
			mulDc := decimal.NewFromFloat(multiplier)
			costVal, _ = amount.Div(mulDc).Mul(feeValDc).Float64()
		} else {
			return nil, errs.NewMsg(errs.CodeRunTime, "invalid fee unit: %s", unit)
		}
		costVal = math.Round(costVal*100) / 100
		odCost, _ := amount.Mul(price).Float64()
		quoteCost := costVal
		if curr != market.Quote {
			priceFl, _ := price.Float64()
			quoteCost *= priceFl
		}
		return &banexg.Fee{
			Cost:      costVal,
			QuoteCost: quoteCost,
			Currency:  curr,
			IsMaker:   maker,
			Rate:      costVal / odCost,
		}, nil
	}
}
