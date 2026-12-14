package zerodha

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

var testdata = banexgtest.Fixture

type recorded struct{ banexgtest.Req }

func (r recorded) form() url.Values {
	v, _ := url.ParseQuery(r.Body)
	return v
}

func (r recorded) query() url.Values {
	v, _ := url.ParseQuery(r.Query)
	return v
}

// handler answers a request: the status and body.
type handler func(r *banexgtest.Req) (int, string)

func fixed(status int, body string) handler {
	return func(*banexgtest.Req) (int, string) { return status, body }
}

type stub struct {
	*banexgtest.Stub
	exg *Zerodha
}

func (s *stub) requests(method, path string) []recorded {
	var res []recorded
	for _, r := range s.Reqs() {
		if r.Method == method && r.Path == path {
			res = append(res, recorded{r})
		}
	}
	return res
}

func (s *stub) last(t *testing.T, method, path string) recorded {
	t.Helper()
	rs := s.requests(method, path)
	if len(rs) == 0 {
		t.Fatalf("no %s %s request", method, path)
	}
	return rs[len(rs)-1]
}

// stubServer serves the instruments dump and the REST endpoints; extra maps "METHOD path" to a handler that overrides
// the static files of testdata.
func stubServer(t *testing.T, extra map[string]handler, opts map[string]interface{}) *stub {
	t.Helper()
	static := map[string]string{
		"GET /quote":                             "quote.json",
		"GET /orders":                            "orders.json",
		"GET /orders/151220000000000":            "order_info.json",
		"GET /portfolio/positions":               "positions.json",
		"GET /portfolio/holdings":                "holdings.json",
		"GET /user/margins":                      "margins.json",
		"POST /orders/regular":                   "order_response.json",
		"PUT /orders/regular/151220000000000":    "order_response.json",
		"DELETE /orders/regular/151220000000000": "order_response.json",
	}
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		key := r.Method + " " + r.Path
		status, out := 404, `{"status":"error","message":"no stub","error_type":"GeneralException"}`
		switch {
		case extra[key] != nil:
			status, out = extra[key](r)
		case strings.HasPrefix(r.Path, "/instruments/historical/"):
			status, out = 200, testdata(t, "historical_minute.json")
		case strings.HasPrefix(r.Path, "/instruments/"):
			status, out = 200, testdata(t, "instruments_test.csv")
		case static[key] != "":
			status, out = 200, testdata(t, static[key])
		}
		return banexgtest.Reply{status, out}
	})
	options := map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret", banexg.OptToken: "tok",
		banexg.OptProxy: "no", banexg.OptCareMarkets: []string{banexg.MarketSpot, banexg.MarketLinear, banexg.MarketOption}}
	for k, v := range opts {
		options[k] = v
	}
	exg, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostRest] = srv.URL
	exg.RateLimit = 1
	exg.Clock = func() int64 { return fixtureNowMS } // derivative expiries of the recorded dump are fixed dates
	exg.MarketsKey += "|pinned-clock"                // the process-wide markets cache must not serve a catalog built with the wall clock
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return &stub{srv, exg}
}

func TestSessionChecksum(t *testing.T) {
	// sha256("my_key" + "req_token" + "my_secret"), computed independently with Python hashlib
	want := "ee2933d1cf43a084d22d0991f1c5c979ef04ab4ec386f8c88458b1841511fd12"
	if got := SessionChecksum("my_key", "req_token", "my_secret"); got != want {
		t.Fatalf("checksum %s, want %s", got, want)
	}
}

func TestMarkets(t *testing.T) {
	s := stubServer(t, nil, nil)
	mk := s.exg.Markets
	// 12 modelled instruments: CDS is not loaded
	if len(mk) != 12 {
		t.Fatalf("markets: %d", len(mk))
	}
	infy := mk["INFY.NS"]
	if infy == nil || infy.ID != "NSE:INFY" || infy.ExgReal != "XNSE" || infy.Asset != banexg.AssetStock || infy.Type != "spot" ||
		!infy.Spot || infy.Quote != "INR" || infy.Settle != "INR" || infy.Base != "INFY" || infy.TimeZone != "Asia/Kolkata" ||
		infy.Precision.Price != 0.05 || infy.Precision.ModePrice != banexg.PrecModeTickSize || !infy.Active {
		t.Fatalf("INFY: %+v", infy)
	}
	if got := infy.Sessions; len(got) != 1 || got[0].Start != 9*60+15 || got[0].End != 15*60+30 {
		t.Fatalf("day times %v", got)
	}
	if bo := mk["RELIANCE.BO"]; bo == nil || bo.ExgReal != "XBOM" || bo.ID != "BSE:RELIANCE" || mk["RELIANCE.NS"].ID != "NSE:RELIANCE" {
		t.Fatalf("RELIANCE: %+v", bo)
	}
	if mk["M&M.NS"] == nil || mk["CENTRALBK-BE.NS"] == nil {
		t.Fatal("symbols with & and series suffix are missing")
	}
	if ix := mk["NIFTY 50.NS"]; ix == nil || ix.Asset != banexg.AssetIndex || ix.Active || ix.Precision.Price != 0.01 {
		t.Fatalf("index: %+v", ix)
	}
	fut := mk["NIFTY/INR:INR-261229"]
	if fut == nil || fut.ID != "NFO:NIFTY26DECFUT" || fut.Type != banexg.MarketLinear || !fut.Future || !fut.Contract || !fut.Linear ||
		fut.ContractSize != 65 || fut.Asset != banexg.AssetFuture || fut.ExgReal != "XNSE" || fut.Precision.Amount != 1 ||
		fut.Precision.Price != 0.1 || fut.Base != "NIFTY" {
		t.Fatalf("future: %+v", fut)
	}
	if want := time.Date(2026, 12, 29, 15, 30, 0, 0, kolkata).UnixMilli(); fut.Expiry != want {
		t.Fatalf("expiry %d, want %d", fut.Expiry, want)
	}
	call, put := mk["NIFTY/INR:INR-261208-25900-C"], mk["NIFTY/INR:INR-261208-25900-P"]
	if call == nil || put == nil || call.Type != banexg.MarketOption || !call.Option || call.OptionType != "call" || put.OptionType != "put" ||
		call.Strike != 25900 || call.ContractSize != 65 {
		t.Fatalf("options: %+v %+v", call, put)
	}
	if bfo := mk["BANKEX/INR:INR-261231"]; bfo == nil || bfo.ExgReal != "XBOM" || bfo.ContractSize != 30 {
		t.Fatalf("BFO: %+v", bfo)
	}
	// the dump is public: no Authorization header
	if h := s.requests("GET", "/instruments/NSE")[0].Header; h.Get("Authorization") != "" || h.Get("X-Kite-Version") != "3" {
		t.Fatalf("instruments headers: %v", h)
	}
}

func TestExchangesFor(t *testing.T) {
	got := exchangesFor([]string{banexg.MarketSpot})
	if len(got) != 2 || got[0] != "NSE" || got[1] != "BSE" {
		t.Fatalf("spot: %v", got)
	}
	got = exchangesFor([]string{banexg.MarketLinear, banexg.MarketOption, banexg.MarketMargin})
	if len(got) != 4 || got[0] != "NFO" || got[1] != "BFO" {
		t.Fatalf("derivatives: %v", got)
	}
}

func TestParseInstrumentsRealDump(t *testing.T) {
	items, err := parseInstruments(testdata(t, "instruments_all.csv"))
	if err != nil {
		t.Fatal(err)
	}
	var nfo, eq int
	for _, it := range items {
		m := buildMarket(it, fixtureNowMS)
		switch {
		case m == nil:
		case m.Option && m.Symbol != "":
			nfo++
		case m.Spot:
			eq++
		}
	}
	// the SDK mock dump (2017) has options without a name: the underlying comes from the trading symbol
	if eq < 50 || nfo < 20 {
		t.Fatalf("eq %d, options %d of %d rows", eq, nfo, len(items))
	}
	var found bool
	for _, it := range items {
		if it.TradingSymbol == "BANKNIFTY18JAN23500CE" {
			m := buildMarket(it, fixtureNowMS)
			found = m != nil && m.Symbol == "BANKNIFTY/INR:INR-180125-23500-C" && m.Base == "BANKNIFTY" && m.Underlying == "BANKNIFTY" && m.Product == "BANKNIFTY" &&
				m.Futures != nil && m.Futures.DeliveryMonth == 201801 && m.ContractSize == 40 && m.Stock == nil
		}
	}
	if eq := buildMarket(&instrument{Exchange: exgNSE, TradingSymbol: "INFY", Type: "EQ", Segment: "NSE", Tick: 0.05, Lot: 1}, fixtureNowMS); eq.Stock == nil || eq.Stock.LotSize != 1 || eq.Futures != nil {
		t.Fatalf("equity spec %+v", eq.Stock)
	}
	// a cash series traded in lots: amounts stay shares, the lot is LotSize and the smallest order
	sme := buildMarket(&instrument{Exchange: exgNSE, TradingSymbol: "SMECO", Type: "EQ", Segment: "NSE", Tick: 0.05, Lot: 2000}, fixtureNowMS)
	if sme.Precision.Amount != 1 || sme.Stock.LotSize != 2000 || sme.Limits.Amount.Min != 2000 || sme.CheckBoardLot(4000) != nil || sme.CheckBoardLot(2500) == nil {
		t.Fatalf("lot series %+v %+v", sme.Precision, sme.Stock)
	}
	if !found {
		t.Fatal("BANKNIFTY option not mapped")
	}
}

func TestSignAndErrorMapping(t *testing.T) {
	bogus := `{"status":"error","message":"Incorrect ` + "`api_key` or `access_token`" + `.","data":null,"error_type":"TokenException"}`
	cases := []struct {
		name   string
		status int
		body   string
		risky  bool
		want   int
	}{
		{"bogus key", 403, bogus, false, errs.CodeAccKeyError},
		{"expired session", 403, `{"status":"error","message":"Session expired","error_type":"TokenException"}`, false, errs.CodeUnauthorized},
		{"margin", 400, `{"status":"error","message":"Insufficient funds. Required margin is 100.","error_type":"MarginException"}`, true, errs.CodeInsufficientFunds},
		{"holding", 400, `{"status":"error","message":"Insufficient stock holding","error_type":"HoldingException"}`, true, errs.CodeInsufficientFunds},
		{"tick", 400, `{"status":"error","message":"Order price should be a multiple of tick size","error_type":"InputException"}`, true, errs.CodePrecisionViolation},
		{"input", 400, `{"status":"error","message":"bad field","error_type":"InputException"}`, true, errs.CodeParamInvalid},
		{"order", 400, `{"status":"error","message":"RMS:Rejected","error_type":"OrderException"}`, true, errs.CodeOrderRejected},
		{"closed", 400, `{"status":"error","message":"Markets are closed right now","error_type":"OrderException"}`, true, errs.CodeMarketUnavailable},
		{"not cancellable", 400, `{"status":"error","message":"Order cannot be cancelled as it is being processed","error_type":"OrderException"}`, true, errs.CodeOrderNotCancelable},
		{"oms down", 503, `{"status":"error","message":"oms","error_type":"NetworkException"}`, true, errs.CodeExecutionUnknown},
		{"data exc", 504, `{"status":"error","message":"oms","error_type":"DataException"}`, true, errs.CodeExecutionUnknown},
		{"data exc read", 504, `{"status":"error","message":"oms","error_type":"DataException"}`, false, errs.CodeServerError},
	}
	for _, c := range cases {
		err := mapApiError(&banexg.Entry{Risky: c.risky}, c.status, c.body)
		if err == nil || err.Code != c.want {
			t.Errorf("%s: got %v, want code %d", c.name, err, c.want)
		}
	}
	if mapApiError(&banexg.Entry{}, 502, "<html>") != nil {
		t.Error("an unreadable non-trading failure must fall back to the HTTP status mapping")
	}
}

func TestBogusKeyOverHTTP(t *testing.T) {
	bogus := `{"status":"error","message":"Incorrect ` + "`api_key` or `access_token`" + `.","data":null,"error_type":"TokenException"}`
	s := stubServer(t, map[string]handler{"GET /quote": fixed(403, bogus)}, nil)
	_, err := s.exg.FetchTicker("INFY.NS", nil)
	if err == nil || err.Code != errs.CodeAccKeyError {
		t.Fatalf("want CodeAccKeyError, got %v", err)
	}
}

func TestAuthHeaderAndMissingToken(t *testing.T) {
	s := stubServer(t, nil, nil)
	if _, err := s.exg.FetchTicker("INFY.NS", nil); err != nil {
		t.Fatal(err)
	}
	if h := s.last(t, "GET", "/quote").Header; h.Get("Authorization") != "token key:tok" || h.Get("X-Kite-Version") != "3" {
		t.Fatalf("headers: %v", h)
	}
	if err := s.exg.SetAccessToken("tok2", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.exg.FetchTicker("INFY.NS", nil); err != nil {
		t.Fatal(err)
	}
	if h := s.last(t, "GET", "/quote").Header; h.Get("Authorization") != "token key:tok2" {
		t.Fatalf("token override: %v", h)
	}
	s2 := stubServer(t, nil, map[string]interface{}{banexg.OptToken: ""})
	if _, err := s2.exg.FetchBalance(nil); err == nil || err.Code != errs.CodeCredsRequired {
		t.Fatalf("no token: %v", err)
	}
}

func TestGenerateSession(t *testing.T) {
	s := stubServer(t, map[string]handler{"POST /session/token": fixed(200,
		`{"status":"success","data":{"user_id":"AB1234","access_token":"new-token","public_token":"p","login_time":"2026-12-08 08:00:00"}}`)},
		map[string]interface{}{banexg.OptToken: ""})
	url, err := s.exg.LoginURL(nil)
	if err != nil || url != s.exg.Hosts.Prod[HostWww]+"/connect/login?api_key=key&v=3" {
		t.Fatalf("login url %q %v", url, err)
	}
	ses, err := s.exg.GenerateSession("req_token", nil)
	if err != nil || ses.AccessToken != "new-token" || ses.UserID != "AB1234" {
		t.Fatalf("session %+v %v", ses, err)
	}
	form := s.last(t, "POST", "/session/token")
	f := form.form()
	if f.Get("api_key") != "key" || f.Get("request_token") != "req_token" || f.Get("checksum") != SessionChecksum("key", "req_token", "secret") ||
		form.Header.Get("Authorization") != "" || form.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Fatalf("session request %+v", form)
	}
	if _, err = s.exg.FetchBalance(nil); err != nil {
		t.Fatal(err)
	}
	if h := s.last(t, "GET", "/user/margins").Header; h.Get("Authorization") != "token key:new-token" {
		t.Fatalf("the new token is not used: %v", h)
	}
}

func TestFetchTickers(t *testing.T) {
	s := stubServer(t, nil, nil)
	tk, err := s.exg.FetchTicker("INFY.NS", nil)
	if err != nil {
		t.Fatal(err)
	}
	if q := s.last(t, "GET", "/quote").query()["i"]; len(q) != 1 || q[0] != "NSE:INFY" {
		t.Fatalf("query %v", q)
	}
	// net_change of the mock is 0 while last and close differ: the change comes from the previous close
	if tk.Symbol != "INFY.NS" || tk.Last != 1412.95 || tk.Close != 1412.95 || tk.Open != 1396 || tk.High != 1421.75 || tk.Low != 1395.55 ||
		tk.PreviousClose != 1389.65 || tk.Vwap != 1412.47 || tk.BaseVolume != 7360198 || tk.UpperLimit != 1528.6 || tk.LowerLimit != 1250.7 {
		t.Fatalf("ticker %+v", tk)
	}
	if d := tk.Change - 23.3; d > 1e-9 || d < -1e-9 || tk.Percentage < 1.676 || tk.Percentage > 1.678 {
		t.Fatalf("change %v %v", tk.Change, tk.Percentage)
	}
	if tk.Bid != 0 || tk.Ask != 1412.95 || tk.AskVolume != 5191 {
		t.Fatalf("top of book %v/%v %v", tk.Bid, tk.Ask, tk.AskVolume)
	}
	if want := time.Date(2021, 6, 8, 15, 45, 56, 0, kolkata).UnixMilli(); tk.TimeStamp != want {
		t.Fatalf("timestamp %d, want %d (IST)", tk.TimeStamp, want)
	}
	// symbols without a quote are left out; none at all is an error for FetchTicker
	all, err := s.exg.FetchTickers([]string{"INFY.NS", "SBIN.NS"}, nil)
	if err != nil || len(all) != 1 {
		t.Fatalf("tickers %v %v", all, err)
	}
	if _, err = s.exg.FetchTicker("SBIN.NS", nil); err == nil || err.Code != errs.CodeDataNotFound {
		t.Fatalf("missing quote: %v", err)
	}
	if _, err = s.exg.FetchTickers(nil, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("no symbols: %v", err)
	}
	prices, err := banexgtest.PriceMap(s.exg, "INFY.NS", nil)
	if err != nil || prices["INFY.NS"] != 1412.95 {
		t.Fatalf("prices %v %v", prices, err)
	}
}

func TestFetchTickersChunks(t *testing.T) {
	s := stubServer(t, map[string]handler{"GET /quote": func(r *banexgtest.Req) (int, string) { return 200, `{"status":"success","data":{}}` }}, nil)
	var symbols []string
	for i := 0; i < quoteMax+1; i++ {
		symbols = append(symbols, "INFY.NS")
	}
	if _, err := s.exg.FetchTickers(symbols, nil); err != nil {
		t.Fatal(err)
	}
	reqs := s.requests("GET", "/quote")
	if len(reqs) != 2 || len(reqs[0].query()["i"]) != quoteMax || len(reqs[1].query()["i"]) != 1 {
		t.Fatalf("chunks: %d", len(reqs))
	}
}

func TestFetchOrderBook(t *testing.T) {
	quote := `{"status":"success","data":{"NFO:NIFTY26DECFUT":{"instrument_token":15072002,"timestamp":"2026-12-08 10:15:30","last_price":25000,
	"ohlc":{"open":1,"high":1,"low":1,"close":1},"depth":{"buy":[{"price":24999.9,"quantity":130,"orders":2},{"price":24999.8,"quantity":65,"orders":1},
	{"price":0,"quantity":0,"orders":0},{"price":0,"quantity":0,"orders":0},{"price":0,"quantity":0,"orders":0}],
	"sell":[{"price":25000.1,"quantity":195,"orders":3},{"price":0,"quantity":0,"orders":0},{"price":0,"quantity":0,"orders":0},{"price":0,"quantity":0,"orders":0},{"price":0,"quantity":0,"orders":0}]}}}}`
	s := stubServer(t, map[string]handler{"GET /quote": fixed(200, quote)}, nil)
	ob, err := s.exg.FetchOrderBook("NIFTY/INR:INR-261229", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	// quantities are lots (lot size 65)
	if p, q := ob.Bids.Level(0); p != 24999.9 || q != 2 {
		t.Fatalf("bid0 %v %v", p, q)
	}
	if p, q := ob.Bids.Level(1); p != 24999.8 || q != 1 {
		t.Fatalf("bid1 %v %v", p, q)
	}
	if p, q := ob.Asks.Level(0); p != 25000.1 || q != 3 {
		t.Fatalf("ask0 %v %v", p, q)
	}
	if p, _ := ob.Asks.Level(1); p != 0 {
		t.Fatal("empty levels must be dropped")
	}
	if want := time.Date(2026, 12, 8, 10, 15, 30, 0, kolkata).UnixMilli(); ob.TimeStamp != want {
		t.Fatalf("timestamp %d", ob.TimeStamp)
	}
}

func TestFetchOHLCV(t *testing.T) {
	s := stubServer(t, nil, nil)
	bars, err := s.exg.FetchOHLCV("INFY.NS", "1m", 0, 3, map[string]interface{}{banexg.ParamUntil: int64(1765180800000)})
	if err != nil {
		t.Fatal(err)
	}
	r := s.requests("GET", "/instruments/historical/408065/minute")
	if len(r) == 0 {
		t.Fatal("no historical request")
	}
	q := r[0].query()
	// until 2025-12-08 08:00 UTC = 13:30 IST; the window spans 60 days back
	if q.Get("to") != "2025-12-08 13:30:00" || q.Get("from") != "2025-10-09 13:30:00" || q.Get("oi") != "0" {
		t.Fatalf("query %v", q)
	}
	if len(bars) != 3 {
		t.Fatalf("bars %d", len(bars))
	}
	first := bars[0]
	if want := time.Date(2017, 12, 15, 9, 15, 0, 0, kolkata).UnixMilli(); first.Time == 0 || bars[0].Time >= bars[1].Time || bars[1].Time >= bars[2].Time {
		t.Fatalf("not ascending / bad time %d vs %d", first.Time, want)
	}
	var mock struct {
		Data struct {
			Candles [][]interface{} `json:"candles"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(testdata(t, "historical_minute.json")), &mock) != nil || len(mock.Data.Candles) < 4 {
		t.Fatal("mock candles")
	}
	lastTime, _ := time.Parse(layoutCandle, mock.Data.Candles[len(mock.Data.Candles)-1][0].(string))
	if bars[2].Time != lastTime.UnixMilli() || bars[2].Close != mock.Data.Candles[len(mock.Data.Candles)-1][4].(float64) {
		t.Fatalf("latest 3 bars expected, last at %v", time.UnixMilli(bars[2].Time).In(kolkata))
	}
	if bars[2].Open == 0 || bars[2].Volume == 0 {
		t.Fatalf("bar %+v", bars[2])
	}
	if _, err = s.exg.FetchOHLCV("INFY.NS", "1w", 0, 3, nil); err == nil || err.Code != errs.CodeInvalidTimeFrame {
		t.Fatalf("1w: %v", err)
	}
	if _, err = s.exg.FetchOHLCV("INFY.NS", "1d", 0, 3, map[string]interface{}{banexg.ParamAdjust: banexg.AdjPre}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("adjust: %v", err)
	}
}

func TestFetchOHLCVWindows(t *testing.T) {
	empty := fixed(200, `{"status":"success","data":{"candles":[]}}`)
	s := stubServer(t, map[string]handler{}, nil)
	_ = empty
	since := time.Date(2025, 1, 1, 9, 15, 0, 0, kolkata).UnixMilli()
	until := time.Date(2025, 6, 1, 9, 15, 0, 0, kolkata).UnixMilli()
	// 151 days of 1m candles come in windows of 60 days: 3 requests, forward from since
	if _, err := s.exg.FetchOHLCV("INFY.NS", "1m", since, 0, map[string]interface{}{banexg.ParamUntil: until}); err != nil {
		t.Fatal(err)
	}
	r := s.requests("GET", "/instruments/historical/408065/minute")
	if len(r) != 3 {
		t.Fatalf("windows: %d", len(r))
	}
	if r[0].query().Get("from") != "2025-01-01 09:15:00" || r[2].query().Get("to") != "2025-06-01 09:15:00" {
		t.Fatalf("window bounds %v ... %v", r[0].query(), r[2].query())
	}
	for i := 1; i < 3; i++ {
		if r[i].query().Get("from") < r[i-1].query().Get("to") {
			t.Fatalf("windows overlap: %v then %v", r[i-1].query(), r[i].query())
		}
	}
	// daily candles use a 2000 day window and the day interval
	if _, err := s.exg.FetchOHLCV("INFY.NS", "1d", since, 0, map[string]interface{}{banexg.ParamUntil: until}); err != nil {
		t.Fatal(err)
	}
	if len(s.requests("GET", "/instruments/historical/408065/day")) != 1 {
		t.Fatal("daily candles need one request")
	}
}

func TestCreateOrderForms(t *testing.T) {
	s := stubServer(t, nil, nil)
	exg := s.exg
	order, err := exg.CreateOrder("INFY.NS", "limit", "buy", 10, 1500.123, nil)
	if err != nil {
		t.Fatal(err)
	}
	if order.ID != "151220000000000" || order.Status != banexg.OdStatusOpen || order.Amount != 10 {
		t.Fatalf("order %+v", order)
	}
	req := s.last(t, "POST", "/orders/regular")
	f := req.form()
	want := map[string]string{"exchange": "NSE", "tradingsymbol": "INFY", "transaction_type": "BUY", "order_type": "LIMIT",
		"quantity": "10", "product": "CNC", "validity": "DAY", "price": "1500.1"}
	for k, v := range want {
		if f.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, f.Get(k), v)
		}
	}
	for _, k := range []string{"variety", "trigger_price", "market_protection", "tag", "api_key"} {
		if f.Has(k) {
			t.Errorf("unexpected field %s", k)
		}
	}
	if req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || req.Header.Get("Authorization") != "token key:tok" {
		t.Fatalf("headers %v", req.Header)
	}
	if exg.Apis[MethodPlaceOrder].Risky != true {
		t.Fatal("placing orders must be risky")
	}

	// market order: automatic market protection; MIS product, tag and disclosed quantity pass through
	_, err = exg.CreateOrder("INFY.NS", "market", "sell", 3, 0, map[string]interface{}{
		ParamProduct: "mis", banexg.ParamClientOrderId: "mytag1", ParamDisclosedQty: 1.0})
	if err != nil {
		t.Fatal(err)
	}
	f = s.last(t, "POST", "/orders/regular").form()
	for k, v := range map[string]string{"order_type": "MARKET", "transaction_type": "SELL", "product": "MIS", "tag": "mytag1",
		"market_protection": "-1", "disclosed_quantity": "1"} {
		if f.Get(k) != v {
			t.Errorf("market: %s = %q, want %q", k, f.Get(k), v)
		}
	}
	if f.Has("price") {
		t.Error("market order must not carry a price")
	}

	// SL and SL-M need the trigger; IOC; TTL
	if _, err = exg.CreateOrder("INFY.NS", "stop_limit", "buy", 1, 100, nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("SL without trigger: %v", err)
	}
	if _, err = exg.CreateOrder("INFY.NS", "stop_limit", "buy", 1, 100, map[string]interface{}{
		banexg.ParamTriggerPrice: 99.02, banexg.ParamTimeInForce: "IOC"}); err != nil {
		t.Fatal(err)
	}
	f = s.last(t, "POST", "/orders/regular").form()
	if f.Get("order_type") != "SL" || f.Get("trigger_price") != "99" || f.Get("validity") != "IOC" || f.Get("price") != "100" {
		t.Fatalf("SL form %v", f)
	}
	if _, err = exg.CreateOrder("INFY.NS", "stop_market", "buy", 1, 0, map[string]interface{}{banexg.ParamTriggerPrice: 99.0, ParamMarketProtection: 5.0}); err != nil {
		t.Fatal(err)
	}
	f = s.last(t, "POST", "/orders/regular").form()
	if f.Get("order_type") != "SL-M" || f.Get("market_protection") != "5" || f.Has("price") {
		t.Fatalf("SL-M form %v", f)
	}
	if _, err = exg.CreateOrder("INFY.NS", "limit", "buy", 1, 100, map[string]interface{}{banexg.ParamTimeInForce: "TTL", ParamValidityTTL: 5}); err != nil {
		t.Fatal(err)
	}
	f = s.last(t, "POST", "/orders/regular").form()
	if f.Get("validity") != "TTL" || f.Get("validity_ttl") != "5" {
		t.Fatalf("TTL form %v", f)
	}

	// variety and iceberg parameters
	s.exg.varieties.Store("x", "x")
	_, err = exg.CreateOrder("INFY.NS", "limit", "buy", 100, 100, map[string]interface{}{ParamVariety: "iceberg", ParamIcebergLegs: 4, ParamIcebergQty: 25.0})
	if err == nil {
		t.Fatal("the iceberg endpoint is not stubbed: expected an error")
	}
	f = s.last(t, "POST", "/orders/iceberg").form()
	if f.Get("iceberg_legs") != "4" || f.Get("iceberg_quantity") != "25" || f.Get("quantity") != "100" {
		t.Fatalf("iceberg form %v", f)
	}

	// invalid input is refused before any request
	n := len(s.Reqs())
	bad := []struct {
		odType, side string
		price        float64
		params       map[string]interface{}
		code         int
	}{
		{"limit", "buy", 0, nil, errs.CodeParamRequired},
		{"take_profit", "buy", 1, nil, errs.CodeNotSupport},
		{"limit", "hold", 1, nil, errs.CodeParamInvalid},
		{"limit", "buy", 1, map[string]interface{}{banexg.ParamTimeInForce: "FOK"}, errs.CodeNotSupport},
		{"limit", "buy", 1, map[string]interface{}{banexg.ParamTimeInForce: "GTC"}, errs.CodeNotSupport},
		{"limit", "buy", 1, map[string]interface{}{banexg.ParamTimeInForce: "TTL"}, errs.CodeParamRequired},
		{"limit", "buy", 1, map[string]interface{}{banexg.ParamPostOnly: true}, errs.CodeNotSupport},
		{"limit", "buy", 1, map[string]interface{}{banexg.ParamReduceOnly: true}, errs.CodeNotSupport},
		{"limit", "buy", 1, map[string]interface{}{banexg.ParamClientOrderId: "bad-tag!"}, errs.CodeParamInvalid},
		{"limit", "buy", 1, map[string]interface{}{banexg.ParamClientOrderId: "123456789012345678901"}, errs.CodeParamInvalid},
	}
	for i, c := range bad {
		if _, err = exg.CreateOrder("INFY.NS", c.odType, c.side, 1, c.price, c.params); err == nil || err.Code != c.code {
			t.Errorf("case %d: got %v, want code %d", i, err, c.code)
		}
	}
	if len(s.Reqs()) != n {
		t.Fatalf("%d requests were sent for invalid orders", len(s.Reqs())-n)
	}
}

func TestCreateOrderDerivatives(t *testing.T) {
	s := stubServer(t, nil, nil)
	// amounts of futures and options are lots: 2 lots of 65 are 130 shares; NRML is the default product
	order, err := s.exg.CreateOrder("NIFTY/INR:INR-261229", "limit", "buy", 2, 25000.04, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := s.last(t, "POST", "/orders/regular").form()
	if f.Get("exchange") != "NFO" || f.Get("tradingsymbol") != "NIFTY26DECFUT" || f.Get("quantity") != "130" || f.Get("product") != "NRML" ||
		f.Get("price") != "25000" {
		t.Fatalf("future form %v", f)
	}
	if order.Amount != 2 || order.Symbol != "NIFTY/INR:INR-261229" {
		t.Fatalf("order %+v", order)
	}
	if _, err = s.exg.CreateOrder("BANKEX/INR:INR-261231", "market", "sell", 1, 0, nil); err != nil {
		t.Fatal(err)
	}
	if f = s.last(t, "POST", "/orders/regular").form(); f.Get("exchange") != "BFO" || f.Get("quantity") != "30" {
		t.Fatalf("BFO form %v", f)
	}
	if _, err = s.exg.CreateOrder("RELIANCE.BO", "limit", "buy", 1, 1000.04, nil); err != nil {
		t.Fatal(err)
	}
	if f = s.last(t, "POST", "/orders/regular").form(); f.Get("exchange") != "BSE" || f.Get("price") != "1000.05" && f.Get("price") != "1000" {
		t.Fatalf("BSE form %v", f)
	}
}

func TestNoTradeAccountIsRefused(t *testing.T) {
	s := stubServer(t, nil, map[string]interface{}{banexg.OptNoTrade: true})
	if _, err := s.exg.CreateOrder("INFY.NS", "limit", "buy", 1, 100, nil); err == nil || err.Code != errs.CodeNoTrade {
		t.Fatalf("got %v", err)
	}
}

func TestOrderStatuses(t *testing.T) {
	s := stubServer(t, nil, nil)
	orders, err := s.exg.FetchOrders("", 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*banexg.Order{}
	for _, o := range orders {
		byID[o.ID] = o
	}
	if len(orders) != 10 {
		t.Fatalf("orders %d", len(orders))
	}
	for i := 1; i < len(orders); i++ {
		if orders[i].Timestamp < orders[i-1].Timestamp {
			t.Fatal("orders must ascend by time")
		}
	}
	cancelled := byID["100000000000000"]
	if cancelled.Status != banexg.OdStatusCanceled || cancelled.Remaining != 0 || cancelled.Amount != 1 || cancelled.Symbol != "USDINR21JUNFUT.NS" && cancelled.Symbol == "" {
		t.Fatalf("cancelled %+v", cancelled)
	}
	rej := byID["220524001859672"]
	if rej.Status != banexg.OdStatusRejected || rej.ClientOrderID != "icebergord" || rej.Symbol != "SBIN.NS" || rej.Price != 463 {
		t.Fatalf("rejected %+v", rej)
	}
	done := byID["500000000000000"]
	if done.Status != banexg.OdStatusFilled || done.Side != "sell" || done.Type != "market" || done.Filled != 1 || done.Average != 109.35 ||
		done.Cost != 109.35 || done.Remaining != 0 || done.TimeInForce != "DAY" {
		t.Fatalf("filled %+v", done)
	}
	// 2021-05-31 15:20:51 IST is 09:50:51 UTC
	if want := time.Date(2021, 5, 31, 9, 50, 51, 0, time.UTC).UnixMilli(); done.Timestamp != want {
		t.Fatalf("timestamp %d, want %d", done.Timestamp, want)
	}
	// the option order of 150 shares is 2 lots of 75
	nfo := byID["1953367517686685697"]
	if nfo.Symbol != "NIFTY/INR:INR-250807-24400-C" || nfo.Amount != 2 || nfo.Filled != 2 || nfo.Cost != 2*12.3 || nfo.PositionSide != banexg.PosSideBoth {
		t.Fatalf("nfo %+v", nfo)
	}
	if s.exg.varietyOfCached("98000000000000000") != "auction" {
		t.Fatal("varieties must be remembered from order lists")
	}
	one, err := s.exg.FetchOrders("SBIN.NS", 0, 1, nil)
	if err != nil || len(one) != 1 || one[0].ID != "250117800776785" {
		t.Fatalf("latest SBIN order: %v %v", one, err)
	}
	open, err := s.exg.FetchOpenOrders("", 0, 0, nil)
	if err != nil || len(open) != 0 {
		t.Fatalf("open %v %v", open, err)
	}
}

func (e *Zerodha) varietyOfCached(id string) string {
	v, _ := e.varieties.Load(id)
	s, _ := v.(string)
	return s
}

func TestStatusMapping(t *testing.T) {
	s := stubServer(t, nil, nil)
	cases := []struct {
		status string
		filled float64
		want   string
	}{
		{"OPEN", 0, "open"}, {"OPEN", 3, "part_filled"}, {"TRIGGER PENDING", 0, "open"}, {"PUT ORDER REQ RECEIVED", 0, "open"},
		{"VALIDATION PENDING", 0, "open"}, {"OPEN PENDING", 0, "open"}, {"MODIFY PENDING", 0, "open"}, {"MODIFY VALIDATION PENDING", 0, "open"},
		{"AMO REQ RECEIVED", 0, "open"}, {"MODIFIED", 0, "open"}, {"CANCEL PENDING", 0, "canceling"}, {"COMPLETE", 10, "filled"},
		{"CANCELLED", 4, "canceled"}, {"REJECTED", 0, "rejected"}, {"SOMETHING NEW", 0, "open"},
	}
	for _, c := range cases {
		od := s.exg.parseOrder(&orderRow{Status: c.status, Exchange: "NSE", TradingSymbol: "INFY", Quantity: 10, Filled: orderNum(c.filled)}, nil)
		if od.Status != c.want {
			t.Errorf("%s/%v -> %s, want %s", c.status, c.filled, od.Status, c.want)
		}
	}
	// a cancelled order keeps its partial fill
	od := s.exg.parseOrder(&orderRow{Status: "CANCELLED", Exchange: "NSE", TradingSymbol: "INFY", Quantity: 10, Filled: 4, Pending: 6}, nil)
	if od.Filled != 4 || od.Remaining != 0 {
		t.Fatalf("%+v", od)
	}
}

func TestFetchOrderHistoryAndCancel(t *testing.T) {
	s := stubServer(t, nil, nil)
	od, err := s.exg.FetchOrder("", "151220000000000", nil)
	if err != nil || od.Status != banexg.OdStatusOpen {
		t.Fatalf("order %+v %v", od, err)
	}
	// the last state of the history is the current one; its variety is remembered for the cancel
	res, err := s.exg.CancelOrder("151220000000000", "INFY.NS", nil)
	if err != nil || res.Status != banexg.OdStatusCanceling || res.ID != "151220000000000" {
		t.Fatalf("cancel %+v %v", res, err)
	}
	req := s.last(t, "DELETE", "/orders/regular/151220000000000")
	if req.Body != "" || req.Header.Get("Authorization") == "" {
		t.Fatalf("delete request %+v", req)
	}
	// parent order id of cover orders goes to the query
	if _, err = s.exg.CancelOrder("151220000000000", "INFY.NS", map[string]interface{}{ParamParentOrderID: "1500"}); err != nil {
		t.Fatal(err)
	}
	if got := s.last(t, "DELETE", "/orders/regular/151220000000000").query().Get("parent_order_id"); got != "1500" {
		t.Fatalf("parent_order_id %q", got)
	}
	s2 := stubServer(t, map[string]handler{"GET /orders/9": fixed(200, `{"status":"success","data":[]}`)}, nil)
	if _, err = s2.exg.FetchOrder("", "9", nil); err == nil || err.Code != errs.CodeOrderNotFound {
		t.Fatalf("missing order: %v", err)
	}
}

func TestEditOrder(t *testing.T) {
	s := stubServer(t, nil, nil)
	od, err := s.exg.EditOrder("INFY.NS", "151220000000000", "buy", 20, 1501.02, map[string]interface{}{banexg.ParamTriggerPrice: 1500.0})
	if err != nil {
		t.Fatal(err)
	}
	req := s.last(t, "PUT", "/orders/regular/151220000000000")
	f := req.form()
	if f.Get("quantity") != "20" || f.Get("price") != "1501" || f.Get("trigger_price") != "1500" || f.Has("validity") || f.Has("order_type") {
		t.Fatalf("form %v", f)
	}
	if od.ID != "151220000000000" || od.Amount != 20 || od.Price != 1501 || od.Status != banexg.OdStatusOpen {
		t.Fatalf("order %+v", od)
	}
	// lots of a derivative
	if _, err = s.exg.EditOrder("NIFTY/INR:INR-261229", "151220000000000", "buy", 3, 0, nil); err != nil {
		t.Fatal(err)
	}
	if f = s.last(t, "PUT", "/orders/regular/151220000000000").form(); f.Get("quantity") != "195" || f.Has("price") {
		t.Fatalf("lots form %v", f)
	}
}

func TestBalanceAndPositions(t *testing.T) {
	s := stubServer(t, nil, nil)
	bal, err := s.exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if bal.Free["INR"] != 99725.05000000002 || bal.Used["INR"] != 145706.55 || bal.Assets["INR"] == nil {
		t.Fatalf("balance %+v", bal)
	}
	if d := bal.Total["INR"] - 245431.6; d > 1e-6 || d < -1e-6 {
		t.Fatalf("total %v", bal.Total["INR"])
	}
	pos, err := s.exg.FetchPositions(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// quantity 0 rows (SBIN, GOLDGUINEA) are dropped; the MCX instrument of the mock is not loaded
	if len(pos) != 1 {
		t.Fatalf("positions %d", len(pos))
	}
	if pos[0].Side != banexg.PosSideLong || pos[0].Contracts != 1 || pos[0].EntryPrice != 161.05 {
		t.Fatalf("position %+v", pos[0])
	}
	hold, err := s.exg.FetchPositions([]string{"SBIN.BO"}, map[string]interface{}{ParamHoldings: true})
	if err != nil || len(hold) != 1 || hold[0].Symbol != "SBIN.BO" || hold[0].Contracts != 16 {
		t.Fatalf("SBIN.BO (not loaded: the stock symbol form is derived): %v %v", hold, err)
	}
	hold, err = s.exg.FetchPositions(nil, map[string]interface{}{ParamHoldings: true})
	if err != nil || len(hold) != 2 {
		t.Fatalf("holdings %v %v", hold, err)
	}
	if hold[0].Symbol != "AARON.NS" || hold[0].Contracts != 1 || hold[0].UnrealizedPnl != 191.95 || hold[0].EntryPrice != 161 {
		t.Fatalf("holding %+v", hold[0])
	}
	// the T+1 quantity of a holding counts in Contracts but is not available to sell (inferred payload: the recorded
	// holdings have t1_quantity 0)
	s3 := stubServer(t, map[string]handler{"GET /portfolio/holdings": fixed(200, `{"status":"success","data":[
	{"tradingsymbol":"INFY","exchange":"NSE","quantity":8,"t1_quantity":2,"average_price":1500,"last_price":1600,"pnl":800}]}`)}, nil)
	if t1, err := s3.exg.FetchPositions(nil, map[string]interface{}{ParamHoldings: true}); err != nil || len(t1) != 1 || t1[0].Contracts != 10 || t1[0].Frozen != 2 {
		t.Fatalf("t1 holding %v %v", t1, err)
	}
	if hold[0].Frozen != 0 { // AARON: recorded holding, quantity 1, t1_quantity 0
		t.Fatalf("frozen %+v", hold[0])
	}
	// derivative positions are in lots, negative quantity is short
	s2 := stubServer(t, map[string]handler{"GET /portfolio/positions": fixed(200, `{"status":"success","data":{"net":[
	{"tradingsymbol":"NIFTY26DECFUT","exchange":"NFO","quantity":-130,"average_price":25000,"last_price":24990,"pnl":1300,"realised":0}]}}`)}, nil)
	pos, err = s2.exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 1 {
		t.Fatalf("%v %v", pos, err)
	}
	if p := pos[0]; p.Side != banexg.PosSideShort || p.Contracts != 2 || p.ContractSize != 65 || p.Symbol != "NIFTY/INR:INR-261229" ||
		p.Notional != 130*24990 || p.UnrealizedPnl != 1300 {
		t.Fatalf("short %+v", p)
	}
}

func orderNum(v float64) utils.Num { return utils.Num(v) }

func TestOrderQuota(t *testing.T) {
	var q orderQuota
	now := int64(1_800_000_000_000)
	for i := 0; i < maxOrdersPerMin; i++ {
		if err := q.place(now + int64(i)); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := q.place(now + 1000); err == nil || err.Code != errs.CodeRateLimit {
		t.Fatalf("minute quota: %v", err)
	}
	if err := q.place(now + 61000); err != nil {
		t.Fatalf("minute window should have slid: %v", err)
	}
	// the daily quota counts across minutes and resets on the next IST day
	q = orderQuota{}
	for i := 0; i < maxOrdersPerDay; i++ {
		if err := q.place(now + int64(i)*1000); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := q.place(now + int64(maxOrdersPerDay)*1000); err == nil || err.Code != errs.CodeRateLimit {
		t.Fatalf("day quota: %v", err)
	}
	if err := q.place(now + 36*3600*1000); err != nil {
		t.Fatalf("new day: %v", err)
	}
	for i := 0; i < maxModifies; i++ {
		if err := q.modify(now, "1"); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := q.modify(now, "1"); err == nil || err.Code != errs.CodeRateLimit {
		t.Fatalf("modify quota: %v", err)
	}
	if err := q.modify(now, "2"); err != nil {
		t.Fatalf("other order: %v", err)
	}
}

func TestSlippageProtection(t *testing.T) {
	if v := protection(&banexg.OrderOpts{Slippage: 0.07}, map[string]interface{}{}, -1); v != 7 {
		t.Fatalf("slippage: %v", v)
	}
	if v := protection(&banexg.OrderOpts{}, map[string]interface{}{}, -1); v != -1 {
		t.Fatalf("default: %v", v)
	}
}
