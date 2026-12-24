package kucoin

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/utils"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

// testdata holds the response examples of the official API specification (kucoin-universal-sdk/spec).
func loadData(t *testing.T, name string) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	data, err2 := parseEnvelope(string(raw))
	if err2 != nil {
		t.Fatal(err2)
	}
	return data
}

type recorded = banexgtest.Req

// stubServer serves the public market lists from testdata, records every request and answers other
// "METHOD /path" keys from extra (raw response bodies); unknown paths get a 404 error body.
func stubServer(t *testing.T, extra map[string]string) (*KuCoin, *[]recorded) {
	t.Helper()
	routes := banexgtest.Routes{"GET /api/v2/symbols": banexgtest.OK(banexgtest.Fixture(t, "spot_symbols.json")),
		"GET /api/v1/contracts/active": banexgtest.OK(banexgtest.Fixture(t, "fut_contracts.json"))}
	for k, v := range extra {
		routes[k] = banexgtest.OK(v)
	}
	srv := banexgtest.NewStub(t, banexgtest.Table("", banexgtest.Reply{404, `{"code":"400100","msg":"no stub"}`}, routes))
	exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptApiSecret: "secret", banexg.OptPassword: "pass"})
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostSpot], exg.Hosts.Prod[HostFutures] = srv.URL, srv.URL
	if _, err = exg.LoadMarkets(false, nil); err != nil {
		t.Fatal(err)
	}
	return exg, srv.Log()
}

func last(reqs *[]recorded) recorded { return (*reqs)[len(*reqs)-1] }

func TestSignVectors(t *testing.T) {
	// expected values computed independently with openssl: echo -n <payload> | openssl dgst -sha256 -hmac secret -binary | base64
	got, err := signRequest("secret", "1700000000000", "POST", "/api/v1/hf/orders", `{"a":1}`)
	if err != nil || got != "YPTxFkj6l7cYQZhTzL4hREetZZyJSzov/HZ7gsontn4=" {
		t.Fatalf("sign: %v %s", err, got)
	}
	got, err = signRequest("secret", "1700000000000", "GET", "/api/v1/accounts?type=trade", "")
	if err != nil || got != "CYlAPWPBsrrIibcANyIBMRGzkUEWzmPVO7IuftVMD3o=" {
		t.Fatalf("sign query: %v %s", err, got)
	}
	got, err = signPassphrase("secret", "pass")
	if err != nil || got != "5sWmbVCOKjHTC6QsbNtTLaVSV6j3Lytz0LaHyiow0EE=" {
		t.Fatalf("passphrase: %v %s", err, got)
	}
}

func TestMarketParsing(t *testing.T) {
	exg, _ := stubServer(t, nil)
	spot, err := exg.GetMarket("BTC/USDT")
	if err != nil || spot.ID != "BTC-USDT" || !spot.Spot || spot.Precision.Price != 0.1 || spot.Precision.Amount != 1e-8 || !spot.Active {
		t.Fatalf("spot: %v %+v", err, spot)
	}
	lin, err := exg.GetMarket("BTC/USDT:USDT")
	if err != nil || lin.ID != "XBTUSDTM" || lin.Type != banexg.MarketLinear || lin.ContractSize != 0.001 || lin.Settle != "USDT" ||
		lin.Precision.Amount != 0.001 || lin.Precision.Price != 0.1 || !lin.Active {
		t.Fatalf("linear: %v %+v", err, lin)
	}
	if m := exg.MarketByID("XBTUSDTM", banexg.MarketLinear); m != lin {
		t.Fatal("id lookup")
	}
	inv := parseContract(exg, &Contract{Symbol: "XBTUSDM", Type: contractPerp, BaseCurrency: "XBT", QuoteCurrency: "USD", SettleCurrency: "XBT",
		Multiplier: -1, LotSize: 1, TickSize: 0.1, IsInverse: true, Status: "Open"})
	if inv.Symbol != "BTC/USD:BTC" || inv.Type != banexg.MarketInverse || inv.ContractSize != 1 || inv.Settle != "BTC" || inv.Precision.Amount != 1 {
		t.Fatalf("inverse: %+v", inv)
	}
}

func TestTickerAndKlineParsing(t *testing.T) {
	exg, _ := stubServer(t, nil)
	tickers, _, err := utils.DecodeItem[SpotTickers](loadData(t, "spot_tickers"))
	if err != nil {
		t.Fatal(err)
	}
	tk := parseSpotTicker(exg, &tickers.Ticker[0], 1)
	if tk.Symbol != "BTC/USDT" || tk.Bid != 67192.5 || tk.Ask != 67192.6 || math.Abs(tk.Percentage+98.5/67291.5*100) > 1e-9 || tk.PreviousClose != 67291.5 || tk.Open != 67193+98.5 || tk.QuoteVolume != 124068431.06726933 {
		t.Fatalf("spot ticker: %+v", tk)
	}
	spotK, err := parseSpotKlines(loadData(t, "spot_candles"))
	if err != nil || len(spotK) == 0 || spotK[0].Time != 1566789720000 || spotK[0].Open != 10411.5 || spotK[0].Close != 10401.9 ||
		spotK[0].High != 10411.5 || spotK[0].Low != 10396.3 || spotK[0].Volume != 29.11357276 {
		t.Fatalf("spot klines: %v %+v", err, spotK)
	}
	lin, _ := exg.GetMarket("BTC/USDT:USDT")
	futK, err := parseFutKlines(loadData(t, "fut_klines"), lin)
	if err != nil || len(futK) != 3 || futK[0].Open != 60791.1 || futK[0].High != 61035 || futK[0].Low != 58940 || futK[0].Close != 60300 ||
		futK[0].Volume != 5501167*0.001 {
		t.Fatalf("fut klines: %v %+v", err, futK[0])
	}
	futQ, _, _ := utils.DecodeList[FutTicker](loadData(t, "fut_tickers"))
	c := &Contract{Symbol: "XBTUSDTM", LastTradePrice: 100, VolumeOf24h: 5, TurnoverOf24h: 500, PriceChgPct: 0.01, PriceChg: 1}
	ft := parseFutTicker(c, futQ[0], lin, 1)
	if ft.Symbol != "BTC/USDT:USDT" || ft.BaseVolume != 5 || ft.QuoteVolume != 500 || ft.PreviousClose != 99 || math.Abs(ft.Percentage-100.0/99) > 1e-9 || ft.Bid != float64(futQ[0].BestBidPrice) ||
		ft.BidVolume != float64(futQ[0].BestBidSize)*0.001 {
		t.Fatalf("fut ticker: %+v", ft)
	}
	book, _, err := utils.DecodeItem[Book](loadData(t, "fut_book"))
	if err != nil {
		t.Fatal(err)
	}
	ob := parseBook(lin, book, 5)
	if ob.Symbol != "BTC/USDT:USDT" || ob.Bids.Depth == 0 || ob.Nonce != 1697895963339 || ob.Bids.Size[0] != float64(book.Bids[0][1])*0.001 {
		t.Fatalf("fut book: %+v", ob)
	}
}

func TestOrderParsing(t *testing.T) {
	exg, _ := stubServer(t, nil)
	spotM, _ := exg.GetMarket("BTC/USDT")
	linM, _ := exg.GetMarket("BTC/USDT:USDT")
	so, info, err := utils.DecodeItem[Order](loadData(t, "spot_order"))
	if err != nil {
		t.Fatal(err)
	}
	o := parseOrder(so, info, spotM)
	if o.ID != "6717422bd51c29000775ea03" || o.Status != banexg.OdStatusFilled || o.Filled != 0.00001 || o.Amount != 0.00001 ||
		o.Cost != 0.677176 || o.Fee.Currency != "USDT" || o.Fee.Cost != 0.000677176 || o.ClientOrderID != "5c52e11203aa677f33e493fb" || o.Info == nil {
		t.Fatalf("spot order: %+v", o)
	}
	fo, info, err := utils.DecodeItem[Order](loadData(t, "fut_order"))
	if err != nil {
		t.Fatal(err)
	}
	o = parseOrder(fo, info, linM)
	if o.Status != banexg.OdStatusOpen || o.Amount != 0.001 || o.Filled != 0 || o.Remaining != 0.001 || o.Side != "buy" || o.Price != 0.1 || o.Timestamp != 1729236185949 {
		t.Fatalf("futures order: %+v", o)
	}
	cases := []struct {
		o      Order
		market *banexg.Market
		want   string
	}{
		{Order{Size: 10, DealSize: 4, Active: true}, spotM, banexg.OdStatusPartFilled},
		{Order{Size: 10, DealSize: 4, CancelExist: true}, spotM, banexg.OdStatusCanceled},
		{Order{Size: 10, DealSize: 10}, spotM, banexg.OdStatusFilled},
		{Order{Size: 10, Funds: 5, DealSize: 0, CancelExist: true}, spotM, banexg.OdStatusCanceled},
		{Order{Size: 10, IsActive: true, Status: "open"}, linM, banexg.OdStatusOpen},
		{Order{Size: 10, DealSize: 3, IsActive: true, Status: "open"}, linM, banexg.OdStatusPartFilled},
		{Order{Size: 10, DealSize: 10, Status: "done"}, linM, banexg.OdStatusFilled},
		{Order{Size: 10, DealSize: 3, CancelExist: true, Status: "done"}, linM, banexg.OdStatusCanceled},
	}
	if parseOrder(&Order{Size: 1}, nil, linM).PositionSide != banexg.PosSideBoth || parseOrder(&Order{Size: 1}, nil, spotM).PositionSide != "" {
		t.Errorf("futures orders are one-way (both), spot has no position side")
	}
	for i, c := range cases {
		if got := parseOrder(&c.o, nil, c.market).Status; got != c.want {
			t.Errorf("case %d: status %s, want %s", i, got, c.want)
		}
	}
	// spot market buy sized by funds reports the filled quantity as amount
	mo := parseOrder(&Order{Type: "market", Funds: 100, DealSize: 2, DealFunds: 90}, nil, spotM)
	if mo.Amount != 2 || mo.Average != 45 {
		t.Fatalf("funds market order: %+v", mo)
	}
}

func TestPositionAndBalanceParsing(t *testing.T) {
	exg, _ := stubServer(t, nil)
	lin, _ := exg.GetMarket("BTC/USDT:USDT")
	items, infos, err := utils.DecodeList[FutPosition](loadData(t, "fut_positions"))
	if err != nil {
		t.Fatal(err)
	}
	p := parsePosition(items[0], infos[0], lin)
	if p.Side != banexg.PosSideLong || p.Contracts != 0.001 || p.ContractSize != 0.001 || p.MarginMode != banexg.MarginCross || p.EntryPrice != 2457.12 || p.Leverage != 10 {
		t.Fatalf("position: %+v", p)
	}
	short := parsePosition(&FutPosition{CurrentQty: -3, MarginMode: "ISOLATED", RealLeverage: 5}, nil, lin)
	if short.Side != banexg.PosSideShort || math.Abs(short.Contracts-0.003) > 1e-12 || !short.Isolated || short.Leverage != 5 {
		t.Fatalf("short: %+v", short)
	}
	accs, _, _ := utils.DecodeList[SpotAccount](loadData(t, "spot_accounts"))
	bal := parseSpotBalances(exg, accs)
	if a := bal.Assets["USDT"]; a.Free != 26.66759503 || a.Total != 26.66759503 { // the main account is ignored
		t.Fatalf("balance: %+v", a)
	}
}

func TestFillParsing(t *testing.T) {
	exg, _ := stubServer(t, nil)
	lin, _ := exg.GetMarket("BTC/USDT:USDT")
	spot, _ := exg.GetMarket("BTC/USDT")
	fills, infos, err := utils.DecodeList[Fill](loadData(t, "fut_fills")[:0:0])
	_ = fills
	_ = infos
	_ = err
	var page struct {
		Items json.RawMessage `json:"items"`
	}
	_ = json.Unmarshal(loadData(t, "fut_fills"), &page)
	fills, infos, err = utils.DecodeList[Fill](page.Items)
	if err != nil {
		t.Fatal(err)
	}
	f := parseFill(fills[0], infos[0], lin)
	if f.Amount != 0.001 || f.Price != 86275.1 || f.Timestamp != 1740640088244 || f.Fee.Cost != 0.05176506 || f.Maker || f.Order != "284486580251463680" || f.ID != "1828954878212" || f.PosSide != banexg.PosSideBoth {
		t.Fatalf("fut fill: %+v", f)
	}
	_ = json.Unmarshal(loadData(t, "spot_fills"), &page)
	fills, infos, err = utils.DecodeList[Fill](page.Items)
	if err != nil {
		t.Fatal(err)
	}
	f = parseFill(fills[0], infos[0], spot)
	if f.Amount != 0.00001 || f.ID != "11029373945659392" || f.Timestamp != 1729577515473 || f.Symbol != "BTC/USDT" || f.PosSide != "" {
		t.Fatalf("spot fill: %+v", f)
	}
}

func TestCreateOrderRequests(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{
		"POST /api/v1/hf/orders": `{"code":"200000","data":{"orderId":"o1","clientOid":"c1"}}`,
		"POST /api/v1/orders":    `{"code":"200000","data":{"orderId":"o2","clientOid":"c2"}}`,
	})
	od, err := exg.CreateOrder("BTC/USDT", "limit", "buy", 0.123456789, 50000.123, map[string]interface{}{
		banexg.ParamClientOrderId: "my-id_1", banexg.ParamPostOnly: true, "remark": "r"})
	if err != nil || od.ID != "o1" || od.ClientOrderID != "my-id_1" || !od.PostOnly {
		t.Fatalf("spot create: %v %+v", err, od)
	}
	r := last(reqs)
	var body map[string]interface{}
	_ = json.Unmarshal([]byte(r.Body), &body)
	if r.Method != "POST" || r.Path != "/api/v1/hf/orders" || body["symbol"] != "BTC-USDT" || body["side"] != "buy" || body["type"] != "limit" ||
		body["size"] != "0.12345678" || body["price"] != "50000.1" || body["postOnly"] != true || body["clientOid"] != "my-id_1" || body["remark"] != "r" {
		t.Fatalf("spot body: %s", r.Body)
	}
	for _, h := range []string{"Kc-Api-Key", "Kc-Api-Sign", "Kc-Api-Timestamp", "Kc-Api-Passphrase", "Kc-Api-Key-Version"} {
		if r.Header.Get(h) == "" {
			t.Fatalf("missing header %s: %v", h, r.Header)
		}
	}
	if r.Header.Get("KC-API-KEY-VERSION") != "2" || r.Header.Get("KC-API-PASSPHRASE") != "5sWmbVCOKjHTC6QsbNtTLaVSV6j3Lytz0LaHyiow0EE=" {
		t.Fatalf("version/passphrase header: %v", r.Header)
	}
	wantSign, _ := signRequest("secret", r.Header.Get("KC-API-TIMESTAMP"), "POST", r.Path, r.Body)
	if r.Header.Get("KC-API-SIGN") != wantSign {
		t.Fatalf("sign mismatch")
	}
	// market buy sized by quote funds, no clientOid given -> generated
	od, err = exg.CreateOrder("BTC/USDT", "market", "buy", 0, 0, map[string]interface{}{banexg.ParamCost: 25.5})
	body = nil
	_ = json.Unmarshal([]byte(last(reqs).Body), &body)
	if err != nil || body["funds"] != "25.5" || body["size"] != nil || body["price"] != nil || len(body["clientOid"].(string)) != 32 || od.Status != banexg.OdStatusOpen {
		t.Fatalf("market funds: %v %v", err, body)
	}
	// futures: 0.0123 BTC at 0.001/lot = 12 lots, leverage and margin mode forwarded
	od, err = exg.CreateOrder("BTC/USDT:USDT", "limit", "sell", 0.0123, 47000.04, map[string]interface{}{
		"leverage": 5.0, banexg.ParamMarginMode: "cross", banexg.ParamReduceOnly: true, banexg.ParamTimeInForce: "IOC"})
	if err != nil || od.ID != "o2" || od.Amount != 0.012 || !od.ReduceOnly {
		t.Fatalf("fut create: %v %+v", err, od)
	}
	body = nil
	r = last(reqs)
	_ = json.Unmarshal([]byte(r.Body), &body)
	if r.Path != "/api/v1/orders" || body["symbol"] != "XBTUSDTM" || body["size"] != float64(12) || body["leverage"] != "5" || body["marginMode"] != "CROSS" ||
		body["reduceOnly"] != true || body["timeInForce"] != "IOC" || body["price"] != "47000" {
		t.Fatalf("fut body: %s", r.Body)
	}
	// trigger order: a sell stop loss fires when the price falls ("down"), a take profit when it rises
	for tp, want := range map[bool]string{false: "down", true: "up"} {
		key := banexg.ParamStopLossPrice
		if tp {
			key = banexg.ParamTakeProfitPrice
		}
		if _, err = exg.CreateOrder("BTC/USDT:USDT", "market", "sell", 0.002, 0, map[string]interface{}{key: 46000.0}); err != nil {
			t.Fatal(err)
		}
		body = nil
		_ = json.Unmarshal([]byte(last(reqs).Body), &body)
		if body["stop"] != want || body["stopPrice"] != "46000" || body["stopPriceType"] != "TP" || body["type"] != "market" || body["size"] != float64(2) {
			t.Fatalf("trigger %s: %s", want, last(reqs).Body)
		}
	}
	// rejected inputs
	if _, err = exg.CreateOrder("BTC/USDT:USDT", "limit", "buy", 0.0001, 47000, nil); err == nil || err.Code != errs.CodeParamInvalid && err.Code != errs.CodePrecisionViolation {
		t.Fatalf("below one lot should fail: %v", err)
	}
	if _, err = exg.CreateOrder("BTC/USDT", "limit", "buy", 1, 1, map[string]interface{}{banexg.ParamTriggerPrice: 1.0}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("spot trigger: %v", err)
	}
	if _, err = exg.CreateOrder("BTC/USDT:USDT", "limit", "buy", 1, 1, map[string]interface{}{banexg.ParamPositionSide: "long"}); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("hedge side: %v", err)
	}
	if _, err = exg.CreateOrder("BTC/USDT", "limit", "buy", 1, 1, map[string]interface{}{banexg.ParamClientOrderId: "bad id!"}); err == nil {
		t.Fatal("invalid clientOid accepted")
	}
	if _, err = exg.EditOrder("BTC/USDT:USDT", "1", "buy", 1, 1, nil); err == nil || err.Code != errs.CodeNotSupport {
		t.Fatalf("futures edit: %v", err)
	}
}

func TestOrderQueries(t *testing.T) {
	exg, reqs := stubServer(t, map[string]string{
		"GET /api/v1/hf/orders/o1":             `{"code":"200000","data":` + string(loadData(t, "spot_order")) + `}`,
		"DELETE /api/v1/hf/orders/o1":          `{"code":"200000","data":{"orderId":"o1"}}`,
		"DELETE /api/v1/orders/o2":             `{"code":"200000","data":{"cancelledOrderIds":["o2"]}}`,
		"GET /api/v1/orders/byClientOid":       `{"code":"200000","data":` + string(loadData(t, "fut_order")) + `}`,
		"GET /api/v1/hf/orders/active/symbols": `{"code":"200000","data":{"symbols":["BTC-USDT"]}}`,
		"GET /api/v1/hf/orders/active":         `{"code":"200000","data":[` + string(loadData(t, "spot_order")) + `]}`,
		"GET /api/v1/orders":                   `{"code":"200000","data":{"currentPage":1,"pageSize":500,"totalNum":1,"totalPage":1,"items":[` + string(loadData(t, "fut_order")) + `]}}`,
	})
	o, err := exg.FetchOrder("BTC/USDT", "o1", nil)
	if err != nil || o.Status != banexg.OdStatusFilled || last(reqs).Query != "symbol=BTC-USDT" {
		t.Fatalf("fetch spot: %v %+v %v", err, o, last(reqs))
	}
	o, err = exg.CancelOrder("o1", "BTC/USDT", nil)
	if err != nil || o.ID != "o1" || o.Status != banexg.OdStatusCanceling || last(reqs).Method != "DELETE" {
		t.Fatalf("cancel spot: %v %+v", err, o)
	}
	if _, err = exg.CancelOrder("o2", "BTC/USDT:USDT", nil); err != nil || last(reqs).Path != "/api/v1/orders/o2" || last(reqs).Query != "" {
		t.Fatalf("cancel fut: %v %+v", err, last(reqs))
	}
	o, err = exg.FetchOrder("BTC/USDT:USDT", "", map[string]interface{}{banexg.ParamClientOrderId: "cc"})
	if err != nil || o.Status != banexg.OdStatusOpen || !strings.Contains(last(reqs).Query, "clientOid=cc") {
		t.Fatalf("fetch fut by client id: %v %+v %v", err, o, last(reqs))
	}
	if _, err = exg.FetchOrder("BTC/USDT", "", nil); err == nil || err.Code != errs.CodeParamRequired {
		t.Fatalf("missing id: %v", err)
	}
	open, err := exg.FetchOpenOrders("", 0, 0, map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err != nil || len(open) != 1 || open[0].Symbol != "BTC/USDT" {
		t.Fatalf("open spot: %v %+v", err, open)
	}
	open, err = exg.FetchOpenOrders("BTC/USDT:USDT", 0, 0, nil)
	if err != nil || len(open) != 1 || !strings.Contains(last(reqs).Query, "status=active") || !strings.Contains(last(reqs).Query, "symbol=XBTUSDTM") {
		t.Fatalf("open fut: %v %+v %v", err, open, last(reqs))
	}
}

func TestErrorMapping(t *testing.T) {
	cases := map[string]int{
		"400003": errs.CodeAccKeyError, "400002": errs.CodeExpired, "400006": errs.CodeForbidden, "429000": errs.CodeRateLimit,
		"200004": errs.CodeInsufficientFunds, "900001": errs.CodeSymbolInvalid, "500000": errs.CodeServerError, "123456": errs.CodeExchangeError,
	}
	for code, want := range cases {
		if got := newKuCoinError(code, "x"); got.Code != want {
			t.Errorf("code %s: %d want %d", code, got.Code, want)
		}
	}
	if e := newKuCoinError("400100", "Balance insufficient!"); e.Code != errs.CodeInsufficientFunds {
		t.Errorf("400100 balance: %d", e.Code)
	}
	if e := newKuCoinError("300000", "The order does not exist"); e.Code != errs.CodeOrderNotFound {
		t.Errorf("keyword: %d", e.Code)
	}
	exg, _ := stubServer(t, map[string]string{"POST /api/v1/hf/orders": `{"code":"200004","msg":"Balance insufficient"}`})
	if _, err := exg.CreateOrder("BTC/USDT", "limit", "buy", 1, 1, nil); err == nil || err.Code != errs.CodeInsufficientFunds {
		t.Fatalf("http 200 error body: %v", err)
	}
	if _, err := New(map[string]interface{}{banexg.OptEnv: "test"}); err == nil || err.Code != errs.CodeSandboxNotSupport {
		t.Fatalf("test env must be rejected: %v", err)
	}
}

func TestLeverageBrackets(t *testing.T) {
	info := buildBrackets("BTC/USDT:USDT", []*RiskLevel{
		{Level: 2, MinRiskLimit: 100, MaxRiskLimit: 200, MaxLeverage: 50, MaintainMargin: 0.01},
		{Level: 1, MinRiskLimit: 0, MaxRiskLimit: 100, MaxLeverage: 100, MaintainMargin: 0.005},
	})
	if info.BracketAt(50).InitialLeverage != 100 || info.BracketAt(150).MaintMarginRatio != 0.01 || info.BracketAt(1e9).Bracket != 2 {
		t.Fatalf("tiers: %+v", info.Brackets)
	}
}

func TestWsOrderToMyTrade(t *testing.T) {
	exg, _ := stubServer(t, nil)
	lin, _ := exg.GetMarket("BTC/USDT:USDT")
	match := &wsOrder{Symbol: "XBTUSDTM", Side: "buy", OrderId: "o", Type: "match", Size: 10, FilledSize: 4, RemainSize: 6, MatchSize: 4, MatchPrice: 100, TradeId: "t1", Liquidity: "maker", Ts: 1.7e18, ClientOid: "c"}
	tr := wsOrderToMyTrade(match, nil, lin)
	if tr.ID != "t1" || tr.Amount != 0.004 || tr.Price != 100 || !tr.Maker || tr.State != banexg.OdStatusPartFilled || tr.Filled != 0.004 || tr.Timestamp != 1.7e12 || tr.ClientID != "c" || tr.PosSide != banexg.PosSideBoth {
		t.Fatalf("match: %+v", tr)
	}
	match.RemainSize = 0
	if tr = wsOrderToMyTrade(match, nil, lin); tr.State != banexg.OdStatusFilled {
		t.Fatalf("final fill state: %+v", tr)
	}
	cancel := &wsOrder{Symbol: "XBTUSDTM", Side: "buy", OrderId: "o", Type: "canceled", Size: 10, Price: 99}
	if tr = wsOrderToMyTrade(cancel, nil, lin); tr.State != banexg.OdStatusCanceled || tr.Amount != 0.01 || tr.ID != "o:canceled" {
		t.Fatalf("cancel: %+v", tr)
	}
	if wsOrderToMyTrade(&wsOrder{Type: "open"}, nil, lin) != nil || wsOrderToMyTrade(&wsOrder{Type: "update"}, nil, lin) != nil {
		t.Fatal("open/update pushes must not yield trades")
	}
}

func TestClientOrderID(t *testing.T) {
	var e KuCoin
	id := e.BuildClientOrderID("bot", 42, "", true)
	if len(id) != 22 || e.ParseClientOrderID("bot", id) != 42 || e.ParseClientOrderID("other", id) != 0 {
		t.Fatalf("client id %s", id)
	}
	if _, err := normClientId(id); err != nil {
		t.Fatal(err)
	}
}

func TestWsSubscribeRequest(t *testing.T) {
	r := wsRequest(wsKey(topicFutBook5, "XBTUSDTM"), "subscribe")
	if r["topic"] != "/contractMarket/level2Depth5:XBTUSDTM" || r["privateChannel"] != false || r["type"] != "subscribe" {
		t.Fatalf("public: %v", r)
	}
	r = wsRequest(wsKey(topicSpotOrders, ""), "subscribe")
	if r["topic"] != "/spotMarket/tradeOrdersV2" || r["privateChannel"] != true {
		t.Fatalf("private: %v", r)
	}
}

// With a contract default market type, an explicit market=spot must still select the spot ticker.
func TestFetchTickerKeepsExplicitMarket(t *testing.T) {
	raw, err := os.ReadFile("testdata/spot_tickers.json")
	if err != nil {
		t.Fatal(err)
	}
	exg, _ := stubServer(t, map[string]string{"GET /api/v1/market/allTickers": string(raw)})
	exg.MarketType = banexg.MarketLinear
	tk, err2 := exg.FetchTicker("BTC/USDT", map[string]interface{}{banexg.ParamMarket: banexg.MarketSpot})
	if err2 != nil || tk.Symbol != "BTC/USDT" {
		t.Fatalf("%v %+v", err2, tk)
	}
}

// inverse lots are worth 1 USD: Cost is the quote face value (lots x ContractSize), not price x lots
func TestInverseCostIsFaceValue(t *testing.T) {
	inv := &banexg.Market{Symbol: "BTC/USD:BTC", Inverse: true, Contract: true, ContractSize: 1}
	if mt := parseFill(&Fill{Price: 60000, Size: 25}, nil, inv); mt.Amount != 25 || mt.Cost != 25 {
		t.Fatalf("fill %+v", mt.Trade)
	}
	od := parseOrder(&Order{Symbol: "XBTUSDM", Size: 30, DealSize: 20, AvgDealPrice: 60000}, nil, inv)
	if od.Filled != 20 || od.Cost != 20 {
		t.Fatalf("order filled %v cost %v", od.Filled, od.Cost)
	}
	mt := wsOrderToMyTrade(&wsOrder{Type: "match", MatchSize: 5, MatchPrice: 60000, OrderId: "1"}, nil, inv)
	if mt.Amount != 5 || mt.Cost != 5 {
		t.Fatalf("ws match %+v", mt.Trade)
	}
}

// A futures ticker carries the venue's time of the quote (allTickers `ts`, nanoseconds), not the time of the read.
func TestFutureTickerKeepsTheVenueTime(t *testing.T) {
	exg, _ := stubServer(t, map[string]string{"GET /api/v1/allTickers": banexgtest.Fixture(t, "fut_tickers.json")})
	tk, err := exg.FetchTicker("BTC/USDT:USDT", nil)
	if err != nil || tk.TimeStamp != 1729163466659 {
		t.Fatalf("ticker time %+v %v", tk, err)
	}
}
