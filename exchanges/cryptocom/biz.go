package cryptocom

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Cryptocom) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot, banexg.MarketLinear}
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapError
	e.MapRiskyError = mapRiskyError
	return nil
}

// nextID returns a request id that is unique and grows with time (the API takes any non negative int64).
func (e *Cryptocom) nextID() int64 {
	for {
		old := e.reqID.Load()
		next := max(old+1, e.VenueMilliSeconds()*1000)
		if e.reqID.CompareAndSwap(old, next) {
			return next
		}
	}
}

// paramString builds the signed text of params: keys sorted, each key followed by its value; nested objects
// and arrays are expanded recursively, null is "null".
func paramString(v interface{}) string {
	var sb strings.Builder
	writeParam(&sb, v)
	return sb.String()
}

func writeParam(sb *strings.Builder, v interface{}) {
	switch t := v.(type) {
	case map[string]interface{}:
		keys := slices.Sorted(maps.Keys(t))
		for _, k := range keys {
			sb.WriteString(k)
			writeParam(sb, t[k])
		}
	case []interface{}:
		for _, it := range t {
			writeParam(sb, it)
		}
	case []string:
		for _, it := range t {
			sb.WriteString(it)
		}
	case string:
		sb.WriteString(t)
	case nil:
		sb.WriteString("null")
	case float64:
		sb.WriteString(utils.FmtFloat(t))
	case bool:
		sb.WriteString(strconv.FormatBool(t))
	default:
		sb.WriteString(toText(t))
	}
}

func toText(v interface{}) string {
	if raw, err := json.Marshal(v); err == nil {
		return strings.Trim(string(raw), `"`)
	}
	return ""
}

// sign returns the hex HMAC-SHA256 of method + id + api_key + paramString + nonce.
func sign(secret, method string, id int64, apiKey string, params map[string]interface{}, nonce int64) (string, *errs.Error) {
	text := method + strconv.FormatInt(id, 10) + apiKey + paramString(params) + strconv.FormatInt(nonce, 10)
	return utils.Signature(text, secret, "hmac", "sha256", "hex")
}

// normParams turns float values into plain decimal strings: all numbers of a request are sent as strings.
func normParams(params map[string]interface{}) map[string]interface{} {
	res := make(map[string]interface{}, len(params))
	for k, v := range params {
		if f, ok := v.(float64); ok {
			v = utils.FmtFloat(f)
		}
		res[k] = v
	}
	return res
}

// requestBody builds the signed JSON body of a private call.
func (e *Cryptocom) requestBody(creds *banexg.Credential, method string, params map[string]interface{}) (string, *errs.Error) {
	id, nonce := e.nextID(), e.VenueMilliSeconds()
	params = normParams(params)
	sig, err := sign(creds.Secret, method, id, creds.ApiKey, params, nonce)
	if err != nil {
		return "", err
	}
	body, err2 := utils.MarshalString(map[string]interface{}{
		"id": id, "method": method, "api_key": creds.ApiKey, "params": params, "nonce": nonce, "sig": sig,
	})
	if err2 != nil {
		return "", errs.New(errs.CodeMarshalFail, err2)
	}
	return body, nil
}

// auth replaces the body of private calls with the signed request; public calls are plain GETs.
func (e *Cryptocom) auth(r *banexg.Req) *errs.Error {
	if r.Creds == nil {
		return nil
	}
	body, err := e.requestBody(r.Creds, r.Api.Path, r.Params)
	r.Body = body
	r.Header.Set("Content-Type", "application/json")
	return err
}

// unwrap returns the result of a successful reply; some failures arrive with HTTP 200.
func unwrap(_ *banexg.Entry, content string) (string, *errs.Error) {
	var rsp rspHead
	if err := utils.UnmarshalTo([]byte(content), &rsp); err != nil {
		return "", err
	}
	if rsp.Code != 0 {
		return "", newCodeError(int(rsp.Code), rsp.Message)
	}
	return string(rsp.Result), nil
}

// requestList returns the rows of result.data.
func requestList[T any](e *Cryptocom, caller, method string, params map[string]interface{}) ([]*T, []*banexg.Info, *errs.Error) {
	raw, err := e.RequestData(caller, method, params)
	if err != nil {
		return nil, nil, err
	}
	var res dataRsp
	if err = utils.UnmarshalTo(raw, &res); err != nil {
		return nil, nil, err
	}
	return utils.DecodeRows[T](res.Data)
}

// allMarkets lists every loaded market; GetCurMarkets only returns those of the default market type.
func (e *Cryptocom) allMarkets() []*banexg.Market {
	return slices.Collect(maps.Values(e.GetMarkets()))
}

func makeFetchMarkets(e *Cryptocom) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		want := map[string]bool{}
		for _, mt := range marketTypes {
			want[mt] = true
		}
		items, infos, err := requestList[Instrument](e, "FetchMarkets", MethodGetInstruments, nil)
		if err != nil {
			return nil, err
		}
		result := make(banexg.MarketMap)
		for i, it := range items {
			m := parseInstrument(it)
			if m == nil || !want[m.Type] {
				continue
			}
			m.Info = infos[i]
			result[m.Symbol] = m
		}
		return result, nil
	}
}

// parseInstrument maps an instrument to a market; nil for unknown instrument types. Quantities are in base
// units (contract_size is 1 for every contract), perpetuals and futures are linear and settle in the quote currency.
func parseInstrument(it *Instrument) *banexg.Market {
	m := &banexg.Market{
		ID:           it.Symbol,
		Base:         it.BaseCcy,
		Quote:        it.QuoteCcy,
		BaseID:       it.BaseCcy,
		QuoteID:      it.QuoteCcy,
		Active:       it.Tradable,
		ContractSize: 1,
		Margin:       it.MarginBuy || it.MarginSell,
		Precision: &banexg.Precision{
			Price:      float64(it.PriceTick),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     float64(it.QtyTick),
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(it.QtyTick)},
			Leverage: banexg.LimitRange{Min: 1, Max: float64(it.MaxLeverage)},
		},
	}
	m.Symbol = m.Base + "/" + m.Quote
	if it.InstType == instSpot {
		m.Type, m.Spot, m.FeeSide = banexg.MarketSpot, true, "get"
		return m
	}
	if it.InstType != instPerp && it.InstType != instFuture {
		return nil
	}
	if it.ContractSize > 0 {
		m.ContractSize = float64(it.ContractSize)
	}
	m.Settle, m.SettleID = m.Quote, m.QuoteID
	m.Contract, m.Linear, m.Type, m.FeeSide = true, true, banexg.MarketLinear, "quote"
	m.Symbol += ":" + m.Settle
	if it.InstType == instPerp {
		m.Swap = true
	} else {
		m.Future = true
		m.Expiry = int64(it.ExpiryMs)
		m.ExpiryDatetime = utils.ISO8601(m.Expiry)
		m.Symbol += "-" + utils.YMD(m.Expiry, "", false)
	}
	if it.ProductType != "" && it.ProductType != productCrypto {
		m.Asset = banexg.AssetCFD
	}
	return m
}
