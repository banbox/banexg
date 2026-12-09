package paradex

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/utils"
)

// Responses captured from the testnet (accounts are throwaway; the payloads hold no secrets).

func TestTestnetErrorBodies(t *testing.T) {
	var rows []struct {
		Status int
		Body   string
		Code   string
	}
	if err := json.Unmarshal([]byte(testdata(t, "errors_testnet.json")), &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		err := mapHTTPError(nil, r.Status, r.Body)
		if err == nil || err.CodeName() != r.Code {
			t.Errorf("%s: want %s got %v", r.Body, r.Code, err)
		}
	}
	// a non-json 5xx falls back to the root mapping
	if mapHTTPError(nil, 502, "<html>bad gateway</html>") != nil {
		t.Error("non json body must fall through")
	}
}

func TestTestnetJwtExpiry(t *testing.T) {
	claims := testdata(t, "jwt_claims_testnet.json")
	enc := base64.RawURLEncoding.EncodeToString
	jwt := enc([]byte(`{"alg":"ES256","typ":"JWT"}`)) + "." + enc([]byte(claims)) + ".c2ln"
	exp := jwtExpiry(jwt)
	if exp.Unix() != 1796723135 {
		t.Fatalf("exp %v", exp)
	}
	if got := exp.Unix() - 1796722835; got != int64(jwtTTL.Seconds()) {
		t.Fatalf("server token lifetime %ds differs from jwtTTL %v", got, jwtTTL)
	}
}

func TestTestnetOnboardingInfo(t *testing.T) {
	var ob Onboarding
	if err := utils.UnmarshalTo([]byte(testdata(t, "onboarding_testnet.json")), &ob); err != nil {
		t.Fatal(err)
	}
	a, err := parseFelt(ob.Address, "address")
	if err != nil || ob.Exists || a.Sign() <= 0 {
		t.Fatalf("%+v %v", ob, err)
	}
}

// the keys of the order, positions and fills channels are acknowledged with plain json-rpc results
func TestTestnetWsAcksIgnored(t *testing.T) {
	e, _ := New(nil)
	h := makeHandleWsMsg(e)
	for _, txt := range []string{
		`{"jsonrpc":"2.0","id":1,"result":{"node_id":"6a05f2153da25ae7"},"usIn":1796722768034617,"usDiff":13865,"usOut":1796722768048482}`,
		`{"jsonrpc":"2.0","id":2,"result":{"channel":"fills.ALL"},"usIn":1796722768048510,"usDiff":58,"usOut":1796722768048568}`,
	} {
		h(nil, &banexg.WsMsg{Text: txt})
	}
}
