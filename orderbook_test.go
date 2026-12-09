package banexg

import (
	"fmt"
	"sync"
	"testing"
)

func TestSliceInsert(t *testing.T) {
	a := []int{1, 2, 3, 6, 8}
	index := 5
	val := 23
	a = append(a, 0)
	copy(a[index+1:], a[index:])
	a[index] = val
	fmt.Printf("%v", a)
}

func TestOdBookSide(t *testing.T) {
	bids := NewOdBookSide(true, 100, [][2]float64{
		{120, 10},
		{119, 15},
		{117, 20},
		{115, 40},
		{110, 80},
	})
	asks := NewOdBookSide(false, 100, [][2]float64{
		{122, 10},
		{123, 15},
		{125, 20},
		{127, 40},
		{130, 80},
	})
	bids.Set(119, 16)
	bids.Set(118, 17)
	asks.Set(127, 43)
	asks.Set(135, 100)
	asks.Set(121.8, 5)
	avgBidPrice, bidFilled, bidChg := bids.AvgPrice(43)
	volSum, fillRate := asks.SumVolTo(127)
	volSum2, fillRate2 := bids.SumVolTo(116)
	// AvgPrice returns (average price, filled rate, change rate of first & last); the old test took the filled
	// rate for the last price.
	if avgBidPrice != 118.83720930232558 || bidFilled != 1 || bidChg != 2.0/120 {
		t.Errorf("AvgPrice fail: %v %v %v", avgBidPrice, bidFilled, bidChg)
	}
	if volSum != 50 || fillRate != 1 || volSum2 != 63 || fillRate2 != 1 {
		t.Errorf("SumVolTo fail")
	}
}

func TestQuoteBookUnknownSize(t *testing.T) {
	b := NewQuoteBook("EUR/USD", 1.1, 0, 1.2, 0, 7)
	if p, n := b.Bids.Level(0); p != 1.1 || n != 0 {
		t.Fatalf("bid level %v %v", p, n)
	}
	if p, n := b.Asks.Level(0); p != 1.2 || n != 0 {
		t.Fatalf("ask level %v %v", p, n)
	}
	if avg, fill, chg := b.AvgPrice(OdSideBuy, 10); avg != 0 || fill != 0 || chg != 0 {
		t.Errorf("AvgPrice of unknown size: %v %v %v", avg, fill, chg)
	}
	if vol, rate := b.SumVolTo(OdSideSell, 1.3); vol != 0 || rate != 0 {
		t.Errorf("SumVolTo of unknown size: %v %v", vol, rate)
	}
	if vol, rate := b.SumVolTo(OdSideSell, 1.2); vol != 0 || rate != 1 {
		t.Errorf("SumVolTo to the best price: %v %v", vol, rate)
	}
	// known sizes behave as a real one level book; a missing side stays empty
	b.SetQuote(1.1, 5, 0, 0, 8)
	if avg, fill, _ := b.AvgPrice(OdSideBuy, 5); avg != 1.1 || fill != 1 {
		t.Errorf("AvgPrice of known size: %v %v", avg, fill)
	}
	if p, n := b.Asks.Level(0); p != 0 || n != 0 || b.Nonce != 8 || b.TimeStamp != 8 {
		t.Errorf("empty ask: %v %v %v", p, n, b.Nonce)
	}
	// unknown levels after known ones stop the accumulation
	asks := &OdBookSide{Price: []float64{10, 11, 12}, Size: []float64{2, 0, 5}}
	if vol, rate := asks.SumVolTo(13); vol != 2 || rate != 0 {
		t.Errorf("mixed SumVolTo: %v %v", vol, rate)
	}
	if avg, fill, _ := asks.AvgPrice(2); avg != 10 || fill != 1 {
		t.Errorf("mixed AvgPrice: %v %v", avg, fill)
	}
}

func TestExchangeQuoteBook(t *testing.T) {
	e := &Exchange{ExgInfo: &ExgInfo{}}
	e.OrderBooks = map[string]*OrderBook{}
	first := e.QuoteBook("A", 1, 0, 2, 0, 1)
	var allocs = testing.AllocsPerRun(100, func() { e.QuoteBook("A", 1.5, 0, 2.5, 0, 2) })
	if allocs != 0 {
		t.Errorf("QuoteBook allocates %v", allocs)
	}
	if e.QuoteBook("A", 3, 1, 4, 1, 3) != first || e.OrderBooks["A"] != first {
		t.Fatal("QuoteBook must keep one shared book per symbol")
	}
	if p, n := first.Asks.Level(0); p != 4 || n != 1 {
		t.Errorf("level %v %v", p, n)
	}
}

func TestQuoteBookRace(t *testing.T) {
	e := &Exchange{ExgInfo: &ExgInfo{}}
	e.OrderBooks = map[string]*OrderBook{}
	book := e.QuoteBook("A", 1, 0, 2, 0, 1)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			f := float64(i + 1)
			e.QuoteBook("A", f, f, f+1, f+1, int64(i))
			e.QuoteBook("A", 0, 0, f+1, 0, int64(i))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			book.Bids.Level(0)
			book.AvgPrice(OdSideBuy, 3)
			book.SumVolTo(OdSideSell, 50)
			book.Asks.Level(0)
		}
	}()
	wg.Wait()
}
