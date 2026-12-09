package tiger

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg/utils"
)

func float64Num(v int64) utils.Num { return utils.Num(v) }

// The vector was generated once with openssl and a throw-away key:
//
//	openssl dgst -sha1 -sign test_key_pkcs8.pem sign_content.txt | base64
//
// (SHA1withRSA PKCS#1 v1.5 is deterministic; this is also what tigeropen sign_with_rsa, the Java SDK
// TigerSignature.rsaSign and the Go SDK signer.SignWithRSA compute). The content follows get_sign_content.
func TestSignVector(t *testing.T) {
	content := testdata(t, "sign_content.txt")
	params := map[string]string{
		"tiger_id": "20150001", "method": "quote_real_time", "charset": "UTF-8", "sign_type": "RSA", "version": "2.0",
		"timestamp": "2024-05-06 07:08:09", "biz_content": `{"account":"20190101","symbols":["AAPL","00700"]}`,
	}
	if got := signContent(params); got != content {
		t.Fatalf("sign content:\n%s\nwant\n%s", got, content)
	}
	want := strings.TrimSpace(testdata(t, "sign_expected.txt"))
	for _, name := range []string{"test_key_pkcs8.pem", "test_key_pkcs1.pem"} {
		key, err := parsePrivateKey(testdata(t, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := signRSA(key, content)
		if err != nil || got != want {
			t.Fatalf("%s: signature mismatch: %v\n%s\nwant\n%s", name, err, got, want)
		}
	}
}

func TestParsePrivateKey(t *testing.T) {
	pem8 := testdata(t, "test_key_pkcs8.pem")
	want, err := parsePrivateKey(pem8)
	if err != nil {
		t.Fatal(err)
	}
	var body []string
	for _, l := range strings.Split(strings.TrimSpace(pem8), "\n") {
		if !strings.HasPrefix(l, "-----") {
			body = append(body, l)
		}
	}
	bare := strings.Join(body, "")
	for name, text := range map[string]string{"bare base64": bare, "bare with newlines": strings.Join(body, "\n"), "file path": "testdata/test_key_pkcs1.pem"} {
		got, err := parsePrivateKey(text)
		if err != nil || !got.Equal(want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, bad := range []string{"", "not a key", "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"} {
		if _, err := parsePrivateKey(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestBuildBody(t *testing.T) {
	key, err := parsePrivateKey(testdata(t, "test_key_pkcs8.pem"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2024, 5, 6, 0, 30, 0, 0, time.UTC) // 08:30 in Beijing
	biz := map[string]interface{}{"symbols": []string{"AAPL"}, "account": "1", "note": "a<b&c"}
	body, err := buildBody(key, "20150001", "orders", "", biz, now)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]string
	if err = json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatal(err)
	}
	if fields["timestamp"] != "2024-05-06 08:30:00" || fields["version"] != "2.0" || fields["sign_type"] != "RSA" || fields["charset"] != "UTF-8" ||
		fields["method"] != "orders" || fields["tiger_id"] != "20150001" || fields["device_id"] != "" {
		t.Fatalf("fields: %v", fields)
	}
	// biz_content: keys sorted, compact, no HTML escaping (tigeropen: sort_keys=True, separators=(',', ':'))
	if fields["biz_content"] != `{"account":"1","note":"a<b&c","symbols":["AAPL"]}` {
		t.Fatalf("biz_content: %s", fields["biz_content"])
	}
	sig, _ := base64.StdEncoding.DecodeString(fields["sign"])
	delete(fields, "sign")
	sum := sha1.Sum([]byte(signContent(fields)))
	if err = rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA1, sum[:], sig); err != nil {
		t.Fatalf("signature does not verify: %v", err)
	}
	body, _ = buildBody(key, "20150001", "orders", "dev", biz, now)
	if !strings.Contains(body, `"device_id":"dev"`) {
		t.Fatalf("device id missing: %s", body)
	}
}

// mustKeyPEM returns the throw-away test key (live tests send it to the gateway with a tiger id that does not exist).
func mustKeyPEM(t *testing.T) []byte { return []byte(testdata(t, "test_key_pkcs8.pem")) }
