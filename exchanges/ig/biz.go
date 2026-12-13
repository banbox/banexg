package ig

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *IG) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot} // forex and CFDs are all margin traded "spot" instruments
	}
	e.MapApiError = mapApiError
	return nil
}

const detailBatch = 50 // GET /markets?epics= accepts at most 50 epics

// defaultSearchTerms are loaded when no Epics / SearchTerms / NavNodes option is set: the forex majors.
var defaultSearchTerms = []string{"EUR/USD", "GBP/USD", "USD/JPY", "USD/CHF", "AUD/USD", "USD/CAD", "NZD/USD"}

// catalogKey is the MarketsKey: the markets are what the login of the chosen account finds for the epics, searches
// and navigation nodes of the options.
func (e *IG) catalogKey() string {
	parts := []string{e.AccountMarketsKey(), utils.GetMapVal(e.Options, OptUsername, "")}
	for _, opt := range []string{OptEpics, OptSearchTerms, OptNavNodes} {
		parts = append(parts, strings.Join(strList(e.Options[opt]), ","))
	}
	return strings.Join(parts, "|")
}

// strList reads a string list option given as []string, []interface{} or a comma separated string.
func strList(v interface{}) []string {
	switch arr := v.(type) {
	case []string:
		return arr
	case string:
		if arr == "" {
			return nil
		}
		return strings.Split(arr, ",")
	case []interface{}:
		res := make([]string, 0, len(arr))
		for _, it := range arr {
			if s, ok := it.(string); ok {
				res = append(res, s)
			}
		}
		return res
	}
	return nil
}

// discoverEpics lists the epics to load: Options[Epics] plus the results of the search terms and the
// navigation subtrees.
func (e *IG) discoverEpics(params map[string]interface{}) ([]string, *errs.Error) {
	seen := map[string]bool{}
	var epics []string
	add := func(list ...string) {
		for _, ep := range list {
			if ep != "" && !seen[ep] {
				seen[ep] = true
				epics = append(epics, ep)
			}
		}
	}
	add(strList(e.Options[OptEpics])...)
	terms, nodes := strList(e.Options[OptSearchTerms]), strList(e.Options[OptNavNodes])
	if len(epics) == 0 && len(terms) == 0 && len(nodes) == 0 {
		terms = defaultSearchTerms
	}
	for _, term := range terms {
		var rsp struct {
			Markets []struct {
				Epic string `json:"epic"`
			} `json:"markets"`
		}
		if err := e.get(MethodSearch, accArgs(params, "searchTerm", term), &rsp); err != nil {
			return nil, err
		}
		for _, m := range rsp.Markets {
			add(m.Epic)
		}
	}
	for _, id := range nodes {
		if err := e.walkNode(params, id, 0, add); err != nil {
			return nil, err
		}
	}
	return epics, nil
}

const maxNavDepth = 6

func (e *IG) walkNode(params map[string]interface{}, id string, depth int, add func(...string)) *errs.Error {
	var rsp struct {
		Nodes []struct {
			ID string `json:"id"`
		} `json:"nodes"`
		Markets []struct {
			Epic string `json:"epic"`
		} `json:"markets"`
	}
	if err := e.get(MethodNav, accArgs(params, "nodeId", id), &rsp); err != nil {
		return err
	}
	for _, m := range rsp.Markets {
		add(m.Epic)
	}
	if depth >= maxNavDepth {
		return nil
	}
	for _, n := range rsp.Nodes {
		if err := e.walkNode(params, n.ID, depth+1, add); err != nil {
			return err
		}
	}
	return nil
}

// accArgs returns the account selector of params plus key/value pairs.
func accArgs(params map[string]interface{}, kv ...interface{}) map[string]interface{} {
	return banexg.AccParams(params, kv...)
}

// fetchDetails requests market details of epics in batches. filter is ALL or SNAPSHOT_ONLY.
func (e *IG) fetchDetails(epics []string, filter string, params map[string]interface{}) ([]*MarketDetail, []*banexg.Info, *errs.Error) {
	var items []*MarketDetail
	var infos []*banexg.Info
	for i := 0; i < len(epics); i += detailBatch {
		var rsp struct {
			Details []json.RawMessage `json:"marketDetails"`
		}
		args := accArgs(params, "epics", strings.Join(epics[i:min(i+detailBatch, len(epics))], ","), "filter", filter)
		if err := e.get(MethodMarkets, args, &rsp); err != nil {
			return nil, nil, err
		}
		part, partInfo, err := utils.DecodeRows[MarketDetail](rsp.Details)
		if err != nil {
			return nil, nil, err
		}
		items, infos = append(items, part...), append(infos, partInfo...)
	}
	return items, infos, nil
}

func makeFetchMarkets(e *IG) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		epics, err := e.discoverEpics(params)
		if err != nil {
			return nil, err
		}
		items, infos, err := e.fetchDetails(epics, "ALL", params)
		if err != nil {
			return nil, err
		}
		return buildMarkets(items, infos), nil
	}
}

var fxNameRe = regexp.MustCompile(`^([A-Z]{3})/([A-Z]{3})\b`)

// epicToken is the instrument part of an epic: CS.D.EURUSD.CFD.IP -> EURUSD.
func epicToken(epic string) string {
	parts := strings.Split(epic, ".")
	if len(parts) > 2 {
		return parts[2]
	}
	return epic
}

// splitSymbol derives the base and quote of an instrument. Forex pairs come from the name ("EUR/USD Mini")
// or the epic token; every other instrument uses the epic token (aliased to a ticker where known) and its
// default currency, giving symbols like US500/USD or XAU/USD.
func splitSymbol(d *Instrument) (base, quote string, forex bool) {
	if d.Type == "CURRENCIES" {
		if m := fxNameRe.FindStringSubmatch(d.Name); m != nil {
			return m[1], m[2], true
		}
		if tok := epicToken(d.Epic); len(tok) == 6 && strings.ToUpper(tok) == tok {
			return tok[:3], tok[3:], true
		}
	}
	base = epicToken(d.Epic)
	if alias, ok := epicAliases[base]; ok {
		base = alias
	}
	for _, c := range d.Currencies {
		if quote == "" || c.IsDefault {
			quote = c.Code
		}
	}
	if base == "XAU" || base == "XAG" {
		quote = "USD"
	}
	return base, quote, false
}

// pref orders instruments competing for one symbol: undated before daily-funded before dated, standard
// before mini contracts.
func pref(d *Instrument) int {
	n := 0
	switch d.Expiry {
	case expiryNone, "":
	case "DFB":
		n = 1
	default:
		n = 2
	}
	if strings.Contains(strings.ToLower(d.Name), "mini") {
		n += 3
	}
	return n
}

// buildMarkets maps instruments to markets. When several epics share a symbol (CFD / Mini / dated contracts)
// the preferred one keeps BASE/QUOTE and the others get BASE/QUOTE#<epic variant>.
func buildMarkets(items []*MarketDetail, infos []*banexg.Info) banexg.MarketMap {
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		da, db := &items[idx[a]].Instrument, &items[idx[b]].Instrument
		if pa, pb := pref(da), pref(db); pa != pb {
			return pa < pb
		}
		return da.Epic < db.Epic
	})
	result := make(banexg.MarketMap, len(items))
	for _, i := range idx {
		m := parseMarket(items[i])
		m.Info = infos[i]
		if _, taken := result[m.Symbol]; taken {
			parts := strings.Split(m.ID, ".")
			variant := strings.Join(parts[3:max(3, len(parts)-1)], ".")
			if exp := items[i].Instrument.Expiry; exp != expiryNone && exp != "" && exp != "DFB" {
				variant += "." + exp
			}
			m.Symbol += "#" + variant
			if _, taken = result[m.Symbol]; taken {
				m.Symbol += "." + m.ID
			}
		}
		result[m.Symbol] = m
	}
	return result
}

// priceDecimals gives the price decimals from the scaling factor (10^n) plus the extra decimals of the factor.
func priceDecimals(s *Snapshot) float64 {
	return math.Round(math.Log10(scaleOf(s))) + math.Max(0, float64(s.DecimalPlacesFactor))
}

// scaleOf is the divisor turning snapshot prices into real prices.
func scaleOf(s *Snapshot) float64 {
	if s.ScalingFactor > 1 {
		return float64(s.ScalingFactor)
	}
	return 1
}

func parseMarket(d *MarketDetail) *banexg.Market {
	in := &d.Instrument
	base, quote, forex := splitSymbol(in)
	asset := banexg.AssetCFD
	if forex {
		asset = banexg.AssetForex
	}
	symbol := base
	if quote != "" {
		symbol = base + "/" + quote
	}
	maxLvg, marginRate := 0.0, 0.0
	if in.MarginFactorUnit == "PERCENTAGE" && in.MarginFactor > 0 {
		marginRate = float64(in.MarginFactor) / 100
		maxLvg = math.Round(100/float64(in.MarginFactor)*100) / 100
	}
	var fx *banexg.ForexSpec
	if pipStr, _, _ := strings.Cut(strings.TrimSpace(in.OnePipMeans), " "); forex { // "0.0001 USD/EUR"
		if pip, _ := strconv.ParseFloat(pipStr, 64); pip > 0 {
			fx = &banexg.ForexSpec{PipSize: pip}
		}
	}
	status := ""
	if d.Snapshot.MarketStatus == "EDITS_ONLY" {
		status = banexg.StatusCloseOnly
	}
	cs, _ := strconv.ParseFloat(string(in.ContractSize), 64)
	if cs <= 0 {
		cs = 1
	}
	var margin *banexg.MarginSpec
	if marginRate > 0 { // marginFactor in percent; other units (points) are not converted
		margin = &banexg.MarginSpec{InitLong: marginRate, InitShort: marginRate, Source: banexg.MarginSourceVenue}
	}
	return &banexg.Market{
		MarginSpec:   margin,
		Names:        banexg.NamesOf(banexg.LangEn, in.Name),
		ID:           in.Epic,
		Symbol:       symbol,
		Base:         base,
		Quote:        quote,
		Settle:       quote,
		BaseID:       base,
		QuoteID:      quote,
		SettleID:     quote,
		Type:         banexg.MarketSpot,
		Asset:        asset,
		Spot:         true,
		Margin:       true,
		Active:       d.Snapshot.MarketStatus != "OFFLINE" && d.Snapshot.MarketStatus != "SUSPENDED",
		MarginRate:   marginRate,
		Forex:        fx,
		Status:       status,
		ContractSize: cs, // underlying units per contract (informational: amounts are IG contracts, see readme)
		FeeSide:      "quote",
		Precision: &banexg.Precision{
			Price:      priceDecimals(&d.Snapshot),
			ModePrice:  banexg.PrecModeDecimalPlace,
			Amount:     2, // IG deal size has scale 2
			ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(d.DealingRules.MinDealSize.Value)},
			Leverage: banexg.LimitRange{Min: 1, Max: maxLvg},
		},
	}
}

// nested reads Info[k1][k2]... of a market.
func nested(info *banexg.Info, keys ...string) interface{} {
	var cur interface{} = info.Map()
	for _, k := range keys {
		m, ok := cur.(map[string]interface{})
		if !ok {
			return nil
		}
		cur = m[k]
	}
	return cur
}

// marketExpiry is the IG expiry of a market ("-" for undated spot instruments), required by deal requests.
func marketExpiry(m *banexg.Market) string {
	if s, _ := nested(m.Info, "instrument", "expiry").(string); s != "" {
		return s
	}
	return expiryNone
}

// unscale divides a scaled snapshot price and rounds away the float noise (11217.8/10000 -> 1.12178).
func unscale(v, div, decimals float64) float64 {
	p := math.Pow(10, decimals)
	return math.Round(v/div*p) / p
}

// marketScale is the snapshot price divisor of a market.
func marketScale(m *banexg.Market) float64 {
	if f, _ := nested(m.Info, "snapshot", "scalingFactor").(float64); f > 1 {
		return f
	}
	return 1
}
