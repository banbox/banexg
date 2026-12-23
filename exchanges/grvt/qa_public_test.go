package grvt

import (
	"testing"

	"github.com/banbox/banexg"
	"github.com/banbox/banexg/banexgtest"
	"github.com/banbox/banexg/errs"
)

func TestLoginErrorFollowsHTTPStatus(t *testing.T) {
	for status, want := range map[int]int{401: errs.CodeAccKeyError, 429: errs.CodeRateLimit, 500: errs.CodeServerError, 503: errs.CodeServerError} {
		stub := banexgtest.NewStub(t, func(*banexgtest.Req) banexgtest.Reply {
			return banexgtest.Reply{Status: status, Body: `{"status":"failure","error":"x"}`}
		})
		exg, err := New(map[string]interface{}{banexg.OptApiKey: "key", banexg.OptProxy: "no"})
		if err != nil {
			t.Fatal(err)
		}
		exg.Hosts.Prod[HostEdge] = stub.URL
		if _, err := exg.login("key"); err == nil || err.Code != want {
			t.Errorf("HTTP %d: %v", status, err)
		}
	}
}
