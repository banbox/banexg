package binance

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// The pushed book is shared with the ws goroutine: updates must write under the side locks (run with -race).
func TestWsBookUpdatesAreLocked(t *testing.T) {
	e := completeOrderExchange(t, func(http.ResponseWriter, *http.Request) {})
	const symbol = "BTC/USDT:USDT"
	e.MarketsById = banexg.MarketArrMap{"BTCUSDT": []*banexg.Market{e.Markets[symbol]}}
	book := &banexg.OrderBook{Symbol: symbol, Limit: 5,
		Asks: banexg.NewOdBookSide(false, 5, nil), Bids: banexg.NewOdBookSide(true, 5, nil)}
	e.OrderBooks[symbol] = book
	client := &banexg.WsClient{MarketType: banexg.MarketLinear, SubsKeyStamps: map[string]int64{}}
	stop := banexgtest.ReadBookConcurrently(book)
	for i := 1; i <= 500; i++ { // limited depth futures frames replace each side
		e.handleOrderBook(client, map[string]string{"s": "BTCUSDT", "u": fmt.Sprint(i), "E": fmt.Sprint(i),
			"a": fmt.Sprintf(`[["%d","1"],["%d","2"]]`, 100+i, 101+i), "b": fmt.Sprintf(`[["%d","1"]]`, 99-i%50)})
	}
	stop()
	if p, _ := book.Asks.Level(0); p != 600 {
		t.Fatalf("ask %v", p)
	}
}
