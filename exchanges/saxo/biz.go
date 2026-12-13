package saxo

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/log"
	"github.com/banbox/banexg/utils"
	"go.uber.org/zap"
)

func (e *Saxo) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot} // stocks and forex are all "spot" instruments
	}
	e.MapApiError, e.MapBodyError = mapApiError, mapBodyError
	e.RateLimitWait = rateLimitWait
	return nil
}

// split leaves every parameter in Req.Params: the x-request-id header is one of them.
func split(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	return nil, params
}

// auth sends GET, DELETE and PUT params as query, others as the JSON body. Authentication is the Bearer access
// token (Credential.Token).
func auth(r *banexg.Req) *errs.Error {
	r.Header.Del("Accept")
	r.Header.Del("Content-Type")
	r.Header.Set("Authorization", "Bearer "+r.Creds.Token)
	if id := utils.PopMapVal(r.Params, ParamRequestID, ""); id != "" {
		r.Header.Set("x-request-id", id)
	}
	r.Body = ""
	if m := r.Api.Method; m == http.MethodGet || m == http.MethodDelete || m == http.MethodPut {
		r.Query = utils.UrlEncodeMap(r.Params, true)
	} else if len(r.Params) > 0 {
		r.Body, _ = utils.MarshalString(r.Params)
		r.Header.Set("Content-Type", "application/json")
	}
	return nil
}

// call requests an endpoint and returns the raw JSON body ("" for empty bodies). Tokens are refreshed
// before expiry, and once after a 401 answer.
func (e *Saxo) call(caller, method string, params map[string]interface{}) (json.RawMessage, *errs.Error) {
	args := utils.SafeParams(params)
	acc, err := e.GetAccount(e.GetAccName(args))
	if err != nil {
		return nil, err
	}
	args[banexg.ParamAccount] = acc.Name
	if err = e.ensureToken(acc.Name, ""); err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		token, err := e.accessToken(acc.Name)
		if err != nil {
			return nil, err
		}
		res, resErr := e.RequestData(caller, method, args)
		if resErr == nil {
			return res, nil
		}
		if resErr.Code != errs.CodeUnauthorized || attempt > 0 {
			return nil, resErr
		}
		if err = e.ensureToken(acc.Name, token); err != nil {
			return nil, err
		}
	}
}

// pagesOf is the OData envelope of list endpoints.
type pagesOf struct {
	Data []json.RawMessage `json:"Data"`
	Next string            `json:"__next"`
}

// pages reads all pages of a list endpoint (following __next) and returns the rows. top is the page size.
func (e *Saxo) pages(caller, method string, params map[string]interface{}, top int) ([]json.RawMessage, *errs.Error) {
	args := utils.SafeParams(params)
	if top > 0 {
		args["$top"] = top
	}
	var rows []json.RawMessage
	for i := 0; i < 5000; i++ {
		raw, err := e.call(caller, method, args)
		if err != nil {
			return nil, err
		}
		var page pagesOf
		if err = utils.UnmarshalTo(raw, &page); err != nil {
			return nil, err
		}
		rows = append(rows, page.Data...)
		if page.Next == "" || len(page.Data) == 0 {
			return rows, nil
		}
		u, err_ := url.Parse(page.Next)
		if err_ != nil {
			return nil, errs.New(errs.CodeInvalidResponse, err_)
		}
		for k, v := range u.Query() { // the next link carries $skip / $skiptoken and the original filters
			if len(v) > 0 {
				args[k] = v[0]
			}
		}
	}
	return rows, nil
}

// accKeys are the keys needed by portfolio endpoints.
type accKeys struct{ client, account, ccy string }

const dataKeys = "saxo.keys"

// keysOf returns the client key and account key of a credential account (cached): the account key is, in
// order, params[accountKey], Credential.UID or the default account of the client.
func (e *Saxo) keysOf(params map[string]interface{}) (*accKeys, *errs.Error) {
	acc, err := e.GetAccount(e.GetAccName(params))
	if err != nil {
		return nil, err
	}
	acc.LockData.Lock()
	cached, _ := acc.Data[dataKeys].(*accKeys)
	acc.LockData.Unlock()
	if cached == nil {
		raw, err := e.call("keysOf", MethodClient, map[string]interface{}{banexg.ParamAccount: acc.Name})
		if err != nil {
			return nil, err
		}
		var info ClientInfo
		if err = utils.UnmarshalTo(raw, &info); err != nil {
			return nil, err
		}
		cached = &accKeys{client: info.ClientKey, account: info.DefaultAccountKey, ccy: info.DefaultCurrency}
		if acc.Creds != nil && acc.Creds.UID != "" {
			cached.account = acc.Creds.UID
		}
		acc.LockData.Lock()
		acc.Data[dataKeys] = cached
		acc.LockData.Unlock()
	}
	res := *cached
	if v := utils.GetMapVal(params, ParamAccountKey, ""); v != "" {
		res.account = v
	}
	return &res, nil
}

// uicOf splits Market.ID "<Uic>:<AssetType>".
func uicOf(m *banexg.Market) (int64, string) {
	uic, at, _ := strings.Cut(m.ID, ":")
	n, _ := strconv.ParseInt(uic, 10, 64)
	return n, at
}

func marketID(uic int64, assetType string) string {
	return strconv.FormatInt(uic, 10) + ":" + assetType
}

// symbolOf maps a Saxo instrument key to the banexg symbol (the raw key when the market is unknown).
func (e *Saxo) symbolOf(uic int64, assetType string) string {
	if m := e.MarketByID(marketID(uic, assetType), banexg.MarketSpot); m != nil {
		return m.Symbol
	}
	return marketID(uic, assetType)
}

func (e *Saxo) marketOf(uic int64, assetType string) *banexg.Market {
	return e.MarketByID(marketID(uic, assetType), banexg.MarketSpot)
}

var defAssets = []string{banexg.AssetForex, banexg.AssetStock}

// assetTypes maps the asset classes of banexg.OptAssets to Saxo AssetTypes.
var assetTypes = map[string]string{banexg.AssetForex: atFxSpot, banexg.AssetStock: atStock}

func listOption(e *Saxo, key string, def []string) []string {
	switch v := e.Options[key].(type) {
	case []string:
		if len(v) > 0 {
			return v
		}
	case string:
		if v != "" {
			return strings.Split(v, ",")
		}
	}
	return def
}

func makeFetchMarkets(e *Saxo) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		rows, err := e.pages("FetchMarkets", MethodExchanges, params, 1000)
		if err != nil {
			return nil, err
		}
		exs, _, err := utils.DecodeRows[ExchangeInfo](rows)
		if err != nil {
			return nil, err
		}
		byId := make(map[string]*ExchangeInfo, len(exs))
		for _, ex := range exs {
			byId[ex.ExchangeId] = ex
		}
		e.lock.Lock()
		e.exchanges = byId
		e.lock.Unlock()
		want := map[string]bool{}
		for _, x := range listOption(e, banexg.OptExchanges, nil) {
			want[strings.ToUpper(strings.TrimSpace(x))] = true
		}
		result := make(banexg.MarketMap)
		for _, asset := range listOption(e, banexg.OptAssets, defAssets) {
			at := assetTypes[strings.TrimSpace(asset)]
			if at == "" {
				return nil, errs.NewMsg(errs.CodeParamInvalid, "saxo loads the assets %s and %s, got %q", banexg.AssetForex, banexg.AssetStock, asset)
			}
			args := utils.SafeParams(params)
			args["AssetTypes"], args["FieldGroups"] = at, "OrderSetting"
			rows, err := e.pages("FetchMarkets", MethodDetails, args, 400)
			if err != nil {
				return nil, err
			}
			items, infos, err := utils.DecodeRows[Details](rows)
			if err != nil {
				return nil, err
			}
			for i, d := range items {
				ex := byId[d.Exchange.ExchangeId]
				if at == atStock && len(want) > 0 && (ex == nil || !want[strings.ToUpper(ex.ExchangeId)] && !want[strings.ToUpper(ex.IsoMic)]) {
					continue
				}
				m := e.parseDetails(d, ex, result)
				if m != nil {
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

// segmentMic maps the market segments Saxo reports without a usable operating MIC to their exchange:
// the Stock Connect segments (ISO 10383: XSSC/XSEC belong to XSHG/XSHE) and Nasdaq Stockholm's expired XOME.
var segmentMic = map[string]string{"XSSC": "XSHG", "XSEC": "XSHE", "XOME": "XSTO", "SSME": "XSTO"}

// stockSymbol builds CODE.SUFFIX: the code is the part of the Saxo symbol before ':' (Hong Kong codes padded to
// 4 digits), the suffix the two letter market of the exchange MIC (the MIC itself for unknown exchanges).
func stockSymbol(d *Details, ex *ExchangeInfo) (code, suffix, mic, zone string) {
	code, saxoMic, _ := strings.Cut(d.Symbol, ":")
	if ex != nil {
		mic = ex.IsoMic
		if banexg.MicOf(mic) == nil && banexg.MicOf(ex.Mic) != nil {
			mic = ex.Mic // IsoMic is a market segment (MTAA, XTNX, ALXP ...), Mic the operating MIC
		}
	}
	if mic == "" {
		mic = strings.ToUpper(saxoMic)
	}
	if op, ok := segmentMic[mic]; ok {
		mic = op
	}
	suffix = mic
	if m := banexg.MicOf(mic); m != nil {
		suffix, zone = m.Suffix, m.TimeZone
	} else if ex != nil && len(ex.CountryCode) == 2 {
		suffix = strings.ToUpper(ex.CountryCode)
	}
	if suffix == "HK" && len(code) < 4 {
		if _, err := strconv.Atoi(code); err == nil {
			code = utils.PadZero(code, 4)
		}
	}
	if zone == "" {
		if tz := d.Exchange.TimeZoneId; tz != "" {
			if _, err := time.LoadLocation(tz); err == nil {
				zone = tz
			}
		}
	}
	return
}

var metals = map[string]bool{"XAU": true, "XAG": true, "XPT": true, "XPD": true}

// parseDetails converts instrument details to a market. Amounts are shares (stocks) or base currency units
// (forex); prices use the tick size, or the smallest tick of the price dependent scheme.
func (e *Saxo) parseDetails(d *Details, ex *ExchangeInfo, taken banexg.MarketMap) *banexg.Market {
	m := &banexg.Market{
		ID:           marketID(d.Uic, d.AssetType),
		Type:         banexg.MarketSpot,
		Spot:         true,
		Active:       d.IsTradable == nil || *d.IsTradable,
		ContractSize: 1,
		FeeSide:      "quote",
		Quote:        d.CurrencyCode,
		QuoteID:      d.CurrencyCode,
		Settle:       d.CurrencyCode,
		SettleID:     d.CurrencyCode,
	}
	switch d.AssetType {
	case atFxSpot:
		sym := d.Symbol // EURUSD
		if len(sym) != 6 {
			log.Debug("saxo skip unusual forex symbol", zap.String("symbol", sym))
			return nil
		}
		m.Base, m.Quote, m.Settle = sym[:3], sym[3:], sym[3:]
		m.QuoteID, m.SettleID = m.Quote, m.Quote
		m.Symbol, m.Margin = m.Base+"/"+m.Quote, true
		m.Asset = banexg.AssetForex
		if metals[m.Base] {
			m.Asset = banexg.AssetCFD
		}
		if ex != nil {
			m.ExgReal = ex.IsoMic
		}
	case atStock:
		code, suffix, mic, zone := stockSymbol(d, ex)
		m.Base, m.Asset, m.TimeZone = code, banexg.AssetStock, zone
		banexg.SetMic(m, mic) // ExgReal and the regular sessions when the MIC is known
		m.Stock = &banexg.StockSpec{LotSize: float64(d.LotSize), Fractional: d.FractionalMinimumLotSize > 0}
		switch d.LotSizeType { // what Saxo says about quantities that are not whole lots
		case "OddLotsNotAllowed":
			m.Rules = &banexg.TradeRules{OddLot: banexg.OddLotNone}
		case "BuyOnly": // whole lots to buy, odd lots can be sold
			m.Rules = &banexg.TradeRules{OddLot: banexg.OddLotSell}
		}
		m.Symbol = code + "." + suffix
		if _, dup := taken[m.Symbol]; dup { // the same code listed on two venues of one market
			m.Symbol = code + "." + mic
		}
	default:
		return nil
	}
	m.BaseID = m.Base
	m.SetName(banexg.LangEn, d.Description)
	m.Precision, m.Limits = precisionOf(d, e.fractional())
	m.Ticks = ticksOf(d.TickSizeScheme)
	return m
}

func minTick(d *Details) float64 {
	tick := float64(d.TickSize)
	if s := d.TickSizeScheme; s != nil {
		tick = float64(s.DefaultTickSize)
		for _, el := range s.Elements {
			if t := float64(el.TickSize); t > 0 && (tick <= 0 || t < tick) {
				tick = t
			}
		}
	}
	return tick
}

// fractional tells whether stock amounts may have decimals (option Fractional: the account must be enabled for
// fractional trading, else Saxo rejects them although AmountDecimals of the details says 4).
func (e *Saxo) fractional() bool { return utils.GetMapVal(e.Options, OptFractional, false) }

func precisionOf(d *Details, fractional bool) (*banexg.Precision, banexg.MarketLimits) {
	p := &banexg.Precision{ModePrice: banexg.PrecModeTickSize, Price: minTick(d)}
	if p.Price <= 0 {
		p.ModePrice = banexg.PrecModeDecimalPlace
		p.Price = float64(max(d.Format.OrderDecimals, d.Format.Decimals, 0))
	}
	decimals := max(d.AmountDecimals, 0)
	if d.AssetType == atStock && !fractional {
		decimals = 0
	}
	p.ModeAmount, p.Amount = banexg.PrecModeDecimalPlace, float64(decimals)
	if d.LotSizeType == "OddLotsNotAllowed" && d.LotSize > 1 {
		p.ModeAmount, p.Amount = banexg.PrecModeTickSize, float64(d.LotSize)
	}
	minAmt := float64(d.MinimumTradeSize)
	if d.LotSizeType == "BuyOnly" { // Stock Connect: whole lots (MinimumTradeSize 0) are required to buy, odd lots can be sold
		minAmt = max(minAmt, float64(d.LotSize))
	}
	lim := banexg.MarketLimits{Amount: banexg.LimitRange{Min: minAmt},
		Cost: banexg.LimitRange{Min: float64(d.MinimumOrderValue)}}
	if o := d.OrderSetting; o != nil {
		lim.Amount.Max = float64(o.MaxOrderSize)
		if o.MinOrderValue > 0 {
			lim.Cost.Min = float64(o.MinOrderValue)
		}
	}
	return p, lim
}

// ticksOf converts a Saxo tick scheme to Market.Ticks. HighPrice is the highest price of a band (inclusive, e.g.
// 0.9999), while Upto is exclusive: the next float above HighPrice keeps the boundary price in its band.
// DefaultTickSize applies above the last band.
func ticksOf(s *TickScheme) []banexg.PriceTick {
	if s == nil {
		return nil
	}
	res := make([]banexg.PriceTick, 0, len(s.Elements)+1)
	for _, el := range s.Elements {
		res = append(res, banexg.PriceTick{Upto: math.Nextafter(float64(el.HighPrice), math.Inf(1)), Tick: float64(el.TickSize)})
	}
	if s.DefaultTickSize > 0 {
		res = append(res, banexg.PriceTick{Tick: float64(s.DefaultTickSize)})
	}
	return res
}
