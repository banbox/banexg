package longbridge

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

func (e *Longbridge) Init() *errs.Error {
	if err := e.Exchange.Init(); err != nil {
		return err
	}
	if len(e.CareMarkets) == 0 {
		e.CareMarkets = []string{banexg.MarketSpot}
	}
	e.MapApiError = mapApiError
	return nil
}

// request refreshes the access token when due, calls the endpoint and retries once after a token-expired error.
func (e *Longbridge) request(method string, params map[string]interface{}) (json.RawMessage, *errs.Error) {
	acc := e.GetAccName(params)
	if err := e.ensureToken(acc, false); err != nil {
		return nil, err
	}
	data, err := e.RequestData(method, method, params)
	if err != nil && err.Code == errs.CodeUnauthorized && e.Apis[method].Auth {
		if err2 := e.ensureToken(acc, true); err2 == nil {
			return e.RequestData(method, method, params)
		}
	}
	return data, err
}

func requestTo[T any](e *Longbridge, method string, params map[string]interface{}) (*T, *errs.Error) {
	raw, err := e.request(method, params)
	if err != nil {
		return nil, err
	}
	var out T
	return &out, utils.UnmarshalTo(raw, &out)
}

// --- markets ---

// makeFetchMarkets loads static info of the symbols listed in params["symbols"] / Options["Symbols"].
// Longbridge has no list-all endpoint: other symbols are loaded on first use (see ensureMarkets).
func makeFetchMarkets(e *Longbridge) banexg.FuncFetchMarkets {
	return func(_ []string, params map[string]interface{}) (banexg.MarketMap, *errs.Error) {
		symbols := utils.GetMapVal(params, banexg.ParamSymbols, []string(nil))
		if len(symbols) == 0 {
			symbols = utils.GetMapVal(e.Options, banexg.OptSymbols, []string(nil))
		}
		res := banexg.MarketMap{}
		if len(symbols) == 0 || e.DefAccName == "" && len(e.Accounts) == 0 {
			return res, nil
		}
		items, err := e.fetchStatic(e.GetAccName(params), symbols)
		for _, m := range items {
			res[m.Symbol] = m
		}
		return res, err
	}
}

// fetchStatic queries static info (quote cmd 10) in batches of 500 and builds markets.
func (e *Longbridge) fetchStatic(acc string, symbols []string) ([]*banexg.Market, *errs.Error) {
	var res []*banexg.Market
	for i := 0; i < len(symbols); i += 500 {
		batch := symbols[i:min(i+500, len(symbols))]
		lbs := make([]string, len(batch))
		for j, s := range batch {
			lbs[j] = toLB(s)
		}
		body, err := e.quoteCall(acc, qcmdStatic, pbEnc{}.strs(1, lbs...))
		if err != nil {
			return res, err
		}
		start := len(res)
		for _, m := range pbDecode(body).msgs(1) {
			res = append(res, parseStatic(m))
		}
		e.addExtSessions(acc, res[start:])
	}
	return res, nil
}

func parseStatic(m pbMsg) *banexg.Market {
	lb := m.str(1)
	code, mkt := splitSymbol(lb)
	std := toStd(lb)
	stdCode, _ := splitSymbol(std)
	cur := m.str(7)
	board := m.str(17)
	asset := banexg.AssetStock
	if strings.HasSuffix(board, "IX") || strings.HasSuffix(board, "DJI") || strings.HasSuffix(board, "NSDQ") ||
		board == "HKHS" || board == "STI" || strings.HasSuffix(board, "Sector") || strings.HasPrefix(lb, ".") {
		asset = banexg.AssetIndex
	}
	mic := micOf[m.str(6)]
	if mic == "" && mkt != "US" && mkt != "CN" {
		mic = marketMIC[mkt]
	}
	lot := float64(m.int(8))
	if lot <= 0 {
		lot = 1
	}
	info := map[string]interface{}{"symbol": lb, "name_cn": m.str(2), "name_en": m.str(3), "name_hk": m.str(4),
		"listing_date": m.str(5), "exchange": m.str(6), "currency": cur, "lot_size": lot, "board": board,
		"total_shares": m.int(9), "circulating_shares": m.int(10)}
	var created int64
	if t, err := time.Parse("20060102", m.str(5)); err == nil {
		created = t.UnixMilli()
	}
	mk := &banexg.Market{
		ID: lb, Symbol: std, Base: stdCode, BaseID: code, Quote: cur, QuoteID: cur, Settle: cur, SettleID: cur,
		Type: banexg.MarketSpot, Asset: asset, Spot: true, Active: true, Created: created,
		FeeSide: "quote", Info: banexg.InfoOf(info),
		Names: banexg.NamesOf(banexg.LangZh, m.str(2), banexg.LangEn, m.str(3), banexg.LangZhHK, m.str(4)),
		Precision: &banexg.Precision{
			Price: marketTick[mkt], ModePrice: banexg.PrecModeTickSize,
			Amount: 1, ModeAmount: banexg.PrecModeTickSize, // shares; the board lot is Stock.LotSize
		},
		Limits: banexg.MarketLimits{
			Amount: banexg.LimitRange{Min: lot},
			Market: banexg.LimitRange{},
		},
	}
	if asset == banexg.AssetStock {
		mk.Stock = &banexg.StockSpec{LotSize: lot, Board: banexg.CNBoardOf(mic, code)}
	}
	banexg.SetMic(mk, marketMIC[mkt]) // zone and regular session of the market
	mk.ExgReal = mic
	if asset == banexg.AssetIndex { // an index is not listed anywhere; it follows the calendar of the market it is quoted in
		mk.ExgReal, mk.Calendar = "", marketMIC[mkt]
	}
	return mk
}

// ensureMarkets loads (once) the markets of symbols that are not cached yet.
func (e *Longbridge) ensureMarkets(acc string, symbols ...string) *errs.Error {
	if _, err := e.LoadMarkets(false, nil); err != nil {
		return err
	}
	var need []string
	markets := e.GetMarkets()
	for _, s := range symbols {
		std := toStd(s)
		if _, ok := markets[std]; !ok {
			need = append(need, std)
		}
	}
	if len(need) == 0 {
		return nil
	}
	items, err := e.fetchStatic(acc, need)
	if err != nil {
		return err
	}
	e.AddMarkets(items...)
	return nil
}

// loadMarket resolves a standard (0700.HK) or Longbridge (700.HK) symbol, loading it on demand.
func (e *Longbridge) loadMarket(symbol string, params map[string]interface{}) (*banexg.Market, *errs.Error) {
	if err := e.ensureMarkets(e.GetAccName(params), symbol); err != nil {
		return nil, err
	}
	return e.Exchange.GetMarket(toStd(symbol))
}

func (e *Longbridge) GetMarket(symbol string) (*banexg.Market, *errs.Error) {
	return e.loadMarket(symbol, nil)
}

func (e *Longbridge) MapMarket(rawID string, year int) (*banexg.Market, *errs.Error) {
	return e.loadMarket(rawID, nil)
}

// --- quote gateway ---

func (e *Longbridge) connFor(kind, acc string) *lbConn {
	e.connLock.Lock()
	defer e.connLock.Unlock()
	key := kind + "|" + acc
	if c, ok := e.conns[key]; ok {
		return c
	}
	host := HostWsQuote
	if kind == "trade" {
		host = HostWsTrade
	}
	c := &lbConn{
		url:   e.GetHost(host),
		proxy: e.Proxy,
		otp: func() (string, *errs.Error) {
			if err := e.ensureToken(acc, false); err != nil {
				return "", err
			}
			data, err := e.RequestData(MethodSocketToken, MethodSocketToken, map[string]interface{}{banexg.ParamAccount: acc})
			if err != nil {
				return "", err
			}
			var rsp struct {
				Otp string `json:"otp"`
			}
			if err := utils.UnmarshalTo(data, &rsp); err != nil || rsp.Otp == "" {
				return "", errs.NewMsg(errs.CodeInvalidResponse, "longbridge socket token missing")
			}
			return rsp.Otp, nil
		},
	}
	if kind == "trade" {
		c.onPush = func(cmd byte, body []byte) { e.onTradePush(acc, cmd, body) }
		c.onReady = func() { e.subscribeTrade(acc) }
	} else {
		c.onPush = e.onQuotePush
		c.onReady = func() { e.resubscribeQuote(acc) }
	}
	e.conns[key] = c
	return c
}

func (e *Longbridge) quoteCall(acc string, cmd byte, req pbEnc) ([]byte, *errs.Error) {
	name, _, err := e.GetAccountCreds(acc)
	if err != nil {
		return nil, err
	}
	return e.connFor("quote", name).call(cmd, req)
}

func (e *Longbridge) Close() *errs.Error {
	e.connLock.Lock()
	for _, c := range e.conns {
		c.close()
	}
	e.connLock.Unlock()
	return e.Exchange.Close()
}

func atoi(s string) int { v, _ := strconv.Atoi(s); return v }
