package kucoin

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *KuCoin) Init() *errs.Error {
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

func auth(r *banexg.Req) *errs.Error {
	if r.Api.Method == "POST" {
		r.Header.Set("Content-Type", "application/json")
	}
	if r.Creds == nil {
		return nil
	}
	ts := strconv.FormatInt(r.TS, 10)
	sign, err := signRequest(r.Creds.Secret, ts, r.Api.Method, r.PathQuery(), r.Body)
	if err != nil {
		return err
	}
	pass, err := signPassphrase(r.Creds.Secret, r.Creds.Password)
	if err != nil {
		return err
	}
	r.Header.Set("KC-API-KEY", r.Creds.ApiKey)
	r.Header.Set("KC-API-SIGN", sign)
	r.Header.Set("KC-API-TIMESTAMP", ts)
	r.Header.Set("KC-API-PASSPHRASE", pass)
	r.Header.Set("KC-API-KEY-VERSION", "2")
	return nil
}

func unwrap(_ *banexg.Entry, content string) (string, *errs.Error) {
	data, err := parseEnvelope(content)
	return string(data), err
}

func parseEnvelope(content string) (json.RawMessage, *errs.Error) {
	var rsp envelope
	if err := utils.UnmarshalString(content, &rsp, utils.JsonNumDefault); err != nil {
		return nil, errs.New(errs.CodeUnmarshalFail, err)
	}
	if rsp.Code != codeOK {
		return nil, newKuCoinError(rsp.Code, rsp.Msg)
	}
	return rsp.Data, nil
}

func makeFetchMarkets(e *KuCoin) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		result := make(banexg.MarketMap)
		wantFut, seen := false, map[string]bool{}
		for _, mt := range marketTypes {
			if seen[mt] {
				continue
			}
			seen[mt] = true
			switch mt {
			case banexg.MarketSpot:
				items, infos, err := banexg.RequestList[SpotSymbol](e.Exchange, "FetchMarkets", MethodSpotGetSymbols, nil)
				if err != nil {
					return nil, err
				}
				for i, it := range items {
					m := parseSpotSymbol(e, it)
					m.Info = infos[i]
					result[m.Symbol] = m
				}
			case banexg.MarketLinear, banexg.MarketInverse:
				wantFut = true
			}
		}
		if wantFut { // one request lists linear and inverse contracts
			items, infos, err := banexg.RequestList[Contract](e.Exchange, "FetchMarkets", MethodFutGetContracts, nil)
			if err != nil {
				return nil, err
			}
			for i, c := range items {
				if c.Type != contractPerp || !seen[contractType(c)] {
					continue
				}
				m := parseContract(e, c)
				m.Info = infos[i]
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

func contractType(c *Contract) string {
	if c.IsInverse {
		return banexg.MarketInverse
	}
	return banexg.MarketLinear
}

func tickRange(minV, maxV float64) banexg.LimitRange {
	return banexg.LimitRange{Min: minV, Max: maxV}
}

func parseSpotSymbol(e *KuCoin, s *SpotSymbol) *banexg.Market {
	base, quote := e.SafeCurrencyCode(s.BaseCurrency), e.SafeCurrencyCode(s.QuoteCurrency)
	def := e.Fees.Main
	return &banexg.Market{
		ID:      s.Symbol,
		Symbol:  base + "/" + quote,
		Base:    base,
		Quote:   quote,
		BaseID:  s.BaseCurrency,
		QuoteID: s.QuoteCurrency,
		Type:    banexg.MarketSpot,
		Spot:    true,
		Active:  s.EnableTrading,
		Taker:   def.Taker * float64(s.TakerFeeCoef),
		Maker:   def.Maker * float64(s.MakerFeeCoef),
		FeeSide: "get",
		Precision: &banexg.Precision{
			Price:      float64(s.PriceIncrement),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     float64(s.BaseIncrement),
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount: tickRange(float64(s.BaseMinSize), float64(s.BaseMaxSize)),
			Cost:   tickRange(max(float64(s.QuoteMinSize), float64(s.MinFunds)), float64(s.QuoteMaxSize)),
		},
	}
}

// parseContract builds a perpetual market. Orders are sized in lots: a linear lot holds `multiplier` base
// units (ContractSize), an inverse lot is worth 1 USD (ContractSize 1, amounts of inverse markets are lot counts).
func parseContract(e *KuCoin, c *Contract) *banexg.Market {
	base, quote := e.SafeCurrencyCode(c.BaseCurrency), e.SafeCurrencyCode(c.QuoteCurrency)
	settle := e.SafeCurrencyCode(c.SettleCurrency)
	linear := !c.IsInverse
	cs, feeSide := float64(c.Multiplier), "quote"
	if !linear || cs <= 0 {
		cs, feeSide = 1, "base"
	}
	lot := float64(c.LotSize)
	if lot <= 0 {
		lot = 1
	}
	return &banexg.Market{
		ID:           c.Symbol,
		Symbol:       base + "/" + quote + ":" + settle,
		Base:         base,
		Quote:        quote,
		Settle:       settle,
		BaseID:       c.BaseCurrency,
		QuoteID:      c.QuoteCurrency,
		SettleID:     c.SettleCurrency,
		Type:         contractType(c),
		Swap:         true,
		Contract:     true,
		Linear:       linear,
		Inverse:      !linear,
		ContractSize: cs,
		Active:       c.Status == "Open",
		Taker:        float64(c.TakerFeeRate),
		Maker:        float64(c.MakerFeeRate),
		FeeSide:      feeSide,
		Precision: &banexg.Precision{
			Price:      float64(c.TickSize),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     lot * cs,
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   tickRange(lot*cs, float64(c.MaxOrderQty)*cs),
			Leverage: tickRange(1, float64(c.MaxLeverage)),
			Price:    tickRange(0, float64(c.MaxPrice)),
		},
		Created: int64(c.FirstOpenDate),
	}
}

// splitKey splits a "<topic>:<arg>" websocket key.
func splitKey(key string) (string, string) {
	topic, arg, _ := strings.Cut(key, wsKeySep)
	return topic, arg
}
