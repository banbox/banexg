package extended

import (
	"encoding/json"
	"math/big"
	"os"
	"reflect"
	"strconv"
	"testing"

	"github.com/shopspring/decimal"
)

type orderVec struct {
	PositionID  int64    `json:"position_id"`
	BaseAsset   *big.Int `json:"base_asset_id"`
	BaseAmount  *big.Int `json:"base_amount"`
	QuoteAsset  *big.Int `json:"quote_asset_id"`
	QuoteAmount *big.Int `json:"quote_amount"`
	FeeAsset    *big.Int `json:"fee_asset_id"`
	FeeAmount   *big.Int `json:"fee_amount"`
	Expiration  int64    `json:"expiration"`
	Salt        int64    `json:"salt"`
	Name        string   `json:"domain_name"`
	Version     string   `json:"domain_version"`
	ChainID     string   `json:"domain_chain_id"`
	Revision    string   `json:"domain_revision"`
	Hash        string   `json:"hash"`
	R           string   `json:"r"`
	S           string   `json:"s"`
}

func hexInt(t *testing.T, s string) *big.Int {
	t.Helper()
	v, ok := new(big.Int).SetString(s[2:], 16)
	if !ok {
		t.Fatalf("bad hex %q", s)
	}
	return v
}

func TestOrderSignatureVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/order_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Priv   string     `json:"priv"`
		Pub    string     `json:"pub"`
		Orders []orderVec `json:"orders"`
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	priv, pub := hexInt(t, f.Priv), hexInt(t, f.Pub)
	if len(f.Orders) < 2 {
		t.Fatal("no vectors")
	}
	for i, o := range f.Orders {
		d := &Domain{Name: o.Name, Version: o.Version, ChainID: o.ChainID, Revision: 1}
		s := &settlement{PositionID: o.PositionID, BaseAsset: o.BaseAsset, BaseAmount: o.BaseAmount, QuoteAsset: o.QuoteAsset,
			QuoteAmount: o.QuoteAmount, FeeAsset: o.FeeAsset, FeeAmount: o.FeeAmount, Expiration: o.Expiration, Salt: o.Salt}
		h := orderHash(d, pub, s)
		if h.Cmp(hexInt(t, o.Hash)) != 0 {
			t.Errorf("vector %d: hash %x, want %s", i, h, o.Hash)
		}
		r, sv, err := signHash(h, priv)
		if err != nil {
			t.Fatal(err)
		}
		if r.Cmp(hexInt(t, o.R)) != 0 || sv.Cmp(hexInt(t, o.S)) != 0 {
			t.Errorf("vector %d: signature (%x, %x), want (%s, %s)", i, r, sv, o.R, o.S)
		}
	}
}

// testdata/order_requests.json holds the order requests built by the official python SDK
// (x10-python-trading-starknet 2.7.0, create_order_object) for a throwaway key; the golden test rebuilds each
// request from its plain fields and requires the same amounts and the same byte exact signature.
func TestOrderRequestsMatchPythonSDK(t *testing.T) {
	raw, err := os.ReadFile("testdata/order_requests.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Priv  string `json:"priv"`
		Pub   string `json:"pub"`
		Vault int64  `json:"vault"`
		Cases []struct {
			L2      l2Config               `json:"l2"`
			Request map[string]interface{} `json:"request"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	a := &acct{name: "t", priv: hexInt(t, f.Priv), pub: hexInt(t, f.Pub), vault: f.Vault}
	d := &Domain{Name: "Perpetuals", Version: "v0", ChainID: "SN_MAIN", Revision: 1}
	if len(f.Cases) < 4 {
		t.Fatal("missing cases")
	}
	for _, c := range f.Cases {
		rq := c.Request
		str := func(k string) string { s, _ := rq[k].(string); return s }
		qty, _ := decimal.NewFromString(str("qty"))
		price, _ := decimal.NewFromString(str("price"))
		fee, _ := decimal.NewFromString(str("fee"))
		nonce, _ := strconv.ParseInt(str("nonce"), 10, 64)
		sp := &orderSpec{market: str("market"), side: str("side"), wireType: str("type"), qty: qty, price: price, tif: str("timeInForce"),
			postOnly: rq["postOnly"] == true, reduceOnly: rq["reduceOnly"] == true, fee: fee, expiryMs: int64(rq["expiryEpochMillis"].(float64)),
			nonce: nonce, stp: str("selfTradeProtectionLevel"), externalID: str("id")}
		if tg, ok := rq["trigger"].(map[string]interface{}); ok {
			tp, _ := decimal.NewFromString(tg["triggerPrice"].(string))
			sp.trig = &trigSpec{price: tp, priceType: tg["triggerPriceType"].(string), dir: tg["direction"].(string), exec: tg["executionPriceType"].(string)}
		}
		body, _, err := buildBody(a, d, &c.L2, sp)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(body)
		want, _ := json.Marshal(rq)
		var g, w interface{}
		_ = json.Unmarshal(got, &g)
		_ = json.Unmarshal(want, &w)
		if !reflect.DeepEqual(g, w) {
			t.Errorf("order %s mismatch\n got  %s\n want %s", str("id"), got, want)
		}
	}
}

func TestSettleAmountsRounding(t *testing.T) {
	q, p, fee := decimal.RequireFromString("0.000015"), decimal.RequireFromString("47551.5"), decimal.RequireFromString("0.0005")
	// cost 0.7132725 -> 713272.5: a buy rounds up, a sell down; the fee (356.63625) always up
	base, quote, fe := settleAmounts(true, q, p, fee, 1000000, 1000000)
	if base.Int64() != 15 || quote.Int64() != -713273 || fe.Int64() != 357 {
		t.Errorf("buy: %v %v %v", base, quote, fe)
	}
	base, quote, fe = settleAmounts(false, q, p, fee, 1000000, 1000000)
	if base.Int64() != -15 || quote.Int64() != 713272 || fe.Int64() != 357 {
		t.Errorf("sell: %v %v %v", base, quote, fe)
	}
}
