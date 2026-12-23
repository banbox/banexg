package binance

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// Public eapi answers captured on 2026-12-23: DOGE options trade in contracts of 1000 DOGE quoted per contract
// (the 0.038 call printed 10.67 with the index at 0.0493, i.e. 1000 DOGE).
const (
	dogeOptionSymbol = `{"expiryDate":1798185600000,"filters":[{"filterType":"PRICE_FILTER","minPrice":"2.2600","maxPrice":"20.3000","tickSize":"0.0100"},{"filterType":"LOT_SIZE","minQty":"0.01","maxQty":"40000","stepSize":"0.01"}],"symbol":"DOGE-261225-0.038-C","side":"CALL","strikePrice":"0.0380","underlying":"DOGEUSDT","unit":1000,"minQty":"0.01","maxQty":"40000","priceScale":4,"quantityScale":2,"quoteAsset":"USDT","status":"TRADING","contractType":"CRYPTO_OPTIONS","underlyingType":"CRYPTO"}`
	dogeOptionTicker = `{"symbol":"DOGE-261225-0.038-C","priceChange":"-2.72","priceChangePercent":"-0.203","lastPrice":"10.67","lastQty":"0.07","open":"13.39","high":"13.39","low":"10.67","volume":"1.63","amount":"21.6353","bidPrice":"0.01","askPrice":"0","openTime":1797692160000,"closeTime":1797771235521,"firstTradeId":1,"tradeCount":3,"strikePrice":"0.038","exercisePrice":"0.04927805"}`
)

const dogeSymbol = "DOGE/USDT:USDT-261225-0.038-C"

func dogeOptionExchange(t *testing.T, handler http.HandlerFunc) (*Binance, *banexg.Market) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	e, err := New(map[string]interface{}{banexg.OptApiKey: "unit-key", banexg.OptApiSecret: "unit-secret", banexg.OptMarketType: banexg.MarketOption})
	if err != nil {
		t.Fatal(err)
	}
	e.HttpClient = server.Client()
	e.EnableRateLimit = banexg.BoolFalse
	e.Hosts.Prod[HostEApiPublic], e.Hosts.Prod[HostEApiPrivate] = server.URL, server.URL
	var row BnbMarket
	info, err2 := utils.UnmarshalStringMap(dogeOptionSymbol, &row)
	if err2 != nil {
		t.Fatal(err2)
	}
	market := e.mapMarket(&row, info)
	e.Markets = banexg.MarketMap{market.Symbol: market}
	e.MarketsById = banexg.MarketArrMap{market.ID: {market}}
	return e, market
}

func TestOptionMarketInBaseUnits(t *testing.T) {
	_, m := dogeOptionExchange(t, nil)
	if m.Symbol != dogeSymbol || m.ContractSize != 1000 || banexg.SizeMul(m) != 1000 {
		t.Fatalf("market: %s size %v", m.Symbol, m.ContractSize)
	}
	// 0.01 contracts = 10 DOGE, 0.01 per contract = 0.00001 per DOGE
	if m.Precision.Amount != 10 || m.Precision.Price != 0.00001 || m.Precision.ModeAmount != banexg.PrecModeTickSize {
		t.Fatalf("precision: %+v", m.Precision)
	}
	if m.Limits.Amount != (banexg.LimitRange{Min: 10, Max: 40000000}) || m.Limits.Price != (banexg.LimitRange{Min: 0.00226, Max: 0.0203}) {
		t.Fatalf("limits: %+v", m.Limits)
	}
}

func TestOptionOrderInBaseUnits(t *testing.T) {
	var sent url.Values
	var path string
	// the answer follows the "New Order" example of the options API; not verified against a real account
	const order = `{"orderId":4611875134427365377,"symbol":"DOGE-261225-0.038-C","price":"10.67","quantity":"0.07","executedQty":"0.03","fee":"0.01","side":"BUY","type":"LIMIT","timeInForce":"GTC","createTime":1797771235521,"updateTime":1797771235521,"status":"PARTIALLY_FILLED","avgPrice":"10.5","quoteAsset":"USDT","clientOrderId":"c1"}`
	e, m := dogeOptionExchange(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		query, _ := url.ParseQuery(string(body) + "&" + r.URL.RawQuery)
		if r.Method == http.MethodPost {
			sent, path = query, r.URL.Path
		}
		io.WriteString(w, order)
	})
	od, err := e.CreateOrder(m.Symbol, banexg.OdTypeLimit, banexg.OdSideBuy, 75, 0.010669, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 75 DOGE rounds down to 70 (step 10) = 0.07 contracts; price tick 0.00001 per DOGE = 10.67 per contract
	if path != "/order" || sent.Get("clientOrderId") == "" || sent.Get("newClientOrderId") != "" {
		t.Fatalf("option orders go to the options API with its client id: %s %v", path, sent)
	}
	if sent.Get("quantity") != "0.07" || sent.Get("price") != "10.67" {
		t.Fatalf("request: quantity=%s price=%s", sent.Get("quantity"), sent.Get("price"))
	}
	check := func(od *banexg.Order) {
		t.Helper()
		if od.Amount != 70 || od.Filled != 30 || od.Remaining != 40 || od.Price != 0.01067 || od.Average != 0.0105 || od.Cost != 0.315 {
			t.Fatalf("order: amount=%v filled=%v remaining=%v price=%v average=%v cost=%v", od.Amount, od.Filled, od.Remaining, od.Price, od.Average, od.Cost)
		}
		if od.Fee == nil || od.Fee.Cost != 0.01 || od.Fee.Currency != "USDT" {
			t.Fatalf("fee: %+v", od.Fee)
		}
	}
	check(od)
	if od, err = e.FetchOrder(m.Symbol, "4611875134427365377", nil); err != nil {
		t.Fatal(err)
	}
	check(od)
}

func TestOptionMarketDataInBaseUnits(t *testing.T) {
	e, m := dogeOptionExchange(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ticker":
			io.WriteString(w, "["+dogeOptionTicker+"]")
		case "/depth":
			io.WriteString(w, `{"bids":[["2.5000","2.00"]],"asks":[["2.7000","250.00"]],"T":1798003703212,"lastUpdateId":57848807952}`)
		case "/klines":
			io.WriteString(w, `[[1797998400000,"10.5","13.39","10.5","10.67","1.63",1798001999999,"21.6353",3,"0.50","5.335","0"]]`)
		}
	})
	tk, err := e.FetchTicker(m.Symbol, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.Last != 0.01067 || tk.Open != 0.01339 || tk.Change != -0.00272 || tk.Bid != 0.00001 || tk.BaseVolume != 1630 || tk.QuoteVolume != 21.6353 {
		t.Fatalf("ticker: %+v", tk)
	}
	book, err := e.FetchOrderBook(m.Symbol, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p, s := book.Bids.Price[0], book.Bids.Size[0]; p != 0.0025 || s != 2000 {
		t.Fatalf("bid: %v x %v", p, s)
	}
	if p, s := book.Asks.Price[0], book.Asks.Size[0]; p != 0.0027 || s != 250000 {
		t.Fatalf("ask: %v x %v", p, s)
	}
	klines, err := e.FetchOHLCV(m.Symbol, "1h", 0, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := banexg.Kline{Time: 1797998400000, Open: 0.0105, High: 0.01339, Low: 0.0105, Close: 0.01067, Volume: 1630, Quote: 21.6353, BuyVolume: 500, TradeNum: 3}
	if len(klines) != 1 || *klines[0] != want {
		t.Fatalf("kline: %+v", klines[0])
	}
}

// The push formats were captured from the public option streams.
func TestOptionStreamsInBaseUnits(t *testing.T) {
	e, m := dogeOptionExchange(t, nil)
	client := &banexg.WsClient{MarketType: banexg.MarketOption}
	klines := make(chan *banexg.PairTFKline, 1)
	trades := make(chan *banexg.Trade, 1)
	marks := make(chan map[string]float64, 1)
	e.WsOutChans[client.Prefix("option@kline")] = klines
	e.WsOutChans[client.Prefix("option@optionTrade")] = trades // the stream WatchTrades returns
	e.WsOutChans[client.Prefix("option@markPrice")] = marks

	e.handleOHLCV(client, map[string]string{"e": "kline", "s": m.ID,
		"k": `{"t":1798004220000,"T":1798004279999,"s":"DOGE-261225-0.038-C","i":"1m","f":1,"L":1,"o":"10.5","c":"10.67","h":"10.67","l":"10.5","v":"0.20","n":1,"x":true,"q":"2.134","V":"0.20","Q":"2.134"}`})
	if k := <-klines; k.Close != 0.01067 || k.Volume != 200 || k.BuyVolume != 200 || k.Quote != 2.134 {
		t.Fatalf("kline: %+v", k.Kline)
	}
	e.handleTrade(client, map[string]string{"e": "trade", "s": m.ID, "t": "368", "p": "10.670", "q": "0.06", "S": "SELL", "m": "true", "T": "1798004268136"})
	if tr := <-trades; tr.Symbol != m.Symbol || tr.Price != 0.01067 || tr.Amount != 60 || tr.Cost != 0.6402 {
		t.Fatalf("trade: %+v", tr)
	}
	e.handleMarkPrices(client, []map[string]string{{"e": "markPrice", "s": m.ID, "mp": "2.2889"}}, true)
	if got := <-marks; got[m.Symbol] != 0.0022889 {
		t.Fatalf("mark: %v", got)
	}

	// incremental depth buffered until the snapshot arrives is already in base units
	msg := map[string]string{"e": "depthUpdate", "s": m.ID, "b": `[["2.500","3.97"]]`, "a": `[["2.700","0.13"]]`, "u": "2", "U": "1", "pu": "1"}
	e.OrderBooks[m.Symbol] = &banexg.OrderBook{Symbol: m.Symbol, Limit: 100, Nonce: 1, Asks: banexg.NewOdBookSide(false, 100, nil), Bids: banexg.NewOdBookSide(true, 100, nil)}
	e.handleOrderBook(client, msg)
	book := e.OrderBooks[m.Symbol]
	if book.Bids.Price[0] != 0.0025 || book.Bids.Size[0] != 3970 || book.Asks.Size[0] != 130 {
		t.Fatalf("ws book: %v/%v asks %v", book.Bids.Price, book.Bids.Size, book.Asks.Size)
	}
}

func TestOptionStreamRoute(t *testing.T) {
	if route := linearWsRoute("option@optionTrade"); route != linearWsRoutePublic {
		t.Fatalf("option trades are served on the public route, got %s", route)
	}
}
