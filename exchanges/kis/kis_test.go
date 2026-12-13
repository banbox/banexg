package kis

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banbox/banexg/banexgtest"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"golang.org/x/text/encoding/korean"
)

var testdata = banexgtest.Fixture

// masterRow builds one row of a master file: the code (9), standard code (12) and EUC-KR name, then the fixed width
// tail with the group code, base price, trading unit and the halt flag at the offsets of the layout.
func masterRow(lay masterLayout, code, name, group string, basePx, lot int, halt bool) []byte {
	tail := bytes.Repeat([]byte{'0'}, lay.tail)
	copy(tail, group)
	copy(tail[lay.basePx:], leftPad(strconv.Itoa(basePx), 9))
	copy(tail[lay.lot:], leftPad(strconv.Itoa(lot), 5))
	tail[lay.halt] = 'N'
	if halt {
		tail[lay.halt] = 'Y'
	}
	nameBytes, _ := korean.EUCKR.NewEncoder().Bytes([]byte(name))
	row := []byte(code + strings.Repeat(" ", 9-len(code)) + "KR7" + code + "003" + " ")
	row = append(row, nameBytes...)
	return append(row, tail...)
}

func leftPad(s string, n int) string { return strings.Repeat("0", n-len(s)) + s }

func masterZip(t *testing.T, lay masterLayout, rows ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(lay.file)
	for _, r := range rows {
		_, _ = w.Write(append(r, "\r\n"...))
	}
	_ = zw.Close()
	return buf.Bytes()
}

type recorded = banexgtest.Req

// handler answers a request; it may set response headers on w and returns the status and body.
type handler func(w http.ResponseWriter, r *http.Request) (int, string)

func fixed(status int, body string) handler {
	return func(http.ResponseWriter, *http.Request) (int, string) { return status, body }
}

type stub struct {
	exg  *Kis
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []recorded
	hits map[string]int
}

func (s *stub) requests(path string) []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res []recorded
	for _, r := range s.reqs {
		if strings.HasSuffix(r.Path, path) {
			res = append(res, r)
		}
	}
	return res
}

func (s *stub) last(path string) recorded {
	rs := s.requests(path)
	return rs[len(rs)-1]
}

func (s *stub) form(path string) map[string]string {
	r := s.last(path)
	res := map[string]string{}
	if r.Body != "" {
		_ = json.Unmarshal([]byte(r.Body), &res)
	}
	for k, v := range mustQuery(r.Query) {
		res[k] = v
	}
	return res
}

func mustQuery(q string) map[string]string {
	res := map[string]string{}
	for _, kv := range strings.Split(q, "&") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			res[k] = v
		}
	}
	return res
}

const (
	tokenBody    = `{"access_token":"tok-%d","token_type":"Bearer","expires_in":86400,"access_token_token_expired":"2099-01-01 00:00:00"}`
	approvalBody = `{"approval_key":"appr-1"}`
)

// stubServer serves the master files and the REST endpoints; extra maps "METHOD path" to a handler that overrides them.
func stubServer(t *testing.T, extra map[string]handler, opts map[string]interface{}) *stub {
	t.Helper()
	s := &stub{hits: map[string]int{}}
	kospi, kosdaq := masters[0], masters[1]
	files := map[string][]byte{
		"/master/kospi_code.mst.zip": masterZip(t, kospi,
			masterRow(kospi, "005930", "삼성전자", "ST", 72300, 1, false),
			masterRow(kospi, "000660", "SK하이닉스", "ST", 200000, 1, false),
			masterRow(kospi, "069500", "KODEX 200", "EF", 41000, 1, false),
			masterRow(kospi, "000020", "동화약품", "ST", 8000, 1, true)),
		"/master/kosdaq_code.mst.zip": masterZip(t, kosdaq, masterRow(kosdaq, "247540", "에코프로비엠", "ST", 150000, 1, false)),
	}
	static := map[string]string{
		"GET /uapi/domestic-stock/v1/quotations/inquire-price":                "price.json",
		"GET /uapi/domestic-stock/v1/quotations/inquire-asking-price-exp-ccn": "asking.json",
		"GET /uapi/domestic-stock/v1/trading/inquire-balance":                 "balance.json",
		"POST /uapi/domestic-stock/v1/trading/order-cash":                     "order_ack.json",
		"POST /uapi/domestic-stock/v1/trading/order-rvsecncl":                 "order_ack.json",
		"GET /uapi/domestic-stock/v1/trading/inquire-daily-ccld":              "ccld.json",
		"GET /uapi/domestic-stock/v1/quotations/chk-holiday":                  "holiday.json",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.Path
		s.mu.Lock()
		s.reqs = append(s.reqs, recorded{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body), Header: r.Header.Clone()})
		s.hits[key]++
		n := s.hits[key]
		s.mu.Unlock()
		if data, ok := files[r.URL.Path]; ok {
			_, _ = w.Write(data)
			return
		}
		status, out := 404, `{"rt_cd":"1","msg_cd":"NO_STUB","msg1":"no stub"}`
		switch {
		case extra[key] != nil:
			status, out = extra[key](w, r)
		case key == "POST /oauth2/tokenP":
			status, out = 200, strings.Replace(tokenBody, "%d", strconv.Itoa(n), 1)
		case key == "POST /oauth2/Approval":
			status, out = 200, approvalBody
		case static[key] != "":
			today, yday := time.Now().In(seoul).Format("20060102"), time.Now().In(seoul).AddDate(0, 0, -1).Format("20060102")
			out = strings.NewReplacer("{TODAY}", today, "{YDAY}", yday).Replace(testdata(t, static[key]))
			status = 200
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(out))
	}))
	t.Cleanup(srv.Close)
	options := map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret", banexg.OptUID: "12345678-01",
		OptHtsID: "htsid", banexg.OptProxy: "no", banexg.OptHosts: map[string]interface{}{HostMaster: srv.URL + "/master"}}
	for k, v := range opts {
		options[k] = v
	}
	exg, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostRest] = srv.URL
	exg.RateLimit = 1
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	s.exg, s.srv = exg, srv
	return s
}

func TestMasterParsing(t *testing.T) {
	s := stubServer(t, nil, nil)
	if len(s.exg.Markets) != 5 {
		t.Fatalf("markets: %d", len(s.exg.Markets))
	}
	m, err := s.exg.GetMarket("005930.KS")
	if err != nil || m.ID != "005930" || m.Info.Map()["name"] != "삼성전자" || m.Asset != banexg.AssetStock || m.ExgReal != "XKRX" ||
		m.Quote != "KRW" || !m.Active || m.TimeZone != "Asia/Seoul" || m.Precision.Amount != 1 || m.Info.Map()["basePrice"] != 72300.0 {
		t.Fatalf("005930.KS: %v %+v", err, m)
	}
	if etf, _ := s.exg.GetMarket("069500.KS"); etf == nil || etf.Asset != banexg.AssetETF {
		t.Fatalf("etf: %+v", etf)
	}
	if halted, _ := s.exg.GetMarket("000020.KS"); halted == nil || halted.Active {
		t.Fatalf("halted: %+v", halted)
	}
	if q, _ := s.exg.GetMarket("247540.KQ"); q == nil || q.ExgReal != "XKOS" || q.ListingMIC() != "XKOS" || q.CalendarMIC() != "XKRX" || q.TimeZone != "Asia/Seoul" || q.Info.Map()["board"] != "KOSDAQ" || q.Info.Map()["name"] != "에코프로비엠" || q.Info.Map()["basePrice"] != 150000.0 {
		t.Fatalf("kosdaq: %+v", q)
	}
	if got := s.exg.MarketByID("247540", banexg.MarketSpot); got == nil || got.Symbol != "247540.KQ" {
		t.Fatalf("by id: %+v", got)
	}
}

func TestSeededMarkets(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptSymbols: []string{"005930.KS", "247540.KQ"}, banexg.OptProxy: "no"})
	if err != nil {
		t.Fatal(err)
	}
	mk, err := exg.LoadMarkets(false, nil)
	if err != nil || len(mk) != 2 || mk["247540.KQ"].ID != "247540" {
		t.Fatalf("%v %v", err, mk)
	}
}

func TestMarketNames(t *testing.T) {
	m := buildMarket("005930", "KR7005930003", boardKOSPI, "삼성전자", "ST", 1, 70000, "")
	if m.NameIn(banexg.LangKo) != "삼성전자" || len(m.Names) != 1 {
		t.Fatalf("names: %v", m.Names)
	}
}

func TestTickSize(t *testing.T) {
	cases := []struct {
		price float64
		board string
		etf   bool
		tick  float64
	}{
		{1999, boardKOSPI, false, 1}, {2000, boardKOSPI, false, 5}, {19990, boardKOSPI, false, 10}, {20000, boardKOSPI, false, 50},
		{71500, boardKOSPI, false, 100}, {200000, boardKOSPI, false, 500}, {500000, boardKOSPI, false, 1000},
		{300000, boardKOSDQ, false, 100}, {5000, boardKOSPI, true, 5}, {1500, boardKOSPI, true, 1},
	}
	for _, c := range cases {
		m := &banexg.Market{Ticks: ticksOf(c.board, c.etf)}
		if got := m.TickAt(c.price); got != c.tick {
			t.Errorf("tick(%v %s etf=%v) = %v, want %v", c.price, c.board, c.etf, got, c.tick)
		}
	}
}

// rows downloaded from the live master files (2026-12-08): the standard code is the ISIN, the lot 0 or 1, the tick
// table follows the board and the kind, and the sessions are the calendar's template
func TestMasterSample(t *testing.T) {
	load := func(lay masterLayout, name string) map[string]*banexg.Market {
		var rows [][]byte
		for _, r := range strings.Split(testdata(t, name), "\n") {
			if r != "" {
				rows = append(rows, []byte(r))
			}
		}
		items, err := parseMaster(masterZip(t, lay, rows...), lay)
		if err != nil {
			t.Fatal(err)
		}
		res := map[string]*banexg.Market{}
		for _, m := range items {
			res[m.ID] = m
		}
		return res
	}
	kospi, kosdaq := load(masters[0], "master_kospi_sample.mst"), load(masters[1], "master_kosdaq_sample.mst")
	for m, want := range map[*banexg.Market]string{kospi["005930"]: "KR7005930003", kospi["069500"]: "KR7069500007", kosdaq["247540"]: "KR7247540008"} {
		if m.Rules == nil || m.Rules.PriceLimit != banexg.TriYes || m.Stock == nil || m.Stock.ISIN != want || m.Stock.LotSize != 1 || len(m.Sessions) != 3 || m.Sessions[1].End != 15*60+20 {
			t.Errorf("%s: %+v %+v", m.Symbol, m.Stock, m.Sessions)
		}
	}
	if m := kospi["005930"]; m.TickAt(71500) != 100 || m.TickAt(200000) != 500 {
		t.Errorf("KOSPI ticks %+v", m.Ticks)
	}
	if m := kosdaq["247540"]; m.TickAt(300000) != 100 {
		t.Errorf("KOSDAQ ticks %+v", m.Ticks)
	}
	if m := kospi["069500"]; m.Asset != banexg.AssetETF || m.TickAt(41000) != 5 || m.TickAt(1500) != 1 {
		t.Errorf("ETF %+v", m.Ticks)
	}
	if &kospi["005930"].Ticks[0] != &kospi["000020"].Ticks[0] { // one shared slice per kind
		t.Error("ticks are copied per market")
	}
	if px, err := (&Kis{Exchange: &banexg.Exchange{}}).PrecPrice(kospi["005930"], 71549); err != nil || px != 71500 {
		t.Errorf("round 71549 = %v %v", px, err)
	}
}

func TestTokenAndHeaders(t *testing.T) {
	s := stubServer(t, nil, nil)
	for i := 0; i < 3; i++ {
		if _, err := s.exg.FetchTicker("005930.KS", nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(s.requests("/oauth2/tokenP")); n != 1 {
		t.Fatalf("token requests: %d", n)
	}
	tok := s.last("/oauth2/tokenP")
	var body map[string]string
	if err := json.Unmarshal([]byte(tok.Body), &body); err != nil || len(body) != 3 || body["appkey"] != "key" ||
		body["appsecret"] != "secret" || body["grant_type"] != "client_credentials" {
		t.Fatalf("token body: %s", tok.Body)
	}
	r := s.last("/inquire-price")
	if r.Header.Get("authorization") != "Bearer tok-1" || r.Header.Get("appkey") != "key" || r.Header.Get("appsecret") != "secret" ||
		r.Header.Get("tr_id") != "FHKST01010100" || r.Header.Get("custtype") != "P" {
		t.Fatalf("headers: %v", r.Header)
	}
	if r.Query != "FID_COND_MRKT_DIV_CODE=J&FID_INPUT_ISCD=005930" {
		t.Fatalf("query: %s", r.Query)
	}
}

func TestTokenRenewOnExpiry(t *testing.T) {
	var calls int
	s := stubServer(t, map[string]handler{"GET /uapi/domestic-stock/v1/quotations/inquire-price": func(_ http.ResponseWriter, r *http.Request) (int, string) {
		calls++
		if r.Header.Get("authorization") == "Bearer tok-1" {
			return 500, `{"rt_cd":"1","msg_cd":"EGW00123","msg1":"기간이 만료된 token 입니다."}`
		}
		return 200, testdata(t, "price.json")
	}}, nil)
	tk, err := s.exg.FetchTicker("005930.KS", nil)
	if err != nil || tk.Last != 71500 || calls != 2 || len(s.requests("/oauth2/tokenP")) != 2 {
		t.Fatalf("%v calls=%d tokens=%d", err, calls, len(s.requests("/oauth2/tokenP")))
	}
}

// temp_stop_yn (temporary trading halt) of the price answer is the ticker status
func TestTickerStatus(t *testing.T) {
	halted := strings.Replace(testdata(t, "price.json"), `"temp_stop_yn":"N"`, `"temp_stop_yn":"Y"`, 1)
	s := stubServer(t, map[string]handler{"GET /uapi/domestic-stock/v1/quotations/inquire-price": func(w http.ResponseWriter, r *http.Request) (int, string) {
		return 200, halted
	}}, nil)
	if tk, err := s.exg.FetchTicker("005930.KS", nil); err != nil || tk.Status != banexg.StatusSuspended {
		t.Fatalf("%v %+v", err, tk)
	}
	s = stubServer(t, nil, nil)
	if tk, err := s.exg.FetchTicker("005930.KS", nil); err != nil || tk.Status != "" {
		t.Fatalf("%v %+v", err, tk)
	}
}

func TestPaperTradingTrID(t *testing.T) {
	for tr, want := range map[string]string{"TTTC0012U": "VTTC0012U", "CTSC9215R": "VTSC9215R", "FHKST01010100": "FHKST01010100"} {
		if got := trForEnv(tr, true); got != want {
			t.Errorf("%s -> %s, want %s", tr, got, want)
		}
		if got := trForEnv(tr, false); got != tr {
			t.Errorf("prod %s -> %s", tr, got)
		}
	}
	exg, err := New(map[string]interface{}{banexg.OptEnv: "test", banexg.OptProxy: "no"})
	if err != nil || exg.GetHost(HostRest) != "https://openapivts.koreainvestment.com:29443" || exg.RateLimit < 1000 ||
		exg.GetHost(HostWs) != "ws://ops.koreainvestment.com:31000/tryitout" {
		t.Fatalf("test env: %v %v %v", err, exg.GetHost(HostRest), exg.RateLimit)
	}
}

func TestTicker(t *testing.T) {
	s := stubServer(t, nil, nil)
	tk, err := s.exg.FetchTicker("005930.KS", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Symbol != "005930.KS" || tk.Last != 71500 || tk.Close != 71500 || tk.Open != 72000 || tk.High != 72500 || tk.Low != 71000 ||
		tk.UpperLimit != 94000 || tk.LowerLimit != 50700 || tk.PreviousClose != 72300 || tk.Change != -800 ||
		math.Abs(tk.Percentage-(-800.0/72300*100)) > 1e-9 || tk.BaseVolume != 7000000 || tk.QuoteVolume != 5e11 {
		t.Fatalf("ticker: %+v", tk)
	}
	prices, err := banexgtest.PriceMap(s.exg, "005930.KS", nil)
	if err != nil || prices["005930.KS"] != 71500 {
		t.Fatalf("prices: %v %v", err, prices)
	}
	if _, err = s.exg.FetchTickers(nil, nil); err == nil {
		t.Fatal("tickers without symbols must fail")
	}
	// the exchange param selects the market division
	if _, err = s.exg.FetchTicker("005930.KS", map[string]interface{}{ParamExchange: "NXT"}); err != nil {
		t.Fatal(err)
	}
	if q := s.last("/inquire-price").Query; !strings.Contains(q, "FID_COND_MRKT_DIV_CODE=NX") {
		t.Fatalf("query: %s", q)
	}
	if _, err = s.exg.FetchTicker("005930.KS", map[string]interface{}{ParamExchange: "XX"}); err == nil {
		t.Fatal("bad exchange must fail")
	}
}

func TestSignedChange(t *testing.T) {
	cases := []struct {
		v    float64
		sign string
		want float64
	}{{800, "5", -800}, {-800, "5", -800}, {800, "2", 800}, {-800, "2", 800}, {800, "4", -800}, {800, "3", 0}, {800, "1", 800}, {-5, "", -5}}
	for _, c := range cases {
		if got := signedChange(c.v, c.sign); got != c.want {
			t.Errorf("signedChange(%v,%q)=%v want %v", c.v, c.sign, got, c.want)
		}
	}
}

func TestOrderBook(t *testing.T) {
	s := stubServer(t, nil, nil)
	ob, err := s.exg.FetchOrderBook("005930.KS", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ob.Symbol != "005930.KS" || ob.Asks.Depth != 3 || ob.Bids.Depth != 3 || ob.Limit != 10 {
		t.Fatalf("book: %+v", ob)
	}
	if p, q := ob.Asks.Level(0); p != 71600 || q != 100 {
		t.Fatalf("ask0: %v %v", p, q)
	}
	if p, q := ob.Bids.Level(2); p != 71300 || q != 350 {
		t.Fatalf("bid2: %v %v", p, q)
	}
	if ob.TimeStamp%1000 != 0 || time.UnixMilli(ob.TimeStamp).In(seoul).Format("150405") != "101530" {
		t.Fatalf("time: %v", time.UnixMilli(ob.TimeStamp).In(seoul))
	}
}

func TestBalanceAndPositions(t *testing.T) {
	s := stubServer(t, nil, nil)
	bal, err := s.exg.FetchBalance(nil)
	if err != nil {
		t.Fatal(err)
	}
	if bal.Total["KRW"] != 1665000 || bal.Free["KRW"] != 950000 || bal.Used["KRW"] != 715000 || bal.Info.Map()["dnca_tot_amt"] != "1000000" {
		t.Fatalf("balance: %+v", bal)
	}
	f := s.form("/inquire-balance")
	if f["CANO"] != "12345678" || f["ACNT_PRDT_CD"] != "01" || f["INQR_DVSN"] != "02" || s.last("/inquire-balance").Header.Get("tr_id") != "TTTC8434R" {
		t.Fatalf("balance request: %v", f)
	}
	pos, err := s.exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 1 { // the closed 000660 line is dropped
		t.Fatalf("positions: %v %d", err, len(pos))
	}
	p := pos[0]
	if p.Symbol != "005930.KS" || p.Contracts != 10 || p.EntryPrice != 70000 || p.MarkPrice != 71500 || p.Notional != 715000 ||
		p.Frozen != 0 || p.UnrealizedPnl != 15000 || p.Side != banexg.PosSideLong || p.Percentage != 2.14 {
		t.Fatalf("position: %+v", p)
	}
}

func TestBalancePagination(t *testing.T) {
	calls := 0
	s := stubServer(t, map[string]handler{"GET /uapi/domestic-stock/v1/trading/inquire-balance": func(w http.ResponseWriter, r *http.Request) (int, string) {
		calls++
		if calls == 1 {
			w.Header().Set("tr_cont", "M")
			return 200, `{"ctx_area_fk100":"FK","ctx_area_nk100":"NK","output1":[{"pdno":"005930","hldg_qty":"1"}],"output2":[{"tot_evlu_amt":"5","prvs_rcdl_excc_amt":"5"}],"rt_cd":"0"}`
		}
		if r.Header.Get("tr_cont") != "N" || r.URL.Query().Get("CTX_AREA_FK100") != "FK" || r.URL.Query().Get("CTX_AREA_NK100") != "NK" {
			return 400, "bad continuation"
		}
		w.Header().Set("tr_cont", "D")
		return 200, `{"output1":[{"pdno":"000660","hldg_qty":"2"}],"output2":[{"tot_evlu_amt":"9"}],"rt_cd":"0"}`
	}}, nil)
	pos, err := s.exg.FetchPositions(nil, nil)
	if err != nil || len(pos) != 2 || calls != 2 {
		t.Fatalf("%v %d calls=%d", err, len(pos), calls)
	}
}

func TestErrorMapping(t *testing.T) {
	gw := mapApiError(&banexg.Entry{}, 403, testdata(t, "err_gateway.json"))
	if gw == nil || gw.Code != errs.CodeAccKeyError || !strings.Contains(gw.Error(), "EGW00103") {
		t.Fatalf("gateway: %v", gw)
	}
	if e := mapApiError(&banexg.Entry{}, 500, testdata(t, "err_gateway_500.json")); e == nil || e.Code != errs.CodeAccKeyError {
		t.Fatalf("500: %v", e)
	}
	if e := mapApiError(&banexg.Entry{}, 500, `{"rt_cd":"1","msg_cd":"EGW00201","msg1":"초당 거래건수를 초과하였습니다."}`); e == nil || e.Code != errs.CodeRateLimit {
		t.Fatalf("rate limit: %v", e)
	}
	if e := mapApiError(&banexg.Entry{}, 502, "<html>bad gateway</html>"); e != nil {
		t.Fatalf("read 5xx must use the shared mapping: %v", e)
	}
	order := &banexg.Entry{Risky: true}
	for msg, code := range map[string]int{
		"APBK0952 주문가능금액을 초과 했습니다": errs.CodeInsufficientFunds, "호가단위를 확인하십시오": errs.CodePrecisionViolation,
		"모의투자 영업일이 아닙니다": errs.CodeMarketUnavailable, "알 수 없는 오류": errs.CodeOrderRejected,
	} {
		body := `{"rt_cd":"1","msg_cd":"X","msg1":"` + msg + `"}`
		if e := mapBodyError(order, 200, body); e == nil || e.Code != code {
			t.Errorf("%s: %v want %d", msg, e, code)
		}
	}
	if e := mapBodyError(order, 200, `{"rt_cd":"0","msg_cd":"APBK0013","msg1":"ok"}`); e != nil {
		t.Fatalf("success: %v", e)
	}
	if e := mapBodyError(order, 200, `{"access_token":"x"}`); e != nil {
		t.Fatalf("token body: %v", e)
	}
}

func TestBodyErrorThroughRequest(t *testing.T) {
	s := stubServer(t, map[string]handler{"POST /uapi/domestic-stock/v1/trading/order-cash": fixed(200,
		`{"rt_cd":"1","msg_cd":"APBK0952","msg1":"주문가능금액을 초과 했습니다."}`)}, nil)
	_, err := s.exg.CreateOrder("005930.KS", "limit", "buy", 1, 71000, nil)
	if err == nil || err.Code != errs.CodeInsufficientFunds {
		t.Fatalf("err: %v", err)
	}
	if n := len(s.requests("/order-cash")); n != 1 {
		t.Fatalf("a failed order must not be retried: %d", n)
	}
}

func TestCalendar(t *testing.T) {
	s := stubServer(t, nil, nil)
	start := seoulMS("20261208", "")
	days, err := s.exg.FetchCalendar("005930.KS", start, seoulMS("20261213", ""), nil)
	if err != nil || len(days) != 4 {
		t.Fatalf("calendar: %v %d", err, len(days))
	}
	d := days[0]
	if d.Date != "2026-12-08" || len(d.Sessions) != 3 || d.Sessions[1].Kind != banexg.SessionRegular ||
		d.Sessions[1].Start != start+9*3600000 || d.Sessions[1].End != start+15*3600000+20*60000 ||
		d.Sessions[2].End != start+15*3600000+30*60000 || d.Sessions[0].Start != start+8*3600000+30*60000 {
		t.Fatalf("day: %+v", d)
	}
	if s.last("/chk-holiday").Header.Get("tr_id") != "CTCA0903R" || s.form("/chk-holiday")["BASS_DT"] != "20261208" {
		t.Fatalf("request: %+v", s.last("/chk-holiday"))
	}
	if err = banexg.CheckCalendar(days, seoul); err != nil {
		t.Fatal(err)
	}
	if _, err = s.exg.FetchCalendar("XNYS", start, start, nil); err == nil || err.Code != errs.CodeUnsupportMarket {
		t.Fatalf("another exchange must not get the KRX calendar: %v", err)
	}
	if one, err := s.exg.FetchCalendar("XKRX", start, start+3600000, nil); err != nil || len(one) != 1 || one[0].Date != "2026-12-08" {
		t.Fatalf("mic, single day: %v %v", err, one)
	}
	paper, _ := New(map[string]interface{}{banexg.OptEnv: "test", banexg.OptProxy: "no"})
	if _, err = paper.FetchCalendar("", 0, 0, nil); err == nil {
		t.Fatal("paper trading has no calendar")
	}
}

// halt, liquidation trading and administrative issue flags become Market.Status
func TestMasterStatus(t *testing.T) {
	lay := masters[0]
	row := func(code string, off int) []byte {
		r := masterRow(lay, code, "x", "ST", 1000, 1, false)
		if off > 0 {
			r[len(r)-lay.tail+off] = 'Y'
		}
		return r
	}
	items, err := parseMaster(masterZip(t, lay, row("000001", 0), row("000002", lay.halt), row("000003", lay.halt+1), row("000004", lay.a)), lay)
	if err != nil || len(items) != 4 {
		t.Fatalf("%v %v", err, items)
	}
	for i, want := range []struct {
		status string
		active bool
	}{{"", true}, {banexg.StatusSuspended, false}, {banexg.StatusDelisting, true}, {banexg.StatusRisk, true}} {
		if items[i].Status != want.status || items[i].Active != want.active {
			t.Errorf("%s: status %q active %v", items[i].ID, items[i].Status, items[i].Active)
		}
	}
}
