package webull

import "testing"

// TestSignatureOfficialVector is the worked example of https://developer.webull.com/apis/docs/authentication/signature
// (identical to the vector in the official Go SDK test).
func TestSignatureOfficialVector(t *testing.T) {
	body := []byte(`{"k1":123,"k2":"this is the api request body","k3":true,"k4":{"foo":[1,2]}}`)
	query := map[string]string{"a1": "webull", "a2": "123", "a3": "xxx", "q1": "yyy"}
	got := signature("0f50a2e853334a9aae1a783bee120c1f", "/trade/place_order", "api.webull.com",
		"776da210ab4a452795d74e726ebd74b6", "2022-01-04T03:55:31Z", "48ef5afed43d4d91ae514aaeafbc29ba", query, body)
	if want := "WmKFpDtQMSUhCYjmgA66EX5dQo+pS4qOwu3Kl0tb6KU="; got != want {
		t.Fatalf("signature = %s, want %s", got, want)
	}
}

// Without a body the body digest is omitted; the signature must differ from the one with a body.
func TestSignatureNoBody(t *testing.T) {
	a := signature("s", "/p", "h", "k", "2022-01-04T03:55:31Z", "n", map[string]string{"x": "1"}, nil)
	b := signature("s", "/p", "h", "k", "2022-01-04T03:55:31Z", "n", map[string]string{"x": "1"}, []byte("{}"))
	if a == "" || a == b {
		t.Fatalf("a=%s b=%s", a, b)
	}
}
