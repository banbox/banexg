package coinbase

import (
	"bytes"
	"encoding/base64"
	"encoding/gob"
	"strings"
	"testing"

	"github.com/banbox/banexg"
)

// The JWT validity window follows the venue clock, not the local one; markets keep their raw row.
func TestVenueClockAndMarketInfo(t *testing.T) {
	exg, _, _ := stubServer(t, nil)
	if m := exg.MarketByID("BTC-USD", banexg.MarketSpot); m == nil || m.Info.Map()["product_id"] != "BTC-USD" {
		t.Fatalf("market info: %+v", m)
	}
	exg.WsDecoder, exg.WsReplayTo = gob.NewDecoder(bytes.NewReader(nil)), 1700000000000
	defer func() { exg.WsDecoder = nil }()
	api := *exg.Apis[MethodGetAccounts]
	api.Url = exg.GetHost(api.Host) + "/" + api.Path
	token := exg.Sign(&api, nil).Headers.Get("Authorization")
	claims, _ := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	if !strings.Contains(string(claims), `"nbf":1700000000`) {
		t.Fatalf("claims %s", claims)
	}
}
