package utils

import (
	"sync"
	"testing"
)

func TestParseTimeFrameConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, tf := range []string{"1m", "5m", "1h", "4h", "1d", "1w"} {
				if _, err := ParseTimeFrame(tf); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
}
