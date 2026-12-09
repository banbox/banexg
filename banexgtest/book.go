// Package banexgtest holds helpers for adapter tests.
package banexgtest

import (
	"sync"

	"github.com/banbox/banexg"
)

// ReadBookConcurrently reads the pushed book through the locked accessors from another goroutine until the returned
// stop is called. Run an adapter's offline ws fixture meanwhile under -race: any update that writes Price/Size
// outside the side lock is reported (see the order book convention in docs/exg_workflow.md).
func ReadBookConcurrently(book *banexg.OrderBook) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			book.Asks.Level(0)
			book.Bids.Level(0)
			book.AvgPrice(banexg.OdSideBuy, 3)
			book.SumVolTo(banexg.OdSideSell, 1e12)
		}
	}()
	return func() {
		close(done)
		wg.Wait()
	}
}
