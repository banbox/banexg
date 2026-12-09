package banexg

import (
	"strconv"
	"sync"
	"testing"
)

// TestWsJobInfosConcurrent registers jobs from caller goroutines while the read side resolves them.
func TestWsJobInfosConcurrent(t *testing.T) {
	const n = 3000
	var done sync.WaitGroup
	c := &WsClient{Exg: &Exchange{WsDecode: DecodeWsMap}, JobInfos: map[string]*WsJobInfo{}}
	c.OnMessage = func(*WsClient, *WsMsg) {}
	conn := &AsyncConn{WsConn: newFakeConn(), send: make(chan *wsWrite, n)}
	hits := 0
	done.Add(2)
	go func() {
		defer done.Done()
		for i := 0; i < n; i++ {
			id := strconv.Itoa(i)
			info := &WsJobInfo{ID: id, Method: func(*WsClient, map[string]string, *WsJobInfo) { hits++ }}
			if err := c.Write(conn, map[string]string{"id": id}, info); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	go func() {
		defer done.Done()
		for i := 0; i < n; i++ {
			c.HandleRawMsg([]byte(`{"id":"` + strconv.Itoa(i) + `"}`))
		}
	}()
	done.Wait()
	if hits > n {
		t.Fatalf("hits %d", hits)
	}
}
