package gate

import (
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

func (e *Gate) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = banexg.DefaultCareMarkets()
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapApiError
	return nil
}

// split renames ParamAccountType to Gate's own `account` field (the credential account is popped by then) and
// moves the keys listed in priv from the body of a POST/PUT/PATCH to the query.
func split(api *banexg.Entry, params map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	if v, ok := params[banexg.ParamAccountType]; ok {
		delete(params, banexg.ParamAccountType)
		params["account"] = v
	}
	query, body := banexg.SplitByMethod(api, params)
	if keys, ok := api.More["query"].([]string); ok {
		query = map[string]interface{}{}
		for _, k := range keys {
			if v, ok := body[k]; ok {
				query[k] = v
				delete(body, k)
			}
		}
	}
	return query, body
}

func auth(r *banexg.Req) *errs.Error {
	if r.Creds == nil {
		return nil
	}
	ts := r.TS / 1000
	sign, err := signRequest(r.Creds.Secret, r.Api.Method, r.Path(), r.Query, r.Body, ts)
	if err != nil {
		return err
	}
	r.Header.Set("KEY", r.Creds.ApiKey)
	r.Header.Set("Timestamp", strconv.FormatInt(ts, 10))
	r.Header.Set("SIGN", sign)
	return nil
}

// notServed reports market types the testnet does not serve: /futures/btc answers 404 there.
func (e *Gate) notServed(marketType string) bool {
	return marketType == banexg.MarketInverse && e.Hosts.TestNet
}

func makeFetchMarkets(e *Gate) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		seen := map[string]bool{}
		for _, mt := range marketTypes {
			if seen[mt] {
				continue
			}
			seen[mt] = true
			if e.notServed(mt) {
				continue
			}
			switch mt {
			case banexg.MarketSpot:
				pairs, _, err := banexg.RequestList[SpotPair](e.Exchange, "FetchMarkets", MethodSpotGetPairs, nil)
				if err != nil {
					return nil, err
				}
				for _, p := range pairs {
					m := parseSpotPair(e, p)
					result[m.Symbol] = m
				}
			case banexg.MarketLinear, banexg.MarketInverse:
				settle, _ := settleOfType(mt)
				items, infos, err := banexg.RequestList[Contract](e.Exchange, "FetchMarkets", MethodFutGetContracts, map[string]interface{}{"settle": settle})
				if err != nil {
					return nil, err
				}
				for i, c := range items {
					m := parseContract(e, c, mt)
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			}
		}
		return result, nil
	}
}

func parseSpotPair(e *Gate, p *SpotPair) *banexg.Market {
	base, quote := e.SafeCurrencyCode(p.Base), e.SafeCurrencyCode(p.Quote)
	fee := float64(p.Fee) / 100
	return &banexg.Market{
		ID:      p.Id,
		Symbol:  base + "/" + quote,
		Base:    base,
		Quote:   quote,
		BaseID:  p.Base,
		QuoteID: p.Quote,
		Type:    banexg.MarketSpot,
		Spot:    true,
		Active:  p.TradeStatus == "tradable",
		Taker:   fee,
		Maker:   fee,
		FeeSide: "get",
		Precision: &banexg.Precision{
			Price:      float64(p.Precision),
			ModePrice:  banexg.PrecModeDecimalPlace,
			Amount:     float64(p.AmountPrecision),
			ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: float64(p.MinBaseAmount)},
			Cost:   banexg.LimitRange{Min: float64(p.MinQuoteAmount), Max: float64(p.MaxQuoteAmount)},
		},
		Created: int64(p.BuyStart) * 1000,
	}
}

// parseContract builds a perpetual market. Linear (USDT) contracts hold quanto_multiplier base units per
// contract; inverse (BTC) contracts are denominated in quote (USD) per contract, so ContractSize is 1 and
// amounts of inverse markets are contract counts.
func parseContract(e *Gate, c *Contract, marketType string) *banexg.Market {
	baseID, quoteID, _ := strings.Cut(c.Name, "_")
	base, quote := e.SafeCurrencyCode(baseID), e.SafeCurrencyCode(quoteID)
	linear := marketType == banexg.MarketLinear
	settle, feeSide, cs := quote, "quote", float64(c.QuantoMultiplier)
	if !linear || cs <= 0 {
		cs = 1
	}
	if !linear {
		settle, feeSide = base, "base"
	}
	step := cs // smallest order step in base units: one contract, or order_size_min for enable_decimal contracts
	if c.EnableDecimal && c.OrderSizeMin > 0 {
		step = float64(c.OrderSizeMin) * cs
	}
	return &banexg.Market{
		ID:           c.Name,
		Symbol:       base + "/" + quote + ":" + settle,
		Base:         base,
		Quote:        quote,
		Settle:       settle,
		BaseID:       baseID,
		QuoteID:      quoteID,
		SettleID:     settle,
		Type:         marketType,
		Swap:         true,
		Contract:     true,
		Linear:       linear,
		Inverse:      !linear,
		ContractSize: cs,
		Active:       c.Status == "trading" && !c.InDelisting,
		Taker:        float64(c.TakerFeeRate),
		Maker:        float64(c.MakerFeeRate),
		FeeSide:      feeSide,
		Precision: &banexg.Precision{
			Price:      float64(c.OrderPriceRound),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     step,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(c.OrderSizeMin) * cs, Max: float64(c.OrderSizeMax) * cs},
			Leverage: banexg.LimitRange{Min: float64(c.LeverageMin), Max: float64(c.LeverageMax)},
		},
		Created: secToMs(c.CreateTime),
	}
}
