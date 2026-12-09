package mexc

import (
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestLive_RecordFrames saves real public frames to testdata (BANEXG_LIVE=1 BANEXG_RECORD=1): spot protobuf frames
// as base64 lines plus a REST depth snapshot taken during the recording, and contract JSON frames.
func TestLive_RecordFrames(t *testing.T) {
	if os.Getenv("BANEXG_LIVE") != "1" || os.Getenv("BANEXG_RECORD") != "1" {
		t.Skip("set BANEXG_LIVE=1 BANEXG_RECORD=1 to record frames")
	}
	recordSpot(t)
	recordFut(t)
}

func dialRecord(t *testing.T, url string, subs ...string) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range subs {
		if err = c.WriteMessage(websocket.TextMessage, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func recordSpot(t *testing.T) {
	c := dialRecord(t, "wss://wbs-api.mexc.com/ws", `{"method":"SUBSCRIPTION","params":["spot@public.aggre.deals.v3.api.pb@100ms@BTCUSDT",`+
		`"spot@public.kline.v3.api.pb@BTCUSDT@Min1","spot@public.aggre.depth.v3.api.pb@100ms@BTCUSDT","spot@public.limit.depth.v3.api.pb@BTCUSDT@5"]}`)
	defer c.Close()
	go func() {
		time.Sleep(1500 * time.Millisecond)
		rsp, err := http.Get("https://api.mexc.com/api/v3/depth?symbol=BTCUSDT&limit=100")
		if err != nil {
			return
		}
		defer rsp.Body.Close()
		body, _ := io.ReadAll(rsp.Body)
		_ = os.WriteFile("testdata/spot_depth_snapshot.json", body, 0o644)
	}()
	var lines []string
	end := time.Now().Add(6 * time.Second)
	for time.Now().Before(end) {
		_ = c.SetReadDeadline(end.Add(2 * time.Second))
		typ, msg, err := c.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if typ == websocket.BinaryMessage {
			lines = append(lines, base64.StdEncoding.EncodeToString(msg))
		}
	}
	if err := os.WriteFile("testdata/spot_frames.txt", []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("recorded %d spot frames", len(lines))
}

func recordFut(t *testing.T) {
	c := dialRecord(t, "wss://contract.mexc.com/edge",
		`{"method":"sub.depth","param":{"symbol":"BTC_USDT"}}`, `{"method":"sub.depth.full","param":{"symbol":"ETH_USDT","limit":5}}`,
		`{"method":"sub.deal","param":{"symbol":"BTC_USDT"}}`, `{"method":"sub.kline","param":{"symbol":"BTC_USDT","interval":"Min1"}}`,
		`{"method":"sub.fair.price","param":{"symbol":"BTC_USDT"}}`)
	defer c.Close()
	var lines []string
	end := time.Now().Add(6 * time.Second)
	for time.Now().Before(end) {
		_ = c.SetReadDeadline(end.Add(2 * time.Second))
		_, msg, err := c.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(msg))
	}
	if err := os.WriteFile("testdata/fut_frames.jsonl", []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("recorded %d contract frames", len(lines))
}
