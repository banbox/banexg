package banexg

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

// marketsKey identifies the catalog this instance would load: venue name, environment (resolved hosts),
// user fee overrides (baked into markets by some adapters) and the adapter's own MarketsKey.
func (e *Exchange) marketsKey() string {
	key := e.Name + "|" + e.MarketsKey + "|" + fmt.Sprint(e.Options[OptFees])
	if e.Hosts != nil {
		hosts := e.Hosts.Prod
		if e.Hosts.TestNet {
			hosts = e.Hosts.Test
		}
		key += fmt.Sprint("|", e.Hosts.TestNet, hosts)
	}
	return key
}

// AccountMarketsKey tells the default account apart in MarketsKey, for catalogs that differ per account: its UID,
// else a short hash of its credentials (the secrets themselves never reach the key). Empty without credentials.
func (e *Exchange) AccountMarketsKey() string {
	acc, ok := e.Accounts[e.DefAccName]
	if !ok || acc.Creds == nil {
		return ""
	}
	c := acc.Creds
	if c.UID != "" {
		return c.UID
	}
	if c.ApiKey+c.Secret+c.Password+c.Token == "" {
		return ""
	}
	sum := sha1.Sum([]byte(c.ApiKey + "|" + c.Secret + "|" + c.Password + c.Token))
	return hex.EncodeToString(sum[:4])
}

// loadMarketsCached serves markets from the process-wide cache, which is kept per marketsKey and market type.
// Only the types in CareMarkets are read, and only the missing/expired ones are fetched. Loads scoped to
// explicit symbols neither read nor write the cache. Cached *Market are shared between instances: read-only.
func (e *Exchange) loadMarketsCached(reload bool, params map[string]interface{}) (MarketMap, CurrencyMap, *errs.Error) {
	if len(utils.GetMapVal(params, ParamSymbols, []string(nil))) > 0 || len(utils.GetMapVal(e.Options, OptSymbols, []string(nil))) > 0 {
		return e.fetchMarketsCurrs(e.CareMarkets, params)
	}
	types := e.CareMarkets
	if len(types) == 0 {
		types = []string{""} // no filter: everything the adapter returns is kept under the empty type
	}
	key := e.marketsKey()
	missing := types
	if !reload {
		var markets MarketMap
		var currs CurrencyMap
		if markets, currs, missing = e.cachedMarkets(key, types); len(missing) == 0 {
			return markets, currs, nil
		}
	}
	// one fetch at a time per catalog; others wait and then reuse the result
	lock, _ := marketsFetching.LoadOrStore(key, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	if !reload {
		var markets MarketMap
		var currs CurrencyMap
		if markets, currs, missing = e.cachedMarkets(key, types); len(missing) == 0 {
			return markets, currs, nil
		}
	}
	fetchCares := missing
	if len(e.CareMarkets) == 0 {
		fetchCares = nil
	}
	fetched, currs, err := e.fetchMarketsCurrs(fetchCares, params)
	if err != nil {
		return nil, nil, err
	}
	// an adapter may return more types than asked; they are cached too
	buckets := make(map[string]MarketMap, len(missing))
	for _, t := range missing {
		buckets[t] = MarketMap{}
	}
	for symbol, mar := range fetched {
		t := mar.Type
		if len(e.CareMarkets) == 0 {
			t = ""
		}
		if buckets[t] == nil {
			buckets[t] = MarketMap{}
		}
		buckets[t][symbol] = mar
	}
	now := e.MilliSeconds()
	marketsLock.Lock()
	for t, items := range buckets {
		if len(items) == 0 {
			continue // an empty result is not a catalog: do not keep it for the ttl, the next load asks the venue again
		}
		marketsCache[key+"|"+t] = &marketsEntry{ts: now, markets: items, currs: currs}
	}
	marketsLock.Unlock()
	markets, allCurrs, _ := e.cachedMarkets(key, types)
	if len(allCurrs) == 0 {
		allCurrs = currs
	}
	return markets, allCurrs, nil
}

func (e *Exchange) fetchMarketsCurrs(cares []string, params map[string]interface{}) (MarketMap, CurrencyMap, *errs.Error) {
	var currencies CurrencyMap
	var err *errs.Error
	if e.HasApi(ApiFetchCurrencies, "") {
		currencies, err = e.FetchCurrencies(params)
		if err != nil && (err.Code == errs.CodeAccKeyError || err.Code == errs.CodeCredsRequired) {
			// currencies are optional for the market table, and some venues serve them on a private endpoint only
			currencies, err = nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
	}
	markets, err := e.FetchMarkets(cares, params)
	if err != nil {
		return nil, nil, err
	}
	for _, mar := range markets { // every load path, symbol-scoped ones included
		finishMarket(mar)
	}
	return markets, currencies, nil
}

// cachedMarkets merges the fresh cache entries of the given types and lists the missing or expired ones.
func (e *Exchange) cachedMarkets(key string, types []string) (MarketMap, CurrencyMap, []string) {
	now := e.MilliSeconds()
	marketsLock.RLock()
	defer marketsLock.RUnlock()
	res := MarketMap{}
	var currs CurrencyMap
	var missing []string
	for _, t := range types {
		ent, ok := marketsCache[key+"|"+t]
		if !ok || now-ent.ts >= int64(exgMarketExpireMins)*60000 {
			missing = append(missing, t)
			continue
		}
		maps.Copy(res, ent.markets)
		if len(currs) == 0 {
			currs = ent.currs
		}
	}
	return res, currs, missing
}

func (e *Exchange) setMarkets(markets MarketMap) {
	// 现货的放在前面
	items := make([]*Market, 0, len(markets))
	for _, v := range markets {
		items = append(items, v)
	}
	sort.Slice(items, func(i, j int) bool {
		var iv, ij = 0, 0
		if items[i].Spot {
			iv = 1
		}
		if items[j].Spot {
			ij = 1
		}
		return iv > ij
	})
	marketsById := make(MarketArrMap)
	var symbols = make([]string, len(markets))
	var IDs = make([]string, 0, len(markets)/2)
	for i, item := range items {
		symbols[i] = item.Symbol
		if list, ok := marketsById[item.ID]; ok {
			marketsById[item.ID] = append(list, item)
		} else {
			marketsById[item.ID] = []*Market{item}
			IDs = append(IDs, item.ID)
		}
	}
	sort.Strings(symbols)
	sort.Strings(IDs)
	// 按固定顺序获取锁，防止死锁
	e.MarketsLock.Lock()
	e.MarketsByIdLock.Lock()
	e.Markets = markets
	e.MarketsById = marketsById
	e.Symbols = symbols
	e.IDs = IDs
	e.MarketsByIdLock.Unlock()
	e.MarketsLock.Unlock()
}

// SetMarkets replaces the loaded market table and rebuilds its indexes (symbols, ids, by-id lookup): a frozen
// snapshot installed by a caller, e.g. the historical market table of a backtest. markets is adopted, not copied.
func (e *Exchange) SetMarkets(markets MarketMap) {
	e.setMarkets(markets)
}

// GetMarkets returns the current market table. The returned map is an immutable snapshot: reloads and AddMarkets
// swap in a new map instead of writing to this one, so it is safe to range over without locks. Do not write to it.
func (e *Exchange) GetMarkets() MarketMap {
	e.MarketsLock.Lock()
	defer e.MarketsLock.Unlock()
	return e.Markets
}

// AddMarkets adds markets (e.g. contracts resolved on demand) to the current table copy-on-write, replacing
// same-symbol entries; readers holding an earlier GetMarkets snapshot are unaffected.
func (e *Exchange) AddMarkets(items ...*Market) {
	e.MarketsLock.Lock()
	e.MarketsByIdLock.Lock()
	defer e.MarketsLock.Unlock()
	defer e.MarketsByIdLock.Unlock()
	markets := make(MarketMap, len(e.Markets)+len(items))
	maps.Copy(markets, e.Markets)
	byId := make(MarketArrMap, len(e.MarketsById)+len(items))
	maps.Copy(byId, e.MarketsById)
	symbols, ids := slices.Clone(e.Symbols), slices.Clone(e.IDs)
	for _, m := range items {
		if markets[m.Symbol] != m { // a market already published is read concurrently: it was finished when it came in
			finishMarket(m)
		}
		if _, ok := markets[m.Symbol]; !ok {
			symbols = append(symbols, m.Symbol)
		}
		if _, ok := byId[m.ID]; !ok {
			ids = append(ids, m.ID)
		}
		markets[m.Symbol] = m
		byId[m.ID] = []*Market{m}
	}
	e.Markets, e.MarketsById, e.Symbols, e.IDs = markets, byId, symbols, ids
}

func (e *Exchange) LoadMarkets(reload bool, params map[string]interface{}) (MarketMap, *errs.Error) {
	if !reload && e.marketsReady.Load() {
		return e.GetMarkets(), nil
	}
	// concurrent callers load once: the others wait here and then find the markets ready
	e.marketsLoad.Lock()
	defer e.marketsLoad.Unlock()
	if cur := e.GetMarkets(); !reload && cur != nil { // loaded meanwhile, or assigned directly
		e.marketsReady.Store(true)
		return cur, nil
	}
	e.marketsLoading.Store(true)
	defer e.marketsLoading.Store(false)
	log.Debug("try load markets", zap.Int64("stamp", e.MilliSeconds()))
	markets, currencies, err := e.loadMarketsCached(reload, params)
	if err != nil {
		return nil, err
	}
	e.setMarkets(markets)
	e.setCurrencies(currencies, markets)
	e.marketsReady.Store(true)
	return markets, nil
}

// marketsEntry is one market type of one catalog in the process-wide markets cache.
type marketsEntry struct {
	ts      int64 // when fetched, in milliseconds
	markets MarketMap
	currs   CurrencyMap
}

var (
	marketsCache        = map[string]*marketsEntry{} // process-wide markets cache: marketsKey|marketType -> entry
	marketsFetching     sync.Map                     // marketsKey -> *sync.Mutex, serializes fetching of one catalog
	exgMarketExpireMins = 360                        // ttl minutes for markets cache
	marketsLock         sync.RWMutex                 // guards marketsCache
	LocUTC, _           = time.LoadLocation("UTC")
)

// finishMarket completes the venue-neutral metadata of a freshly fetched market with what follows from fields the
// adapter set: the product root of crypto contracts (their base asset), the rules every crypto market shares, and the
// published rules of the listing exchange (ApplyExchangeRules). Whatever the adapter set is kept, except Active,
// which is derived from Status here for every adapter: a suspended market is not Active, whatever the adapter's own
// flag said (StatusCloseOnly, StatusDelisting - the tradable consolidation period - and StatusRisk keep it).
func finishMarket(m *Market) {
	if m == nil {
		return
	}
	if m.Status == StatusSuspended {
		m.Active = false
	}
	if m.Asset == "" || m.Asset == AssetCrypto {
		if m.Contract && m.Product == "" {
			m.Product = m.Base
		}
		// crypto trades around the clock without daily limits; a buy is sellable at once and settles at once
		def := &TradeRules{SellLockDays: Days(0), SettleDays: Days(0), PriceLimit: TriNo}
		if m.Contract {
			def.ShortSell = TriYes
		}
		m.Rules = m.Rules.Merge(def)
		return
	}
	ApplyExchangeRules(m)
	// a board lot without more specific buy rules: buys are whole lots (StockSpec quantity convention)
	if lot := m.BoardLot(); lot > 1 && (m.Rules == nil || (m.Rules.MinBuyQty == 0 && m.Rules.BuyQtyStep == 0 && m.Rules.OddLot != OddLotAny)) {
		m.Rules = m.Rules.Merge(&TradeRules{MinBuyQty: lot, BuyQtyStep: lot})
	}
}
