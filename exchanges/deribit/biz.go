package deribit

import (
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Deribit) Init() *errs.Error {
	err := e.Exchange.Init()
	if err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot, banexg.MarketLinear, banexg.MarketInverse, banexg.MarketOption}
	}
	e.ExgInfo.NoHoliday = true
	e.ExgInfo.FullDay = true
	e.MapApiError = mapError
	return nil
}

// signHTTP builds the deri-hmac-sha256 Authorization value. The signed text is
// ts \n nonce \n METHOD \n uri(path?query) \n body \n, HMAC-SHA256 hex with the client secret.
func signHTTP(id, secret, method, uri, body, nonce string, ts int64) (string, *errs.Error) {
	tsText := utils.FmtFloat(float64(ts))
	sig, err := utils.Signature(tsText+"\n"+nonce+"\n"+strings.ToUpper(method)+"\n"+uri+"\n"+body+"\n", secret, "hmac", "sha256", "hex")
	if err != nil {
		return "", err
	}
	return "deri-hmac-sha256 id=" + id + ",ts=" + tsText + ",nonce=" + nonce + ",sig=" + sig, nil
}

// signWs is the signature of a websocket public/auth client_signature grant: ts \n nonce \n data.
func signWs(secret string, ts int64, nonce, data string) (string, *errs.Error) {
	return utils.Signature(utils.FmtFloat(float64(ts))+"\n"+nonce+"\n"+data, secret, "hmac", "sha256", "hex")
}

// auth signs each private request on its own (no token state to keep or refresh), see readme.
func auth(r *banexg.Req) *errs.Error {
	if r.Creds == nil {
		return nil
	}
	value, err := signHTTP(r.Creds.ApiKey, r.Creds.Secret, r.Api.Method, r.PathQuery(), "", utils.UUID(16), r.TS)
	r.Header.Set("Authorization", value)
	return err
}

// unwrap returns the JSON-RPC result of a response, or its error.
func unwrap(_ *banexg.Entry, content string) (string, *errs.Error) {
	var rsp rpcRsp
	if err := utils.UnmarshalTo([]byte(content), &rsp); err != nil {
		return "", err
	}
	if rsp.Error != nil {
		return "", newRpcError(rsp.Error)
	}
	return string(rsp.Result), nil
}

// allMarkets lists every loaded market; GetCurMarkets only returns those of the default market type.
func (e *Deribit) allMarkets() []*banexg.Market {
	markets := e.GetMarkets()
	res := make([]*banexg.Market, 0, len(markets))
	for _, m := range markets {
		res = append(res, m)
	}
	return res
}

// apiCurrency is the `currency` filter value of a market in the by-currency endpoints: the settlement
// currency of derivatives (BTC, ETH, USDC) and the quote currency of spot pairs.
func apiCurrency(m *banexg.Market) string {
	if m.Spot {
		return m.Quote
	}
	return m.Settle
}

func apiKind(m *banexg.Market) string {
	switch {
	case m.Spot:
		return KindSpot
	case m.Option:
		return KindOption
	}
	return KindFuture
}

func makeFetchMarkets(e *Deribit) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		want := map[string]bool{}
		for _, mt := range marketTypes {
			want[mt] = true
		}
		var kinds []string
		if want[banexg.MarketSpot] {
			kinds = append(kinds, KindSpot)
		}
		if want[banexg.MarketLinear] || want[banexg.MarketInverse] {
			kinds = append(kinds, KindFuture)
		}
		if want[banexg.MarketOption] {
			kinds = append(kinds, KindOption)
		}
		result := make(banexg.MarketMap)
		for _, kind := range kinds {
			items, infos, err := utils.ListOf[Instrument](e.RequestData("FetchMarkets", MethodGetInstruments,
				map[string]interface{}{"currency": "any", "kind": kind}))
			if err != nil {
				return nil, err
			}
			for i, it := range items {
				m := parseInstrument(it)
				if !want[m.Type] {
					continue
				}
				m.Info = infos[i]
				result[m.Symbol] = m
			}
		}
		return result, nil
	}
}

// parseInstrument maps an instrument to a market. Amounts of every Deribit market are already in the unit
// the API takes (USD for inverse futures/perpetuals, base coin for linear and option contracts), so
// ContractSize is 1, the face value of one amount unit (1 USD for inverse), and the raw contract_size (10 USD
// for BTC, 1 for ETH) is kept in Info and Precision.Amount (the order step).
func parseInstrument(it *Instrument) *banexg.Market {
	m := &banexg.Market{
		ID:           it.InstrumentName,
		Base:         it.BaseCurrency,
		Quote:        it.CounterCurrency,
		BaseID:       it.BaseCurrency,
		QuoteID:      it.CounterCurrency,
		Active:       it.IsActive,
		Taker:        float64(it.TakerCommission),
		Maker:        float64(it.MakerCommission),
		ContractSize: 1,
		Created:      int64(it.CreationTimestamp),
		Precision: &banexg.Precision{
			Price:      float64(it.TickSize),
			ModePrice:  banexg.PrecModeTickSize,
			Amount:     float64(it.MinTradeAmount),
			ModeAmount: banexg.PrecModeTickSize,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(it.MinTradeAmount)},
			Leverage: banexg.LimitRange{Min: 1, Max: float64(it.MaxLeverage)},
		},
	}
	if it.Kind == KindSpot {
		m.Quote, m.QuoteID = it.QuoteCurrency, it.QuoteCurrency
		m.Symbol = m.Base + "/" + m.Quote
		m.Type, m.Spot, m.FeeSide = banexg.MarketSpot, true, "get"
		return m
	}
	inverse := it.InstrumentType == typeReversed
	m.Settle, m.SettleID = it.SettlementCurrency, it.SettlementCurrency
	m.Contract, m.Inverse, m.Linear = true, inverse, !inverse
	m.Type, m.FeeSide = banexg.MarketLinear, "quote"
	if inverse {
		m.Type, m.FeeSide = banexg.MarketInverse, "base"
	}
	m.Symbol = m.Base + "/" + m.Quote + ":" + m.Settle
	perp := it.SettlementPeriod == periodPerp
	if !perp {
		m.Expiry = int64(it.ExpirationTimestamp)
		m.ExpiryDatetime = utils.ISO8601(m.Expiry)
		m.Symbol += "-" + utils.YMD(m.Expiry, "", false)
	}
	switch it.Kind {
	case KindOption:
		m.Type, m.Option = banexg.MarketOption, true
		m.Strike = float64(it.Strike)
		m.OptionType = it.OptionType
		m.Exercise = banexg.ExerciseEuropean // Deribit options are European style and cash settled
		m.Rules = &banexg.TradeRules{Delivery: banexg.DeliveryCash}
		m.Symbol += "-" + utils.FmtFloat(m.Strike) + "-" + strings.ToUpper(it.OptionType[:1])
		m.FeeSide = "base"
	case KindFuture:
		m.Swap, m.Future = perp, !perp
	}
	return m
}

// tickFor returns the price tick at the given price: tick_size_steps raise the tick above price levels.
func tickFor(m *banexg.Market, price float64) float64 {
	tick := m.Precision.Price
	steps, _ := m.Info.Map()["tick_size_steps"].([]interface{})
	for _, s := range steps {
		step, _ := s.(map[string]interface{})
		above, _ := step["above_price"].(float64)
		if size, _ := step["tick_size"].(float64); price > above && size > 0 {
			tick = size
		}
	}
	return tick
}
