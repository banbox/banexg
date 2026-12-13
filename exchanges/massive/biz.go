package massive

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// paramNextURL carries a next_url link to Sign; it replaces the endpoint url and query.
const paramNextURL = "nextUrl"

func (e *Massive) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot}
	}
	e.MapApiError = mapApiError
	e.feed = utils.GetMapVal(e.Options, banexg.OptFeed, FeedRealtime)
	e.types = utils.GetMapVal(e.Options, OptTypes, "")
	if e.types == "" {
		var types []string
		for _, asset := range utils.GetMapVal(e.Options, banexg.OptAssets, []string{banexg.AssetStock, banexg.AssetETF}) {
			if assetTypes[asset] == "" {
				return errs.NewMsg(errs.CodeParamInvalid, "massive lists %s and %s, not %q", banexg.AssetStock, banexg.AssetETF, asset)
			}
			types = append(types, assetTypes[asset])
		}
		e.types = strings.Join(types, ",")
	}
	return nil
}

// makeSign builds GET requests with the key in the Authorization header (the documented alternative, the apiKey
// query parameter, would leak the key into logs and next_url links).
func makeSign(e *Massive) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		params := utils.SafeParams(args)
		accID := e.PopAccName(params)
		fail := func(err *errs.Error) *banexg.HttpReq { return &banexg.HttpReq{Error: err, Private: true} }
		reqUrl := api.Url
		if next, ok := params[paramNextURL].(string); ok {
			reqUrl, params = next, nil
		} else if filled, err := utils.FillPath(api.Url, params); err != nil {
			return fail(err)
		} else {
			reqUrl = filled
		}
		accID, creds, err := e.GetAccountCreds(accID)
		if err != nil {
			return fail(err)
		}
		if query := utils.UrlEncodeMap(params, true); query != "" {
			reqUrl += "?" + query
		}
		headers := http.Header{}
		headers.Set("Accept", "application/json")
		headers.Set("Authorization", "Bearer "+creds.ApiKey)
		return &banexg.HttpReq{AccName: accID, Url: reqUrl, Method: api.Method, Headers: headers, Private: true}
	}
}

// mapApiError turns failed responses ({"status":"ERROR","error":"..."} or {"status":"NOT_AUTHORIZED","message":"..."}).
func mapApiError(api *banexg.Entry, status int, content string) *errs.Error {
	var rsp struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = utils.UnmarshalString(content, &rsp, utils.JsonNumDefault)
	msg := rsp.Error + rsp.Message
	code := banexg.DataStatusCode(status) // 403: the plan does not include the data
	if code == 0 || msg == "" && status != http.StatusTooManyRequests {
		return nil // let the shared HTTP status mapping decide
	}
	return errs.NewMsg(code, "%s", msg)
}

// pages calls an endpoint and follows next_url until onPage reports stop or there is no next page.
func (e *Massive) pages(caller, method string, params map[string]interface{}, onPage func(rows []json.RawMessage) (stop bool, err *errs.Error)) *errs.Error {
	args := params
	for {
		content, err := e.CallApi(caller, method, args)
		if err != nil {
			return err
		}
		var pg page[json.RawMessage]
		if err = utils.UnmarshalTo([]byte(content), &pg); err != nil {
			return err
		}
		if stop, err := onPage(pg.Results); err != nil || stop || pg.NextURL == "" {
			return err
		}
		next, err := e.requestURL(pg.NextURL)
		if err != nil {
			return err
		}
		args = banexg.AccParams(params, paramNextURL, next)
	}
}

// fetchRows collects every record of a paged endpoint as typed values plus the raw maps, stopping once want (>0) are found.
func fetchRows[T any](e *Massive, caller, method string, params map[string]interface{}, want int) ([]*T, []*banexg.Info, *errs.Error) {
	var items []*T
	var infos []*banexg.Info
	err := e.pages(caller, method, params, func(rows []json.RawMessage) (bool, *errs.Error) {
		its, ifs, err := utils.DecodeRows[T](rows)
		items, infos = append(items, its...), append(infos, ifs...)
		return want > 0 && len(items) >= want, err
	})
	return items, infos, err
}

func makeFetchMarkets(e *Massive) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		symbols := utils.GetMapVal(params, banexg.ParamSymbols, []string(nil))
		if len(symbols) == 0 {
			symbols = utils.GetMapVal(e.Options, banexg.OptSymbols, []string(nil))
		}
		var queries []map[string]interface{}
		base := map[string]interface{}{"market": "stocks", "locale": "us", "active": true, "limit": 1000, "sort": "ticker", "order": "asc"}
		for _, sym := range symbols {
			queries = append(queries, banexg.AccParams(params, "ticker", strings.TrimSuffix(sym, symbolSuffix), "market", "stocks"))
		}
		if len(symbols) == 0 {
			for _, typ := range strings.Split(e.types, ",") {
				q := banexg.AccParams(params, "type", strings.TrimSpace(typ))
				for k, v := range base {
					q[k] = v
				}
				queries = append(queries, q)
			}
		}
		for _, q := range queries {
			items, infos, err := fetchRows[RefTicker](e, "FetchMarkets", MethodGetTickers, q, 0)
			if err != nil {
				return nil, err
			}
			for i, t := range items {
				m := parseTicker(t)
				m.Info = infos[i]
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

// parseTicker builds a US stock or ETF market. Orders are not placed here, so the amount step is a whole share
// and the price tick the cent (sub-dollar prices trade in 4 decimals).
func parseTicker(t *RefTicker) *banexg.Market {
	asset := banexg.AssetStock
	if etfTypes[t.Type] {
		asset = banexg.AssetETF
	}
	m := &banexg.Market{
		ID:       t.Ticker,
		Symbol:   symbolOf(t.Ticker),
		Base:     t.Ticker,
		Quote:    usdCode,
		Settle:   usdCode,
		BaseID:   t.Ticker,
		QuoteID:  usdCode,
		SettleID: usdCode,
		Type:     banexg.MarketSpot,
		Asset:    asset,
		Spot:     true,
		Active:   t.Active,
		FeeSide:  "quote",
		Precision: &banexg.Precision{
			Price:      0.01,
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     1,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: 1},
		},
	}
	m.SetName(banexg.LangEn, t.Name)
	banexg.SetMic(m, "XNYS") // zone of every US venue
	m.Sessions = usSessions  // with the extended and overnight sessions
	m.ExgReal = t.PrimaryExchange
	return m
}
