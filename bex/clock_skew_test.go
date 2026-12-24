package bex

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

// A venue 7 s ahead: signed requests carry venue time; a refused timestamp measures again, a read is signed once
// more, a trading request is not re-sent and fails with the typed error.
func TestVenueClockOffsetAndRejection(t *testing.T) {
	const ahead = 7000
	var refuse, timeReads int
	// https://www.okx.com/docs-v5/en/#error-code : 50102 Timestamp request expired
	srv := banexgtest.NewStub(t, func(r *banexgtest.Req) banexgtest.Reply {
		if strings.HasSuffix(r.Path, "/public/time") {
			timeReads++
			return banexgtest.OK(fmt.Sprintf(`{"code":"0","data":[{"ts":"%d"}],"msg":""}`, time.Now().UnixMilli()+ahead))
		}
		stamp, err := time.Parse(time.RFC3339, r.Header.Get("OK-ACCESS-TIMESTAMP"))
		if off := stamp.UnixMilli() - time.Now().UnixMilli(); err != nil || off < ahead-2000 || off > ahead+500 {
			t.Errorf("%s signed with offset %d ms %v", r.Path, off, err)
		}
		if refuse > 0 {
			refuse--
			return banexgtest.Reply{Status: 401, Body: `{"msg":"Timestamp request expired","code":"50102"}`}
		}
		return banexgtest.OK(`{"code":"0","data":[],"msg":""}`)
	})
	v, err := New("okx", map[string]interface{}{banexg.OptProxy: "no", banexg.OptTimeSync: true, banexg.OptApiKey: "k", banexg.OptApiSecret: "s",
		banexg.OptPassword: "p", banexg.OptHosts: map[string]interface{}{"public": srv.URL, "private": srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	exg := v.(interface{ GetExg() *banexg.Exchange }).GetExg()
	call := func(method string) *errs.Error {
		_, err := exg.CallApi("test", method, map[string]interface{}{})
		return err
	}
	read, trade := "", ""
	for name, api := range exg.Apis {
		if api.Path == "account/balance" {
			read = name
		} else if api.Path == "trade/order" && api.Method == "POST" {
			trade = name
		}
	}
	refuse = 1
	// one measurement: the median of three reads
	if err := call(read); err != nil || timeReads != 3 {
		t.Fatalf("read: %v after %d time reads", err, timeReads)
	}
	if off, ok := exg.ClockOffset(); !ok || off < ahead-1000 || off > ahead+100 {
		t.Fatalf("offset %d %v", off, ok)
	}
	refuse = 1
	before := len(srv.Reqs())
	if err := call(trade); err == nil || err.Code != errs.CodeClockSkew || !strings.Contains(err.Message(), "measured offset") {
		t.Fatalf("trade: %v", err)
	}
	orders := 0
	for _, r := range srv.Reqs()[before:] {
		if strings.HasSuffix(r.Path, "/trade/order") {
			orders++
		}
	}
	if orders != 1 {
		t.Fatalf("a trading request was sent %d times", orders)
	}
}

// Crypto.com has no time endpoint: its nonce refusal is the typed error that names the local clock.
// https://exchange-developer.crypto.com/exchange/v1/docs (response codes: 40102 INVALID_NONCE)
func TestClockSkewWithoutTimeEndpoint(t *testing.T) {
	srv := banexgtest.NewStub(t, func(*banexgtest.Req) banexgtest.Reply {
		return banexgtest.Reply{Status: 400, Body: `{"id":1,"method":"private/user-balance","code":40102,"message":"INVALID_NONCE"}`}
	})
	v, err := New("cryptocom", map[string]interface{}{banexg.OptProxy: "no", banexg.OptApiKey: "k", banexg.OptApiSecret: "s",
		banexg.OptHosts: map[string]interface{}{"rest": srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.(banexg.BalanceFetcher).FetchBalance(nil)
	if err == nil || err.Code != errs.CodeClockSkew || !strings.Contains(err.Message(), "no time endpoint") {
		t.Fatalf("%v", err)
	}
}
