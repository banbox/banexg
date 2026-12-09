package banexg

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/banbox/banexg/errs"
)

// A trading request that may have reached the venue is never re-sent, whatever retry count the caller asks for.
func TestRiskyRequestNeverResent(t *testing.T) {
	for _, status := range []int{0, http.StatusRequestTimeout, http.StatusInternalServerError,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		transport := &retrySequenceTransport{status: status}
		if status == 0 {
			transport.fails = 5
		}
		host := "risky-no-resend"
		api := &Entry{RawHost: host, Url: "http://" + host + "/test", Method: http.MethodPost, Risky: true}
		exg := stubExchange(api, transport)
		res := exg.RequestApiRetry(context.Background(), "test", nil, 3)
		if res.Error == nil || res.Error.Code != errs.CodeExecutionUnknown {
			t.Fatalf("status %d: want execution unknown, got %v", status, res.Error)
		}
		if got := transport.calls.Load(); got != 1 {
			t.Fatalf("status %d: request sent %d times", status, got)
		}
	}
}

func stubExchange(api *Entry, transport http.RoundTripper) *Exchange {
	return &Exchange{
		ExgInfo:         &ExgInfo{ReqHeaders: map[string]string{}},
		Apis:            map[string]*Entry{"test": api},
		HttpClient:      &http.Client{Transport: transport},
		EnableRateLimit: BoolFalse,
		Sign: func(api *Entry, _ map[string]interface{}) *HttpReq {
			return &HttpReq{Url: api.Url, Method: api.Method, Headers: make(http.Header)}
		},
	}
}

func TestRetryNumDefaults(t *testing.T) {
	e := &Exchange{Retries: map[string]int{"Opted": 2}}
	if e.RetryNum("x", &Entry{Risky: true}) != 0 || e.RetryNum("x", &Entry{}) != 1 || e.RetryNum("Opted", &Entry{Risky: true}) != 2 {
		t.Fatal("wrong retry defaults")
	}
}

func TestUnknownEndpointReturnsError(t *testing.T) {
	exg := stubExchange(&Entry{}, nil)
	res := exg.RequestApiRetry(context.Background(), "nope", nil, 0)
	if res.Error == nil || res.Error.Code != errs.CodeNotSupport {
		t.Fatalf("got %v", res.Error)
	}
}

func TestSetCurrenciesDerivesQuotes(t *testing.T) {
	exg := &Exchange{ExgInfo: &ExgInfo{}}
	exg.setCurrencies(nil, MarketMap{"BTC/USDT": {Symbol: "BTC/USDT", Base: "BTC", Quote: "USDT", Precision: &Precision{}}})
	if exg.CurrenciesByCode["USDT"] == nil || exg.CurrenciesByCode["BTC"] == nil || exg.CurrenciesByCode[""] != nil {
		t.Fatalf("currencies: %v", exg.CurrenciesByCode)
	}
}

func TestWsChanRaces(t *testing.T) {
	exg := &Exchange{ExgInfo: &ExgInfo{}, WsHub: WsHub{WsOutChans: map[string]interface{}{}, WsChanRefs: map[string]map[string]struct{}{}}}
	var wg sync.WaitGroup
	chans := make([]chan int, 32)
	for i := range chans {
		wg.Add(1)
		go func() {
			defer wg.Done()
			chans[i] = GetWsOutChan(exg, "k", func(n int) chan int { return make(chan int, n) }, nil)
			exg.AddWsChanRefs("k", strings.Repeat("a", i+1))
		}()
	}
	wg.Wait()
	for _, c := range chans {
		if c != chans[0] {
			t.Fatal("callers got different channels")
		}
	}
	if n := exg.DelWsChanRefs("k", "a"); n != len(chans)-1 {
		t.Fatalf("refs left %d", n)
	}
}

func TestCalculateFeePartialSchedule(t *testing.T) {
	exg := &Exchange{ExgInfo: &ExgInfo{}}
	exg.SetFees(map[string]map[string]float64{"option": {"taker": 0.001}})
	if exg.Fees.Main != nil || exg.Fees.Option == nil {
		t.Fatalf("option override must stay an option fee: %+v", exg.Fees)
	}
	exg.setMarkets(MarketMap{"BTC/USDT": {ID: "BTCUSDT", Symbol: "BTC/USDT", Base: "BTC", Quote: "USDT", Spot: true, Type: MarketSpot, Taker: 0.001}})
	exg.MarketType = MarketSpot
	fee, err := exg.CalculateFee("BTC/USDT", OdTypeMarket, OdSideBuy, 1, 100, false, nil)
	if err != nil || fee.Currency != "USDT" || fee.Cost != 0.1 {
		t.Fatalf("fee %+v %v", fee, err)
	}
}

func TestArgsMarketTypeConsumesContract(t *testing.T) {
	exg := &Exchange{ExgInfo: &ExgInfo{MarketType: MarketLinear, ContractType: MarketSwap}}
	args := map[string]interface{}{ParamContract: MarketFuture}
	if _, ct := exg.GetArgsMarketType(args, ""); ct != MarketFuture || len(args) != 0 {
		t.Fatalf("contract %q args %v", ct, args)
	}
}

func TestRestPipeline(t *testing.T) {
	api := &Entry{Url: "http://x/a/{id}", Method: http.MethodPost, Auth: true, Risky: true}
	e := &Exchange{ExgInfo: &ExgInfo{}, Auth: func(r *Req) *errs.Error {
		r.Header.Set("Sig", r.Creds.ApiKey+" "+r.PathQuery()+" "+r.Body)
		return nil
	}}
	acc, _ := newAccount("a", map[string]interface{}{OptApiKey: "k"})
	e.Accounts = map[string]*Account{"a": acc}
	e.DefAccName = "a"
	args := map[string]interface{}{"id": 7, "qty": 1, ParamAccount: "a"}
	req := e.signRest(api, args)
	if req.Error != nil || req.Url != "http://x/a/7" || req.Headers.Get("Sig") != `k /a/7 {"qty":1}` || len(args) != 3 {
		t.Fatalf("%+v %v", req, args)
	}
	e.Accounts["a"].NoTrade = true
	if req = e.signRest(api, args); req.Error == nil || req.Error.Code != errs.CodeNoTrade {
		t.Fatalf("no trade: %v", req.Error)
	}
	m := ErrMap{Codes: map[string]int{"1": errs.CodeRateLimit},
		Words: []ErrWords{{Code: errs.CodeSymbolInvalid, Any: []string{"symbol"}, And: []string{"invalid"}}}}
	for want, got := range map[int]*errs.Error{errs.CodeRateLimit: m.New("1", "x"), errs.CodeSymbolInvalid: m.New("2", "Invalid Symbol"),
		errs.CodeExchangeError: m.New("2", "symbol")} {
		if got.Code != want {
			t.Fatalf("want %d got %v", want, got)
		}
	}
}
