package coinbase

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Coinbase) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot}
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapApiError
	return nil
}

// split leaves every parameter to auth: GET encodes them itself ([]string repeats the key).
func split(_ *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	return nil, params
}

func auth(r *banexg.Req) *errs.Error {
	if r.Api.Method == "GET" {
		r.Query, r.Body = utils.EncodeQuery(r.Params), ""
		r.Header.Del("Content-Type")
		if r.Creds == nil {
			r.Header.Set("Cache-Control", "no-cache") // public responses are otherwise cached for 1s
		}
	}
	if r.Creds == nil {
		return nil
	}
	parsed, err := url.Parse(r.Url)
	if err != nil {
		return errs.New(errs.CodeInvalidRequest, err)
	}
	token, err2 := buildJWT(r.Creds.ApiKey, r.Creds.Secret, r.Api.Method+" "+parsed.Host+parsed.Path, time.UnixMilli(r.TS))
	if err2 != nil {
		return err2
	}
	r.Header.Set("Authorization", "Bearer "+token)
	return nil
}

func newClientOrderID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80 // UUIDv4
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func makeFetchMarkets(e *Coinbase) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		for _, mt := range marketTypes {
			if mt != banexg.MarketSpot {
				continue
			}
			// market/products lists every SPOT product at once and needs no authentication
			res, _, err := banexg.RequestItem[struct {
				Products json.RawMessage `json:"products"`
			}](e.Exchange, "FetchMarkets", MethodGetProducts, nil)
			if err != nil {
				return nil, err
			}
			items, infos, err := utils.DecodeList[Product](res.Products)
			if err != nil {
				return nil, err
			}
			for i, p := range items {
				if p.ProductType != "" && p.ProductType != spotProdType {
					continue
				}
				m := parseProduct(e, p)
				m.Info = infos[i]
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

func parseProduct(e *Coinbase, p *Product) *banexg.Market {
	base, quote := e.SafeCurrencyCode(p.BaseCurrencyId), e.SafeCurrencyCode(p.QuoteCurrencyId)
	tick := float64(p.PriceIncrement)
	if tick <= 0 {
		tick = float64(p.QuoteIncrement)
	}
	return &banexg.Market{
		ID:      p.ProductId,
		Symbol:  base + "/" + quote,
		Base:    base,
		Quote:   quote,
		BaseID:  p.BaseCurrencyId,
		QuoteID: p.QuoteCurrencyId,
		Type:    banexg.MarketSpot,
		Spot:    true,
		Active:  p.Status == "online" && !p.IsDisabled && !p.TradingDisabled && !p.ViewOnly && !p.CancelOnly,
		Taker:   e.Fees.Main.Taker,
		Maker:   e.Fees.Main.Maker,
		FeeSide: "quote",
		Precision: &banexg.Precision{
			Price:      tick,
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     float64(p.BaseIncrement),
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: float64(p.BaseMinSize), Max: float64(p.BaseMaxSize)},
			Cost:   banexg.LimitRange{Min: float64(p.QuoteMinSize), Max: float64(p.QuoteMaxSize)},
		},
	}
}

func msToRFC3339(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
}
