package banexg

import (
	"sync"
	"testing"
)

// A writer applies updates whose stamp equals the best bid (price == nonce == ts) while readers take snapshots: a
// consistent snapshot always shows levels and stamp of the same update. Run with -race.
func TestOrderBookApplySnapshotConsistent(t *testing.T) {
	book := NewOrderBook("X", 1, 1, [][2]float64{{102, 1}}, [][2]float64{{101, 1}}, 5, 5)
	const rounds = 3000
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := int64(2); i <= rounds; i++ {
			p := float64(100 + i)
			book.Apply([][2]float64{{p, 0}, {p + 1, 1}}, [][2]float64{{p - 1, 0}, {p, 1}}, i, i) // drops the previous best levels
		}
	}()
	for r := 0; r < 2; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				s := book.Snapshot(1)
				if len(s.Bids) != 1 || len(s.Asks) != 1 {
					t.Errorf("levels = %v %v", s.Bids, s.Asks)
					return
				}
				if s.Nonce != s.TimeStamp || float64(100+s.Nonce) != s.Bids[0][0] || s.Asks[0][0] != s.Bids[0][0]+1 {
					t.Errorf("inconsistent snapshot: ts=%d nonce=%d bid=%v ask=%v", s.TimeStamp, s.Nonce, s.Bids, s.Asks)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestOrderBookApplyKeepsStampWhenZero(t *testing.T) {
	book := NewOrderBook("X", 5, 7, nil, [][2]float64{{1, 1}}, 3, 3)
	book.Apply([][2]float64{{2, 1}}, [][2]float64{{1, 0}}, 0, 0)
	s := book.Snapshot(0)
	if s.TimeStamp != 5 || s.Nonce != 7 || len(s.Bids) != 0 || len(s.Asks) != 1 {
		t.Fatalf("snapshot = %+v", s)
	}
}
