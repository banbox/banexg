package oanda

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Oanda) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot} // forex and CFDs are all margin traded "spot" instruments
	}
	e.MapApiError = mapApiError
	return nil
}

// auth adds the Bearer token (Credential.ApiKey); the account id travels as the accountID path param.
func auth(r *banexg.Req) *errs.Error {
	r.Header.Del("Accept")
	r.Header.Set("Authorization", "Bearer "+r.Creds.ApiKey)
	r.Header.Set("Accept-Datetime-Format", "UNIX")
	return nil
}

// accountID returns the OANDA account id of a credential account, discovering it from the token when unset.
func (e *Oanda) accountID(accName string) (string, string, *errs.Error) {
	accName, creds, err := e.GetAccountCreds(accName)
	if err != nil {
		return "", "", err
	}
	e.uidLock.Lock()
	defer e.uidLock.Unlock()
	if creds.UID != "" {
		return accName, creds.UID, nil
	}
	raw, err := e.call("accountID", MethodAccounts, map[string]interface{}{banexg.ParamAccount: accName}, false)
	if err != nil {
		return "", "", err
	}
	var rsp struct {
		Accounts []struct {
			ID string `json:"id"`
		} `json:"accounts"`
	}
	if err_ := json.Unmarshal(raw, &rsp); err_ != nil {
		return "", "", errs.New(errs.CodeUnmarshalFail, err_)
	}
	if len(rsp.Accounts) != 1 {
		return "", "", errs.NewMsg(errs.CodeParamRequired, "token has %d accounts, set Credential.UID (option %q)", len(rsp.Accounts), banexg.OptUID)
	}
	creds.UID = rsp.Accounts[0].ID
	return accName, creds.UID, nil
}

// call requests an endpoint and returns the raw JSON body. withAcc fills the accountID path param.
func (e *Oanda) call(caller, method string, params map[string]interface{}, withAcc bool) (json.RawMessage, *errs.Error) {
	args := utils.SafeParams(params)
	if withAcc {
		accName, id, err := e.accountID(e.GetAccName(args))
		if err != nil {
			return nil, err
		}
		args[banexg.ParamAccount], args["accountID"] = accName, id
	}
	return e.RequestData(caller, method, args)
}

// get is call for account scoped endpoints, decoding the body into out.
func (e *Oanda) get(caller, method string, params map[string]interface{}, out interface{}) *errs.Error {
	raw, err := e.call(caller, method, params, true)
	if err != nil {
		return err
	}
	return utils.UnmarshalTo(raw, out)
}

// fmtTime formats unix milliseconds as OANDA UNIX DateTime (seconds with fraction).
func fmtTime(ms int64) string { return strconv.FormatFloat(float64(ms)/1000, 'f', 3, 64) }

// symbolOf maps an OANDA instrument name to the banexg symbol (EUR_USD -> EUR/USD).
func (e *Oanda) symbolOf(id string) string {
	if m := e.MarketByID(id, banexg.MarketSpot); m != nil {
		return m.Symbol
	}
	return strings.Replace(id, "_", "/", 1)
}

func makeFetchMarkets(e *Oanda) banexg.FuncFetchMarkets {
	return func(marketTypes []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		var rsp struct {
			Instruments []json.RawMessage `json:"instruments"`
		}
		if err := e.get("FetchMarkets", MethodInstruments, params, &rsp); err != nil {
			return nil, err
		}
		items, infos, err := utils.DecodeRows[Instrument](rsp.Instruments)
		if err != nil {
			return nil, err
		}
		result := make(banexg.MarketMap, len(items))
		for i, it := range items {
			m := parseInstrument(it)
			m.Info = infos[i]
			result[m.Symbol] = m
		}
		return result, nil
	}
}

// parseInstrument builds a margin traded spot market. Amounts are base currency units (CFDs: contracts of
// one underlying unit); precision comes from tradeUnitsPrecision / displayPrecision, leverage from marginRate.
func parseInstrument(it *Instrument) *banexg.Market {
	base, quote, _ := strings.Cut(it.Name, "_")
	asset := banexg.AssetForex
	if it.Type != "CURRENCY" {
		asset = banexg.AssetCFD // CFD and METAL
	}
	maxLvg := 0.0
	if it.MarginRate > 0 {
		maxLvg = math.Round(1/float64(it.MarginRate)*100) / 100
	}
	var margin *banexg.MarginSpec
	if rate := float64(it.MarginRate); rate > 0 { // the rate of this account for the instrument, the same for both sides
		margin = &banexg.MarginSpec{InitLong: rate, InitShort: rate, Source: banexg.MarginSourceAccount}
	}
	return &banexg.Market{
		MarginSpec: margin,
		// every OANDA instrument is traded in signed units: a sell order without a long position opens a short one
		Rules:        &banexg.TradeRules{ShortSell: banexg.TriYes},
		ID:           it.Name,
		Symbol:       base + "/" + quote,
		Base:         base,
		Quote:        quote,
		Settle:       quote, // profit and loss accrue in the quote currency (the account converts them to its home currency)
		BaseID:       base,
		QuoteID:      quote,
		SettleID:     quote,
		Type:         banexg.MarketSpot,
		Asset:        asset,
		Spot:         true,
		Margin:       true,
		Active:       true,
		ContractSize: 1,
		MarginRate:   float64(it.MarginRate),
		Forex:        &banexg.ForexSpec{PipSize: math.Pow10(it.PipLocation)},
		FeeSide:      "quote",
		Precision: &banexg.Precision{
			Price:      float64(it.DisplayPrecision),
			ModePrice:  banexg.PrecModeDecimalPlace,
			Amount:     float64(it.TradeUnitsPrecision),
			ModeAmount: banexg.PrecModeDecimalPlace,
		},
		Limits: banexg.MarketLimits{
			Amount:   banexg.LimitRange{Min: float64(it.MinimumTradeSize), Max: float64(it.MaximumOrderUnits)},
			Leverage: banexg.LimitRange{Min: 1, Max: maxLvg},
		},
	}
}

// GetLeverage returns the maximum leverage 1/marginRate of the instrument (the account margin rate may be lower).
func (e *Oanda) GetLeverage(symbol string, notional float64, account string) (float64, float64) {
	m, ok := e.GetMarketBy(symbol)
	if !ok {
		return 0, 0
	}
	return m.Limits.Leverage.Max, m.Limits.Leverage.Max
}
