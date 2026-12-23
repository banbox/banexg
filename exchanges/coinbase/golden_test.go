package coinbase

import (
	"bytes"
	"encoding/base64"
	"encoding/gob"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

var updateGolden = flag.Bool("golden", false, "rewrite testdata/golden.txt")

// TestGoldenRequests pins the signed wire request of every endpoint (method, url, headers, body bytes).
func TestGoldenRequests(t *testing.T) {
	exg, err := New(map[string]interface{}{banexg.OptTimeSync: false, banexg.OptApiKey: "key", banexg.OptApiSecret: "c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0c2U="})
	if err != nil {
		t.Fatal(err)
	}
	exg.WsDecoder = gob.NewDecoder(bytes.NewReader(nil)) // replay mode freezes the clock
	exg.WsReplayTo = 1700000000000
	defer func() { exg.WsDecoder = nil }()
	var out strings.Builder
	for _, method := range slices.Sorted(maps.Keys(exg.Apis)) {
		api := *exg.Apis[method]
		api.Url = exg.GetHost(api.Host) + "/" + api.Path
		params := map[string]interface{}{"symbol": "BTC USDT", "limit": 10, "price": 0.000012, "flag": true, banexg.ParamAccount: "default"}
		for _, part := range strings.Split(api.Path, "{")[1:] {
			key, _, _ := strings.Cut(part, "}")
			params[key] = "a b"
		}
		req := exg.Sign(&api, params)
		if req.Error != nil {
			t.Fatalf("%s: %v", method, req.Error)
		}
		var head []string
		for k, v := range req.Headers {
			head = append(head, k+"="+strings.Join(v, ","))
		}
		slices.Sort(head)
		body := req.Body
		if strings.HasPrefix(body, "{") { // the encoder does not keep key order
			var v interface{}
			if err := json.Unmarshal([]byte(body), &v); err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(v)
			body = string(data)
		}
		line := fmt.Sprintf("%s %s %s [%s] %s private=%v risky=%v", method, req.Method, req.Url, strings.Join(head, " "), body, req.Private, api.Risky)
		if token, ok := strings.CutPrefix(req.Headers.Get("Authorization"), "Bearer "); ok {
			parts := strings.Split(token, ".")
			head, _ := base64.RawURLEncoding.DecodeString(parts[0])
			claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
			text := jwtNonce.ReplaceAllString(string(head), "") + jwtTimes.ReplaceAllString(string(claims), `"$1":T`)
			line = strings.Replace(line, token, text, 1)
		}
		out.WriteString(line + "\n")
	}
	if *updateGolden {
		if err := os.WriteFile("testdata/golden.txt", []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err2 := os.ReadFile("testdata/golden.txt")
	if err2 != nil {
		t.Fatal(err2)
	}
	got, wants := strings.Split(out.String(), "\n"), strings.Split(string(want), "\n")
	for i := range max(len(got), len(wants)) {
		if i >= len(got) || i >= len(wants) || got[i] != wants[i] {
			t.Fatalf("wire changed at line %d:\n%s", i+1, out.String())
		}
	}
}

var jwtNonce = regexp.MustCompile(`"nonce":"[0-9a-f]+",`)
var jwtTimes = regexp.MustCompile(`"(exp|nbf)":[0-9]+`)
