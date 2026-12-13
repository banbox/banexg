package tqsdk

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// contract is one entry of the static contract list (openmd.shinnytech.com/t/md/symbols/latest.json).
type contract struct {
	Class          string  `json:"class"`
	InstrumentID   string  `json:"instrument_id"` // exchange.id, e.g. SHFE.rb2601
	ExchangeID     string  `json:"exchange_id"`
	InsID          string  `json:"ins_id"`
	InsName        string  `json:"ins_name"`
	VolumeMultiple float64 `json:"volume_multiple"`
	PriceTick      float64 `json:"price_tick"`
	Expired        bool    `json:"expired"`
	ProductID      string  `json:"product_id"`
	DeliveryYear   int     `json:"delivery_year"`
	DeliveryMonth  int     `json:"delivery_month"`
	ExpireDatetime float64 `json:"expire_datetime"` // unix seconds
	MaxLimitVolume float64 `json:"max_limit_order_volume"`
	MinLimitVolume float64 `json:"min_limit_order_volume"`
	MaxMktVolume   float64 `json:"max_market_order_volume"`
	Margin         float64 `json:"margin"`     // per lot, current
	Commission     float64 `json:"commission"` // per lot, current
	PositionLimit  float64 `json:"position_limit"`
	OptionClass    string  `json:"option_class"`
	StrikePrice    float64 `json:"strike_price"`
	UnderlyingSym  string  `json:"underlying_symbol"`  // continuous contracts: the current dominant contract
	UnderlyingProd string  `json:"underlying_product"` // continuous contracts and indexes: exchange.product
	TradingTime    struct {
		Day   [][2]string `json:"day"`
		Night [][2]string `json:"night"`
	} `json:"trading_time"`
}

// loadContracts downloads the contract list once (it is tens of MB; the server rebuilds it daily).
func (e *TqSdk) loadContracts(reload bool) (map[string]*contract, *errs.Error) {
	e.listLock.Lock()
	defer e.listLock.Unlock()
	if e.contracts != nil && !reload {
		return e.contracts, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	body, err := e.CallApi("loadContracts", MethodSymbols, map[string]interface{}{banexg.ParamContext: ctx})
	if err != nil {
		return nil, err
	}
	list, err := parseContracts([]byte(body))
	if err != nil {
		return nil, err
	}
	e.contracts = list
	return list, nil
}

func parseContracts(raw []byte) (map[string]*contract, *errs.Error) {
	var all map[string]*contract
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	res := make(map[string]*contract, len(all))
	for id, c := range all {
		switch c.Class {
		case classFuture, classOption, classCont, classIndex:
			if c.InstrumentID == "" {
				c.InstrumentID = id
			}
			res[id] = c
		}
	}
	return res, nil
}

// sessions converts trading_time to Market.Sessions (Asia/Shanghai local minutes): day ranges are regular sessions,
// night ranges night sessions; a night end written as "25:00:00" (or as a clock before the start) is past midnight.
func (c *contract) sessions() []banexg.SessionSpec {
	var res []banexg.SessionSpec
	for _, g := range []struct {
		kind   string
		ranges [][2]string
	}{{banexg.SessionRegular, c.TradingTime.Day}, {banexg.SessionNight, c.TradingTime.Night}} {
		for _, r := range g.ranges {
			start, end := clockMin(r[0]), clockMin(r[1])
			if start < 0 || end < 0 {
				return nil // unparsable: fall back to the china rules
			}
			if end <= start {
				end += 1440
			}
			res = append(res, banexg.SessionSpec{Kind: g.kind, Start: start, End: end})
		}
	}
	return res
}

// clockMin parses "HH:MM[:SS]" into minutes; the hour may exceed 23 (past midnight). -1 when invalid.
func clockMin(s string) int {
	var h, m int
	if n, _ := fmt.Sscanf(s, "%d:%d", &h, &m); n != 2 {
		return -1
	}
	return h*60 + m
}

// chinaID is the contract id in the china package notation: the id inside the exchange, continuous and index
// contracts as <product>888 / <product>000.
func (c *contract) chinaID() string {
	switch c.Class {
	case classCont, classIndex:
		_, prod, _ := strings.Cut(c.UnderlyingProd, ".")
		if c.Class == classCont {
			return prod + "888"
		}
		return prod + "000"
	}
	return c.InsID
}

// tqID is the instrument id of the DIFF protocol for a market.
func tqID(m *banexg.Market) string {
	if id := extOf(m).tqID; id != "" {
		return id
	}
	return m.ID
}

// ext is the adapter private data kept in Market.Ext.
type ext struct{ tqID, exchange string }

func extOf(m *banexg.Market) *ext {
	if x, ok := m.Ext.(*ext); ok {
		return x
	}
	return &ext{}
}

// overlay turns a china rules market into the tqsdk market: ids, lot based amounts and the live listing data.
func overlay(m *banexg.Market, c *contract) *banexg.Market {
	mk := *m
	srcInfo := m.Info.Map()
	info := make(map[string]interface{}, len(srcInfo)+8)
	for k, v := range srcInfo {
		info[k] = v
	}
	x := &ext{}
	exchange := m.ExgReal // tianqin ids use the exchange code (SHFE), the rules carry the MIC
	if fx := banexg.FutureExchangeOf(exchange); fx.Code != "" {
		exchange = fx.Code
	}
	mult := m.ContractSize // china maps futures in lots, the multiplier is the ContractSize
	tick := m.Precision.Price
	if c != nil {
		exchange = strings.ToUpper(c.ExchangeID)
		if c.Class == classCont || c.Class == classIndex {
			exchange, _, _ = strings.Cut(c.UnderlyingProd, ".")
		}
		mk.ID = c.InstrumentID
		if c.VolumeMultiple > 0 {
			mult = c.VolumeMultiple
		}
		if c.PriceTick > 0 {
			tick = c.PriceTick
		}
		x.tqID = c.InstrumentID
		info["name"], info["product_id"] = c.InsName, c.ProductID
		mk.SetName(banexg.LangZh, c.InsName)
		info["margin"], info["commission"], info["position_limit"] = c.Margin, c.Commission, c.PositionLimit
		if c.UnderlyingSym != "" {
			info["underlying_symbol"] = c.UnderlyingSym
		}
		if c.ExpireDatetime > 0 && c.Class != classCont && c.Class != classIndex {
			mk.Expiry = int64(c.ExpireDatetime) * 1000
			mk.ExpiryDatetime = time.UnixMilli(mk.Expiry).In(cst).Format(time.RFC3339)
		}
		mk.Active = !c.Expired // the listing knows; the rules call the whole delivery month inactive
		if c.Class == classOption {
			mk.Underlying = c.UnderlyingSym
		} else if c.ProductID != "" {
			mk.Underlying = c.ProductID
		}
		if c.Class != classOption && c.ProductID != "" {
			mk.Product = c.ProductID // the exchange's own spelling; Underlying of futures is the same string
		}
		if c.Class != classOption && c.Margin > 0 { // per-lot margin at the time the list was built
			ms := banexg.MarginSpec{Currency: "CNY"}
			if m.MarginSpec != nil {
				ms = *m.MarginSpec
			}
			ms.InitLongAmt, ms.InitShortAmt = c.Margin, c.Margin
			mk.MarginSpec = &ms
		}
		// The china rules know the fee as a rate with its close-today variant; the list only has one per-lot amount
		// as of the day it was built, so it is used for products the rules do not cover.
		if c.Class != classOption && c.Commission > 0 && m.FeeSpec == nil {
			mk.FeeSpec = &banexg.FeeSpec{Currency: "CNY", Source: banexg.FeeSourceVenue, Items: []banexg.FeeItem{
				{Type: banexg.FeeCommission, Basis: banexg.FeeBasisContract, Rate: c.Commission}}}
		}
		if c.Class == classFuture && c.DeliveryYear > 0 && c.DeliveryMonth > 0 {
			mk.Futures = &banexg.FutureSpec{DeliveryMonth: c.DeliveryYear*100 + c.DeliveryMonth}
		}
		if sess := c.sessions(); len(sess) > 0 { // the listed trading_time wins over the china rules
			mk.TimeZone, mk.Sessions = "Asia/Shanghai", sess
		}
		if c.Class == classOption {
			mk.OptionType = strings.ToLower(c.OptionClass)
			mk.Strike = c.StrikePrice
		}
	} else {
		mk.ID = exchange + "." + m.ID
		x.tqID = mk.ID
	}
	mk.LowercaseID = strings.ToLower(mk.ID)
	x.exchange = exchange
	info["multiplier"] = mult // read by china fee rules
	mk.Info, mk.Ext = banexg.InfoOf(info), x
	mk.ExgReal = exchange
	if x := banexg.FutureExchangeOf(exchange); x.MIC != "" {
		mk.ExgReal = x.MIC
	}
	mk.Asset = banexg.AssetFuture
	mk.Quote, mk.Settle, mk.QuoteID, mk.SettleID = "CNY", "CNY", "CNY", "CNY"
	mk.ContractSize = mult
	// amounts are lots
	mk.Precision = &banexg.Precision{Amount: 1, Price: tick, Base: 1, Quote: tick, ModeAmount: banexg.PrecModeTickSize,
		ModePrice: banexg.PrecModeTickSize, ModeBase: banexg.PrecModeTickSize, ModeQuote: banexg.PrecModeTickSize}
	lim := m.Limits
	lim.Amount = banexg.LimitRange{Min: 1}
	if c != nil {
		lim.Amount.Min = max(c.MinLimitVolume, 1)
		lim.Amount.Max = c.MaxLimitVolume
		lim.Market = banexg.LimitRange{Max: c.MaxMktVolume}
	}
	mk.Limits = lim
	mk.Rules = m.Rules.Clone() // the china market is shared: never change its rules in place
	banexg.ApplyExchangeRules(&mk)
	return &mk
}

// buildMarket maps a listed contract to a market using the china rules; contracts of products china does not
// know are skipped (the rules are the single source of margin, fee and session data).
func (e *TqSdk) buildMarket(c *contract) (*banexg.Market, *errs.Error) {
	m, err := e.rules.MapMarket(c.chinaID(), c.DeliveryYear)
	if err != nil {
		return nil, err
	}
	return overlay(m, c), nil
}

func (e *TqSdk) fetchMarkets(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
	list, err := e.loadContracts(true)
	if err != nil {
		return nil, err
	}
	withOption := slices.Contains(marketTypes, banexg.MarketOption)
	withExpired := utils.GetMapVal(e.Options, OptWithExpired, false)
	res := make(banexg.MarketMap, len(list))
	for _, c := range list {
		if c.Expired && !withExpired || c.Class == classOption && !withOption {
			continue
		}
		if c.Class != classOption && !slices.Contains(marketTypes, banexg.MarketLinear) {
			continue
		}
		m, err := e.buildMarket(c)
		if err != nil { // a product missing from china/markets.yml
			continue
		}
		res[m.Symbol] = m
	}
	return res, nil
}

// MapMarket maps a tianqin instrument id ("SHFE.rb2601"), an exchange side id ("rb2601", "CF601") or a
// standard symbol to its market.
func (e *TqSdk) MapMarket(rawID string, year int) (*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	for _, mt := range []string{e.MarketType, banexg.MarketLinear, banexg.MarketOption} {
		if m := e.MarketByID(rawID, mt); m != nil {
			return m, nil
		}
	}
	if m, ok := e.GetMarketBy(rawID); ok {
		return m, nil
	}
	_, id, found := strings.Cut(rawID, ".")
	if !found {
		id = rawID
	}
	m, err := e.rules.MapMarket(id, year)
	if err != nil {
		return nil, err
	}
	if loaded, ok := e.GetMarketBy(m.Symbol); ok {
		return loaded, nil
	}
	return overlay(m, nil), nil // not listed (expired): rules only
}

// FetchContracts lists the listed contracts of a product ("rb", "SHFE.rb"), ascending by expiry.
func (e *TqSdk) FetchContracts(product string, params map[string]interface{}) ([]*banexg.Market, *errs.Error) {
	list, err := e.loadContracts(false)
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	var res []*banexg.Market
	for _, c := range list {
		if c.Class != classFuture || c.Expired || !productMatch(c, product) {
			continue
		}
		if m, ok := e.GetMarketBy(c.chinaSymbol(e)); ok {
			res = append(res, m)
		}
	}
	if len(res) == 0 {
		return nil, errs.NewMsg(errs.CodeSymbolInvalid, "no listed contract of product %q", product)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Expiry < res[j].Expiry })
	return res, nil
}

// chinaSymbol is the standard symbol of a listed contract.
func (c *contract) chinaSymbol(e *TqSdk) string {
	m, err := e.rules.MapMarket(c.chinaID(), c.DeliveryYear)
	if err != nil {
		return ""
	}
	return m.Symbol
}

// productMatch compares a product given as "rb", "RB" or "SHFE.rb" with a contract.
func productMatch(c *contract, product string) bool {
	if exch, prod, ok := strings.Cut(product, "."); ok {
		return strings.EqualFold(exch, c.ExchangeID) && strings.EqualFold(prod, c.ProductID)
	}
	return strings.EqualFold(product, c.ProductID)
}

// FetchMainContract returns the dominant contract of a product: the one Tianqin currently maps its continuous
// contract KQ.m@<exchange>.<product> to (highest open interest and volume, switched after the next open).
func (e *TqSdk) FetchMainContract(product string, params map[string]interface{}) (*banexg.Market, *errs.Error) {
	list, err := e.loadContracts(false)
	if err != nil {
		return nil, err
	}
	if _, err = e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.Class != classCont || c.UnderlyingSym == "" {
			continue
		}
		exch, prod, _ := strings.Cut(c.UnderlyingProd, ".")
		if !productMatch(&contract{ExchangeID: exch, ProductID: prod}, product) {
			continue
		}
		if u := list[c.UnderlyingSym]; u != nil {
			if m, ok := e.GetMarketBy(u.chinaSymbol(e)); ok {
				return m, nil
			}
		}
	}
	return nil, errs.NewMsg(errs.CodeSymbolInvalid, "no main contract of product %q", product)
}
