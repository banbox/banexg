package lighter

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
)

// A small limit must not crawl through history without candles one window at a time.
func TestOHLCVSmallLimitSkipsEmptyHistory(t *testing.T) {
	const day = 24 * 3600 * 1000
	listed := (time.Now().UnixMilli()/day - 100) * day
	calls := 0
	table := banexgtest.Table("/api/v1", banexgtest.Reply{404, `{}`},
		banexgtest.Routes{"GET /orderBookDetails": banexgtest.OK(readTD(t, "order_book_details.json"))})
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		if !strings.HasSuffix(r.Path, "/candles") {
			return table(r)
		}
		calls++
		q, _ := url.ParseQuery(r.Query)
		end, _ := strconv.ParseInt(q.Get("end_timestamp"), 10, 64)
		if end <= listed {
			return banexgtest.OK(`{"code":200,"c":[]}`)
		}
		start, _ := strconv.ParseInt(q.Get("start_timestamp"), 10, 64)
		return banexgtest.OK(fmt.Sprintf(`{"code":200,"c":[{"t":%d,"o":1,"h":1,"l":1,"c":1,"v":1}]}`, max(start, listed)))
	})
	exg, err := New(map[string]interface{}{banexg.OptUID: "1", banexg.OptApiSecret: vecKey, OptApiKeyIndex: 4})
	if err != nil {
		t.Fatal(err)
	}
	exg.Hosts.Prod[HostRest] = srv.URL + "/api/v1"
	kl, err := exg.FetchOHLCV("ETH/USDC", "1d", listed-3000*day, 1, nil)
	if err != nil || len(kl) != 1 || kl[0].Time != listed || calls > 8 {
		t.Fatalf("klines %d calls %d %v", len(kl), calls, err)
	}
}
