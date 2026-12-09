package edgex

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/banbox/banexg/onchain"
	"github.com/shopspring/decimal"
)

// The vectors in testdata/vectors.json were produced by the official edgex-golang-sdk (and cross-checked with
// edgex-python-sdk) fed with testdata/metadata.json and a throwaway signer key.

type vectors struct {
	SignerKey     string `json:"signerKey"`
	SignerAddress string `json:"signerAddress"`
	AccountID     string `json:"accountId"`
	Secret        string `json:"secret"`
	Orders        []struct {
		Contract      string `json:"contract"`
		Side          string `json:"side"`
		Price         string `json:"price"`
		Size          string `json:"size"`
		L2Price       string `json:"l2Price"`
		ClientOrderID string `json:"clientOrderId"`
		ExpireTime    int64  `json:"expireTime,string"`
		Expect        struct {
			Nonce     string `json:"l2Nonce"`
			Value     string `json:"l2Value"`
			LimitFee  string `json:"l2LimitFee"`
			ExpireMs  string `json:"l2ExpireTime"`
			Signature string `json:"l2Signature"`
		} `json:"expect"`
	} `json:"orders"`
	Requests []struct {
		Method    string `json:"method"`
		Path      string `json:"path"`
		Query     string `json:"query"`
		Body      string `json:"body"`
		Timestamp string `json:"timestamp"`
		Signature string `json:"signature"`
	} `json:"requests"`
}

func loadJSON(t *testing.T, path string, out interface{}) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, out); err != nil {
		t.Fatal(err)
	}
}

func loadMetaFixture(t *testing.T) *Meta {
	t.Helper()
	var env struct {
		Data Meta `json:"data"`
	}
	loadJSON(t, "testdata/metadata.json", &env)
	return &env.Data
}

func TestOrderSignatureMatchesSDK(t *testing.T) {
	var v vectors
	loadJSON(t, "testdata/vectors.json", &v)
	meta := loadMetaFixture(t)
	w, err := onchain.NewWallet(v.SignerKey)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(w.Address(), v.SignerAddress) {
		t.Fatalf("address %s != %s", w.Address(), v.SignerAddress)
	}
	if len(v.Orders) == 0 {
		t.Fatal("no order vectors")
	}
	for _, o := range v.Orders {
		c := meta.contract(o.Contract)
		quote := meta.coin(c.QuoteCoinID)
		l2, err := calcL2Order(c, quote, decimal.RequireFromString(o.Size), decimal.RequireFromString(o.L2Price), o.ClientOrderID, o.ExpireTime)
		if err != nil {
			t.Fatal(err)
		}
		td, err := orderTypedData(&meta.Global, w.Address(), v.AccountID, c, quote, o.Side == "BUY", l2)
		if err != nil {
			t.Fatal(err)
		}
		sig, err := signOrder(w, td)
		if err != nil {
			t.Fatal(err)
		}
		if got := itoa(l2.Nonce); got != o.Expect.Nonce {
			t.Errorf("%s nonce %s != %s", o.ClientOrderID, got, o.Expect.Nonce)
		}
		if l2.L2Value.String() != o.Expect.Value || l2.L2LimitFee.String() != o.Expect.LimitFee || itoa(l2.L2ExpireMs) != o.Expect.ExpireMs {
			t.Errorf("%s value/fee/expire %s/%s/%d != %s/%s/%s", o.ClientOrderID, l2.L2Value, l2.L2LimitFee, l2.L2ExpireMs,
				o.Expect.Value, o.Expect.LimitFee, o.Expect.ExpireMs)
		}
		if sig != o.Expect.Signature {
			t.Errorf("%s signature\n got %s\nwant %s", o.ClientOrderID, sig, o.Expect.Signature)
		}
	}
}

func itoa(n int64) string { return decimal.NewFromInt(n).String() }

func TestHmacMatchesSDK(t *testing.T) {
	var v vectors
	loadJSON(t, "testdata/vectors.json", &v)
	if len(v.Requests) == 0 {
		t.Fatal("no request vectors")
	}
	for i, r := range v.Requests {
		var signBody string
		if r.Method == "GET" {
			q, err := url.ParseQuery(r.Query)
			if err != nil {
				t.Fatal(err)
			}
			params := map[string]interface{}{}
			for k := range q {
				params[k] = q.Get(k)
			}
			signBody, _ = signedQuery(params)
		} else {
			var params map[string]interface{}
			if err := json.Unmarshal([]byte(r.Body), &params); err != nil {
				t.Fatal(err)
			}
			signBody = flatValue(params)
		}
		if got := hmacSig(v.Secret, r.Timestamp, r.Method, r.Path, signBody); got != r.Signature {
			t.Errorf("request %d %s %s: got %s want %s", i, r.Method, r.Path, got, r.Signature)
		}
	}
}
