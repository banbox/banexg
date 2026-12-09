package banexg

import "testing"

func newBenchBook() *OrderBook {
	asks := NewOdBookSide(false, 20, [][2]float64{{100, 1}, {101, 2}, {102, 3}, {103, 4}, {104, 5}})
	bids := NewOdBookSide(true, 20, [][2]float64{{99, 1}, {98, 2}, {97, 3}, {96, 4}, {95, 5}})
	return &OrderBook{Symbol: "BTC/USDT", Asks: asks, Bids: bids, Limit: 20}
}

// BenchmarkOdBookSideUpdate applies one three-level incremental update (change, insert, remove).
func BenchmarkOdBookSideUpdate(b *testing.B) {
	book := newBenchBook()
	up := [][2]float64{{100, 2}, {100.5, 1}, {104, 0}}
	down := [][2]float64{{100, 1}, {100.5, 0}, {104, 5}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			book.Asks.Update(up)
		} else {
			book.Asks.Update(down)
		}
	}
}

func BenchmarkOrderBookSetQuote(b *testing.B) {
	book := NewQuoteBook("EUR/USD", 1.1, 0, 1.2, 0, 1)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		book.SetQuote(1.1, 5, 1.2, 6, int64(i))
	}
}

func BenchmarkOrderBookLevelRead(b *testing.B) {
	book := newBenchBook()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		book.Asks.Level(0)
		book.AvgPrice(OdSideBuy, 3)
	}
}
