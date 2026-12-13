package ctrader

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

type CTrader struct {
	*banexg.Exchange
	sessions map[string]*sess
	lock     sync.Mutex // guards sessions and credential writes (token refresh, UID discovery)
}

// accInfo is the static part of the trading account.
type accInfo struct {
	ccy         string
	moneyDigits int
	leverage    float64
	hedged      bool
}

func (e *CTrader) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot} // forex and CFDs are all margin traded "spot" instruments
	}
	// the base only fills ApiKey/Secret/Password/UID: take the refresh token from Options or the creds map
	for name, acc := range e.Accounts {
		if v, ok := acc.Data[banexg.OptRefreshToken].(string); ok && v != "" {
			continue
		}
		if v, ok := e.Options[banexg.OptRefreshToken].(string); ok && name == e.DefAccName {
			acc.Data[banexg.OptRefreshToken] = v
		}
	}
	// the markets of a broker are cached per account: tell accounts apart in the shared cache
	e.MarketsKey = e.AccountMarketsKey()
	return nil
}

// sessOf returns the connection of a credential account.
func (e *CTrader) sessOf(params map[string]interface{}) (*sess, *errs.Error) {
	name, _, err := e.GetAccountCreds(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	e.lock.Lock()
	defer e.lock.Unlock()
	s := e.sessions[name]
	if s == nil {
		s = newSess(e, name)
		e.sessions[name] = s
	}
	return s, nil
}

// tokenOf returns the current access token and account id of a credential account.
func (e *CTrader) tokenOf(acc string) (token, uid string) {
	e.lock.Lock()
	defer e.lock.Unlock()
	if a := e.Accounts[acc]; a != nil && a.Creds != nil {
		return a.Creds.Token, a.Creds.UID
	}
	return "", ""
}

func (e *CTrader) setUID(acc, uid string) {
	e.lock.Lock()
	defer e.lock.Unlock()
	if a := e.Accounts[acc]; a != nil && a.Creds != nil {
		a.Creds.UID = uid
	}
}

// refreshToken renews the access token with the refresh token (ProtoOARefreshTokenReq) on an application
// authorized connection, stores the new pair and reports it to banexg.OptOnToken.
func (e *CTrader) refreshToken(s *sess) *errs.Error {
	e.lock.Lock()
	var refresh string
	if a := e.Accounts[s.acc]; a != nil {
		refresh, _ = a.Data[banexg.OptRefreshToken].(string)
	}
	e.lock.Unlock()
	if refresh == "" {
		return errs.NewMsg(errs.CodeCredsRequired, "access token rejected and no %s is set", banexg.OptRefreshToken)
	}
	var rsp struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
	}
	if err := s.rpc(ptRefreshReq, map[string]interface{}{"refreshToken": refresh}, s.answer(ptRefreshReq, &rsp)); err != nil {
		return err
	}
	e.lock.Lock()
	if a := e.Accounts[s.acc]; a != nil {
		a.Creds.Token = rsp.AccessToken
		a.Data[banexg.OptRefreshToken] = rsp.RefreshToken
	}
	e.lock.Unlock()
	if cb, ok := e.Options[banexg.OptOnToken].(banexg.FuncOnToken); ok {
		cb(s.acc, banexg.Token{AccessToken: rsp.AccessToken, RefreshToken: rsp.RefreshToken})
	}
	return nil
}

// accountInfo loads the account currency, money scale, leverage and hedging mode once.
func (s *sess) accountInfo() (*accInfo, *Trader, *errs.Error) {
	var tr struct {
		Trader Trader `json:"trader"`
	}
	if err := s.call(ptTraderReq, nil, &tr); err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	info := s.info
	s.mu.Unlock()
	if info != nil {
		return info, &tr.Trader, nil
	}
	var al struct {
		Asset []Asset `json:"asset"`
	}
	if err := s.call(ptAssetListReq, nil, &al); err != nil {
		return nil, nil, err
	}
	info = &accInfo{moneyDigits: tr.Trader.MoneyDigits, leverage: float64(tr.Trader.LeverageInCents) / 100,
		hedged: int(tr.Trader.AccountType) == accHedged}
	if info.moneyDigits == 0 {
		info.moneyDigits = 2
	}
	for _, a := range al.Asset {
		if a.AssetID == tr.Trader.DepositAssetID {
			info.ccy = strings.ToUpper(a.Name)
		}
	}
	s.mu.Lock()
	s.info = info
	s.mu.Unlock()
	return info, &tr.Trader, nil
}

func money(v int64, digits int) float64 {
	if digits == 0 {
		digits = 2
	}
	return float64(v) / math.Pow10(digits)
}

func makeFetchMarkets(e *CTrader) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		s, err := e.sessOf(params)
		if err != nil {
			return nil, err
		}
		var assets struct {
			Asset []Asset `json:"asset"`
		}
		var classes struct {
			AssetClass []AssetClass `json:"assetClass"`
		}
		var cats struct {
			SymbolCategory []Category `json:"symbolCategory"`
		}
		var list struct {
			Symbol []LightSymbol `json:"symbol"`
		}
		for _, c := range []struct {
			typ int
			out interface{}
		}{{ptAssetListReq, &assets}, {ptClassListReq, &classes}, {ptCategoryReq, &cats}, {ptSymbolsReq, &list}} {
			if err = s.call(c.typ, nil, c.out); err != nil {
				return nil, err
			}
		}
		info, _, err := s.accountInfo()
		if err != nil {
			return nil, err
		}
		ids := make([]int64, len(list.Symbol))
		for i, l := range list.Symbol {
			ids[i] = l.SymbolID
		}
		full := make(map[int64]*Symbol, len(ids))
		infos := make(map[int64]*banexg.Info, len(ids))
		for _, part := range chunks(ids) {
			var rsp struct {
				Symbol []json.RawMessage `json:"symbol"`
			}
			if err = s.call(ptSymbolByIDReq, map[string]interface{}{"symbolId": part}, &rsp); err != nil {
				return nil, err
			}
			items, raws, err := utils.DecodeRows[Symbol](rsp.Symbol)
			if err != nil {
				return nil, err
			}
			for i, it := range items {
				full[it.SymbolID], infos[it.SymbolID] = it, raws[i]
			}
		}
		names := map[int64]string{}
		for _, a := range assets.Asset {
			names[a.AssetID] = strings.ToUpper(a.Name)
		}
		classOf := map[int64]string{}
		classNames := map[int64]string{}
		for _, c := range classes.AssetClass {
			classNames[c.ID] = c.Name
		}
		for _, c := range cats.SymbolCategory {
			classOf[c.ID] = classNames[c.AssetClassID]
		}
		slices.SortFunc(list.Symbol, func(a, b LightSymbol) int { return int(a.SymbolID - b.SymbolID) })
		result := make(banexg.MarketMap, len(list.Symbol))
		for _, l := range list.Symbol {
			sym := full[l.SymbolID]
			if sym == nil {
				continue
			}
			m := buildMarket(&l, sym, names, classOf[l.SymbolCategoryID], info)
			if _, dup := result[m.Symbol]; dup {
				m.Symbol += "#" + l.SymbolName // several broker symbols with the same base/quote: keep every one
			}
			merged := map[string]interface{}{}
			for k, v := range infos[l.SymbolID].Map() {
				merged[k] = v
			}
			merged["symbolName"], merged["assetClass"] = l.SymbolName, classOf[l.SymbolCategoryID]
			m.Info = banexg.InfoOf(merged)
			result[m.Symbol] = m
		}
		return result, nil
	}
}

// buildMarket maps one broker symbol. Amounts are base units (protocol volume / 100), prices have `digits`
// decimals, forex is told from CFDs by the asset class name.
func buildMarket(l *LightSymbol, sym *Symbol, names map[int64]string, class string, info *accInfo) *banexg.Market {
	base, quote := names[l.BaseAssetID], names[l.QuoteAssetID]
	if base == "" || quote == "" { // symbols without asset pair: the broker name quoted in the account currency
		base, quote = strings.ToUpper(l.SymbolName), info.ccy
	}
	asset := banexg.AssetCFD
	if lc := strings.ToLower(class); strings.Contains(lc, "forex") || strings.Contains(lc, "currenc") {
		asset = banexg.AssetForex
	}
	step := float64(sym.StepVolume) / volScale
	if step <= 0 {
		step = 1 / volScale
	}
	status, mode := "", int(sym.TradingMode)
	if mode == tmCloseOnly {
		status = banexg.StatusCloseOnly
	}
	var rules *banexg.TradeRules
	if sym.EnableShortSelling != nil { // the broker says whether a sell order may open a short position
		rules = &banexg.TradeRules{ShortSell: banexg.TriOf(*sym.EnableShortSelling)}
	}
	return &banexg.Market{
		Names:        banexg.NamesOf(banexg.LangEn, l.Description),
		Rules:        rules,
		FeeSpec:      feeSpec(sym, quote),
		Settle:       quote, // profit and loss accrue in the quote currency (the account converts them to its deposit currency)
		SettleID:     strconv.FormatInt(l.QuoteAssetID, 10),
		ID:           strconv.FormatInt(l.SymbolID, 10),
		Symbol:       base + "/" + quote,
		Base:         base,
		Quote:        quote,
		BaseID:       strconv.FormatInt(l.BaseAssetID, 10),
		QuoteID:      strconv.FormatInt(l.QuoteAssetID, 10),
		Type:         banexg.MarketSpot,
		Asset:        asset,
		Spot:         true,
		Margin:       true,
		Active:       (l.Enabled == nil || *l.Enabled) && (mode == tmEnabled || mode == tmCloseOnly),
		Status:       status,
		ContractSize: 1,
		Forex:        forexSpec(asset, sym),
		TimeZone:     sym.ScheduleTimeZone,
		Sessions:     scheduleSessions(sym),
		FeeSide:      "quote",
		Precision: &banexg.Precision{
			Price:      float64(sym.Digits),
			ModePrice:  banexg.PrecModeDecimalPlace,
			Amount:     step,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(sym.MinVolume) / volScale, Max: float64(sym.MaxVolume) / volScale},
			Leverage: banexg.LimitRange{Min: 1, Max: info.leverage},
		},
	}
}

// feeSpec maps the commission the broker set for the symbol (charged on every deal, opening and closing), nil when
// the symbol carries no rate. Scales per ProtoOASymbol: USD per million USD of volume and percent of value are
// fractions of the traded value; per-lot amounts become amounts per base unit (a lot is lotSize/100 units). The
// minimum per trade is mapped only when it is in the currency of the item.
func feeSpec(sym *Symbol, quote string) *banexg.FeeSpec {
	if sym.CommissionRate == nil {
		return nil
	}
	rate, lot := float64(*sym.CommissionRate), float64(sym.LotSize)/volScale
	it := banexg.FeeItem{Type: banexg.FeeCommission, Basis: banexg.FeeBasisNotional}
	cur := quote // the currency a notional fraction comes out in
	switch int(sym.CommissionType) {
	case 0, ctUSDPerMillion:
		it.Rate = rate / 1e8 / 1e6
	case ctPercentOfValue:
		it.Rate = rate / 1e5 / 100
	case ctUSDPerLot, ctQuotePerLot:
		if lot <= 0 {
			return nil
		}
		if sym.CommissionType == ctUSDPerLot {
			cur = "USD"
		}
		it.Basis, it.Rate, it.Currency = banexg.FeeBasisUnit, rate/1e8/lot, cur
	default:
		return nil
	}
	minCur := quote
	if sym.MinCommissionType != minCommQuote {
		if minCur = strings.ToUpper(sym.MinCommissionAsset); minCur == "" {
			minCur = "USD"
		}
	}
	if sym.MinCommission > 0 && minCur == cur {
		it.Min = float64(sym.MinCommission) / 1e8
	}
	return &banexg.FeeSpec{Source: banexg.FeeSourceAccount, Items: []banexg.FeeItem{it}}
}

// pipSize is the price of one pip (10^-pipPosition).
func pipSize(sym *Symbol) float64 { return math.Pow10(-sym.PipPosition) }

func forexSpec(asset string, sym *Symbol) *banexg.ForexSpec {
	if asset != banexg.AssetForex {
		return nil
	}
	return &banexg.ForexSpec{PipSize: pipSize(sym)}
}

// symOf decodes the trading rules kept in Market.Info.
func symOf(m *banexg.Market) (*Symbol, *errs.Error) {
	raw, err := json.Marshal(m.Info)
	if err != nil {
		return nil, errs.New(errs.CodeMarshalFail, err)
	}
	var sym Symbol
	if err2 := utils.UnmarshalTo(raw, &sym); err2 != nil {
		return nil, err2
	}
	return &sym, nil
}

func marketID(m *banexg.Market) int64 {
	id, _ := strconv.ParseInt(m.ID, 10, 64)
	return id
}

// symbolOf maps a symbol id to the banexg symbol.
func (e *CTrader) symbolOf(id int64) string {
	sid := strconv.FormatInt(id, 10)
	if m := e.MarketByID(sid, banexg.MarketSpot); m != nil {
		return m.Symbol
	}
	return sid
}

// symbolMarkets loads the markets and resolves symbols.
func (e *CTrader) symbolMarkets(symbols []string) ([]*banexg.Market, *errs.Error) {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return nil, err
	}
	res := make([]*banexg.Market, 0, len(symbols))
	for _, s := range symbols {
		m, err := e.GetMarket(s)
		if err != nil {
			return nil, err
		}
		res = append(res, m)
	}
	return res, nil
}

// activeMarkets lists the tradable markets in symbol id order (after LoadMarkets).
func (e *CTrader) activeMarkets() []*banexg.Market {
	var res []*banexg.Market
	for _, m := range e.GetMarkets() {
		if m.Active {
			res = append(res, m)
		}
	}
	slices.SortFunc(res, func(a, b *banexg.Market) int { return int(marketID(a) - marketID(b)) })
	return res
}

func marketIDs(markets []*banexg.Market) []int64 {
	ids := make([]int64, len(markets))
	for i, m := range markets {
		ids[i] = marketID(m)
	}
	return ids
}

// GetLeverage returns the account leverage (loaded with the markets); brokers may apply dynamic tiers per symbol
// (Market.Info leverageId) that are not resolved here.
func (e *CTrader) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	m, ok := e.GetMarketBy(symbol)
	if !ok {
		return 0, 0
	}
	return m.Limits.Leverage.Max, m.Limits.Leverage.Max
}

// Close stops the connections before releasing the base resources.
func (e *CTrader) Close() *errs.Error {
	e.lock.Lock()
	all := e.sessions
	e.sessions = map[string]*sess{}
	e.lock.Unlock()
	for _, s := range all {
		s.close()
	}
	return e.Exchange.Close()
}
