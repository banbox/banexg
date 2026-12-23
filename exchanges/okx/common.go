package okx

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// banexg MarketType -> OKX instType
var marketToInstType = map[string]string{
	banexg.MarketSpot:    InstTypeSpot,
	banexg.MarketMargin:  InstTypeMargin,
	banexg.MarketLinear:  InstTypeSwap,
	banexg.MarketInverse: InstTypeSwap,
	banexg.MarketOption:  InstTypeOption,
	banexg.MarketSwap:    InstTypeSwap,
	banexg.MarketFuture:  InstTypeFutures,
}

// instTypeByMarket maps banexg market/contract types to OKX instType.
// contractType matters for linear/inverse: swap vs futures.
func instTypeByMarket(marketType, contractType string) string {
	switch marketType {
	case banexg.MarketLinear, banexg.MarketInverse:
		if contractType == banexg.MarketFuture {
			return InstTypeFutures
		}
		return InstTypeSwap
	case banexg.MarketSwap:
		return InstTypeSwap
	case banexg.MarketFuture:
		return InstTypeFutures
	}
	return marketToInstType[marketType]
}

// instTypeFromMarket derives OKX instType from a resolved market.
func instTypeFromMarket(market *banexg.Market) string {
	if market == nil {
		return ""
	}
	switch {
	case market.Swap:
		return InstTypeSwap
	case market.Future:
		return InstTypeFutures
	case market.Option:
		return InstTypeOption
	case market.Margin:
		return InstTypeMargin
	case market.Spot:
		return InstTypeSpot
	}
	return instTypeByMarket(market.Type, "")
}

// OKX instType -> banexg MarketType
func parseMarketType(instType, ctType string) string {
	switch instType {
	case InstTypeSpot:
		return banexg.MarketSpot
	case InstTypeMargin:
		return banexg.MarketMargin
	case InstTypeSwap:
		if ctType == "inverse" {
			return banexg.MarketInverse
		}
		return banexg.MarketLinear
	case InstTypeFutures:
		if ctType == "inverse" {
			return banexg.MarketInverse
		}
		return banexg.MarketLinear
	case InstTypeOption:
		return banexg.MarketOption
	}
	return banexg.MarketSpot
}

func instFamilyFromID(instId string) string {
	parts := strings.Split(instId, "-")
	if len(parts) < 2 {
		return ""
	}
	return parts[0] + "-" + parts[1]
}

func parsePosition(e *OKX, item *Position, info map[string]interface{}) *banexg.Position {
	if item == nil {
		return nil
	}
	posVal := parseFloat(item.Pos)
	entry := parseFloat(item.AvgPx)
	if posVal == 0 && entry == 0 {
		return nil
	}
	side, hedged := positionSide(item.PosSide, posVal)
	leverage, _ := strconv.Atoi(item.Lever)
	liqPx := parseFloat(item.LiqPx)
	markPx := parseFloat(item.MarkPx)
	margin := parseFloat(item.Margin)
	mgnRatio := parseFloat(item.MgnRatio)
	upl := parseFloat(item.Upl)
	ts := parseInt(item.UTime)
	if ts == 0 {
		ts = parseInt(item.CTime)
	}
	marketType := parseMarketType(item.InstType, "")
	market := getMarketByIDAny(e, item.InstId, marketType)
	symbol := item.InstId
	contractSize := 0.0
	if market != nil {
		symbol = market.Symbol
		contractSize = market.ContractSize
	}
	notional := 0.0
	if entry > 0 && contractSize > 0 {
		notional = banexg.FillCost(market, contractsToCoins(market, math.Abs(posVal)), entry)
	}
	return &banexg.Position{
		ID:               item.PosId,
		Symbol:           symbol,
		TimeStamp:        ts,
		Isolated:         strings.ToLower(item.MgnMode) == banexg.MarginIsolated,
		Hedged:           hedged,
		Side:             side,
		Contracts:        contractsToCoins(market, math.Abs(posVal)),
		ContractSize:     contractSize,
		EntryPrice:       entry,
		MarkPrice:        markPx,
		Notional:         notional,
		Leverage:         leverage,
		Collateral:       margin,
		UnrealizedPnl:    upl,
		LiquidationPrice: liqPx,
		MarginMode:       strings.ToLower(item.MgnMode),
		MarginRatio:      mgnRatio,
		Info:             banexg.InfoOf(info),
	}
}

// positionSide returns the long/short side of a position and whether the account is in long/short (hedged) mode.
// In net mode OKX reports posSide "net" and the side follows the sign of pos.
func positionSide(posSide string, pos float64) (string, bool) {
	side := strings.ToLower(posSide)
	if side == banexg.PosSideLong || side == banexg.PosSideShort {
		return side, true
	}
	if pos < 0 {
		return banexg.PosSideShort, false
	}
	return banexg.PosSideLong, false
}

// posSideOut maps an OKX posSide to banexg: net mode ("net") is PosSideBoth.
func posSideOut(posSide string) string {
	if side := strings.ToLower(posSide); side != "net" {
		return side
	}
	return banexg.PosSideBoth
}

// posSideReq maps a banexg position side to the OKX posSide request value: PosSideBoth/empty is "net".
func posSideReq(posSide string) string {
	if side := strings.ToLower(posSide); side != banexg.PosSideBoth && side != "" {
		return side
	}
	return "net"
}

// scaledByCtVal reports whether the order size must be scaled by ContractSize (ctVal x ctMult) between coins and
// contracts. Inverse futures and swaps have it in quote currency (USD), so their amount stays in contracts; options
// count base units, coin-settled families included.
func scaledByCtVal(market *banexg.Market) bool {
	return market != nil && market.Contract && banexg.SizeMul(market) != 1
}

// contractsToCoins converts OKX contracts to the banexg amount unit (coins; contracts for inverse futures and swaps).
func contractsToCoins(market *banexg.Market, sz float64) float64 {
	if scaledByCtVal(market) {
		return math.Round(sz*market.ContractSize*1e10) / 1e10
	}
	return sz
}

// coinsToContracts converts a coin amount to OKX contracts; the rounding drops float noise
// (0.3/0.1 = 2.9999999999999996) that PrecAmount would otherwise truncate to one contract less.
func coinsToContracts(market *banexg.Market, amount float64) float64 {
	if scaledByCtVal(market) {
		return math.Round(amount/market.ContractSize*1e10) / 1e10
	}
	return amount
}

// contractSz rounds a base-unit amount to the market's step (Precision.Amount is in base units too) and returns
// the OKX size: contracts for scaled derivatives, the amount itself otherwise.
func (e *OKX) contractSz(market *banexg.Market, amount float64) (float64, *errs.Error) {
	prec, err := e.PrecAmount(market, amount)
	if err != nil {
		return 0, err
	}
	return coinsToContracts(market, prec), nil
}

func getMarketByIDAny(e *OKX, marketId, marketType string) *banexg.Market {
	if e == nil {
		return nil
	}
	market := e.MarketByID(marketId, marketType)
	if market != nil {
		return market
	}
	e.MarketsByIdLock.Lock()
	list := e.MarketsById[marketId]
	e.MarketsByIdLock.Unlock()
	if len(list) > 0 {
		return list[0]
	}
	return nil
}

func parseBoolStr(val string) bool {
	val = strings.ToLower(strings.TrimSpace(val))
	return val == "true" || val == "1"
}

func parseFloat(val string) float64 {
	out, _ := strconv.ParseFloat(val, 64)
	return out
}

func parseInt(val string) int64 {
	out, _ := strconv.ParseInt(val, 10, 64)
	return out
}

// decodeResult decodes raw map slice to struct slice and returns error
func decodeResult[T any](items []map[string]interface{}) ([]T, *errs.Error) {
	var arr []T
	if err := utils.DecodeStructMap(items, &arr, "json"); err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	return arr, nil
}

// getTradeQuoteCcy returns market.Quote if it exists in tradeQuoteCcyList.
func getTradeQuoteCcy(market *banexg.Market) string {
	if market == nil || market.Info == nil || market.Quote == "" {
		return ""
	}
	ccyMap, ok := market.Info.Map()["tradeQuoteCcyList"].(map[string]bool)
	if !ok || !ccyMap[market.Quote] {
		return ""
	}
	return market.Quote
}

// setTradeQuoteCcy defaults args[tradeQuoteCcy] to the market quote unless the caller already passed one.
func setTradeQuoteCcy(args map[string]interface{}, market *banexg.Market) {
	if getMapString(args, FldTradeQuoteCcy) != "" {
		return
	}
	if ccy := getTradeQuoteCcy(market); ccy != "" {
		args[FldTradeQuoteCcy] = ccy
	}
}

func pickArchiveMethod(args map[string]interface{}, since, until int64, recentMethod, archiveMethod string) string {
	useArchive := utils.PopMapVal(args, banexg.ParamArchive, false)
	if useArchive {
		return archiveMethod
	}
	const sevenDaysMs = int64(7 * 24 * 60 * 60 * 1000)
	now := time.Now().UnixMilli()
	if since > 0 && now-since > sevenDaysMs {
		return archiveMethod
	}
	if until > 0 && now-until > sevenDaysMs {
		return archiveMethod
	}
	return recentMethod
}

// validateClOrdId checks if clOrdId is valid for OKX.
// OKX clOrdId only allows letters and numbers, length 1-32.
// Returns true if valid, false if invalid.
func validateClOrdId(clOrdId string) bool {
	if clOrdId == "" || len(clOrdId) > 32 {
		return false
	}
	for _, r := range clOrdId {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

const recentKeysCap = 4096

// recentKeys is a bounded set of the most recent keys; the zero value is ready to use.
type recentKeys struct {
	lock sync.Mutex
	set  map[string]struct{}
	ring []string
	next int
}

// add records key and reports false when it was already present.
func (r *recentKeys) add(key string) bool {
	r.lock.Lock()
	defer r.lock.Unlock()
	if _, ok := r.set[key]; ok {
		return false
	}
	if r.set == nil {
		r.set = make(map[string]struct{}, recentKeysCap)
		r.ring = make([]string, recentKeysCap)
	}
	delete(r.set, r.ring[r.next])
	r.ring[r.next] = key
	r.next = (r.next + 1) % recentKeysCap
	r.set[key] = struct{}{}
	return true
}
