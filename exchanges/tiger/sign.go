package tiger

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
	"github.com/banbox/banexg/utils"
)

// Tiger stamps requests in Beijing time without a zone (Java SDK: ZoneId Shanghai; the Python SDK uses the local
// clock, the Go SDK UTC; the gateway does not check the value, it only echoes it into the response signature).
var timestampZone = time.FixedZone("CST", 8*3600)

// signContent joins all request fields except sign as "k=v" in key order with "&" (tigeropen get_sign_content,
// Java TigerSignature.getSignContent; the Java one skips empty values, none of ours is empty).
func signContent(params map[string]string) string {
	keys := slices.Sorted(maps.Keys(params))
	var sb strings.Builder
	for i, k := range keys {
		if i > 0 {
			sb.WriteByte('&')
		}
		sb.WriteString(k + "=" + params[k])
	}
	return sb.String()
}

// parsePrivateKey accepts what the SDKs accept: PEM (PKCS#1 "RSA PRIVATE KEY" or PKCS#8 "PRIVATE KEY"), the bare
// base64 DER body, or the path of a file with one of those.
func parsePrivateKey(text string) (*rsa.PrivateKey, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, fmt.Errorf("private key is empty")
	}
	if !strings.Contains(text, "\n") && !strings.HasPrefix(text, "-----") {
		if b, err := os.ReadFile(text); err == nil {
			text = strings.TrimSpace(string(b))
		}
	}
	var der []byte
	if block, _ := pem.Decode([]byte(text)); block != nil {
		der = block.Bytes
	} else {
		var err error
		if der, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(text), "")); err != nil {
			return nil, fmt.Errorf("private key is neither PEM nor base64 DER")
		}
	}
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return key, nil
	}
	k8, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("private key is neither PKCS#1 nor PKCS#8")
	}
	key, ok := k8.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key is not RSA")
	}
	return key, nil
}

// signRSA is SHA1withRSA (PKCS#1 v1.5), base64 encoded: sign_type "RSA" of every official SDK.
func signRSA(key *rsa.PrivateKey, content string) (string, error) {
	sum := sha1.Sum([]byte(content))
	sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA1, sum[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// buildBody builds the signed JSON request body. biz is the business content (sorted by key like tigeropen).
func buildBody(key *rsa.PrivateKey, tigerID, method, deviceID string, biz map[string]interface{}, now time.Time) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(biz); err != nil {
		return "", err
	}
	params := map[string]string{
		"tiger_id": tigerID, "method": method, "charset": charset, "sign_type": signType, "version": apiVersion,
		"timestamp":   now.In(timestampZone).Format("2006-01-02 15:04:05"),
		"biz_content": strings.TrimSuffix(buf.String(), "\n"),
	}
	if deviceID != "" {
		params["device_id"] = deviceID
	}
	sign, err := signRSA(key, signContent(params))
	if err != nil {
		return "", err
	}
	params["sign"] = sign
	out, err := json.Marshal(params)
	return string(out), err
}

var keyCache sync.Map // private key text -> *rsa.PrivateKey

func loadKey(text string) (*rsa.PrivateKey, error) {
	if k, ok := keyCache.Load(text); ok {
		return k.(*rsa.PrivateKey), nil
	}
	k, err := parsePrivateKey(text)
	if err == nil {
		keyCache.Store(text, k)
	}
	return k, err
}

// makeSign signs a request. args are the business fields; the account number travels as ParamAccountID (the
// banexg account selector already uses the name "account").
func makeSign(e *Tiger) banexg.FuncSign {
	return func(api *banexg.Entry, args map[string]interface{}) *banexg.HttpReq {
		fail := func(err *errs.Error) *banexg.HttpReq { return &banexg.HttpReq{Error: err, Private: true} }
		params := utils.SafeParams(args)
		accName := e.PopAccName(params)
		if err := e.CheckRiskyAllowed(api, accName); err != nil {
			return fail(err)
		}
		accName, creds, err := e.GetAccountCreds(accName)
		if err != nil {
			return fail(err)
		}
		key, err_ := loadKey(creds.Secret)
		if err_ != nil {
			return fail(errs.New(errs.CodeSignFail, err_))
		}
		if acc, ok := params[ParamAccountID]; ok {
			delete(params, ParamAccountID)
			params["account"] = acc
		}
		if _, ok := params["lang"]; !ok {
			params["lang"] = utils.GetMapVal(e.Options, OptLang, defLang)
		}
		method, _ := api.More["method"].(string)
		body, err_ := buildBody(key, creds.ApiKey, method, utils.GetMapVal(e.Options, OptDeviceId, ""), params, time.UnixMilli(e.MilliSeconds()))
		if err_ != nil {
			return fail(errs.New(errs.CodeSignFail, err_))
		}
		headers := http.Header{}
		headers.Set("Content-Type", "application/json;charset=UTF-8")
		headers.Set("Cache-Control", "no-cache")
		if creds.Token != "" { // HK licence market data token
			headers.Set("Authorization", creds.Token)
		}
		return &banexg.HttpReq{AccName: accName, Url: api.Url, Method: "POST", Headers: headers, Body: body, Private: true}
	}
}
